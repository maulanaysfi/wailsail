package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/wailsapp/wails/v3/pkg/application"

	"wailsail/internal/stream"
)

// FieldManager is the server-side-apply manager name used by wailsail.
const FieldManager = "wailsail"

const (
	metaRequestTimeout     = 8 * time.Second
	mutationRequestTimeout = 30 * time.Second
)

// Service is the Wails-bound API for contexts, discovery and resources.
type Service struct {
	mgr         *Manager
	streams     *stream.Registry
	emit        stream.Emitter
	baseCtx     context.Context
	overviewMu  sync.Mutex
	crdCache    map[*Clients]map[schema.GroupKind]crdCacheEntry
	healthCache map[*Clients]healthSnapshot
	helmCache   map[*Clients]map[string]cachedHelmManifest
}

// NewService builds a KubeService.
func NewService(mgr *Manager, emit stream.Emitter) *Service {
	return &Service{mgr: mgr, streams: stream.NewRegistry(), emit: emit, baseCtx: context.Background()}
}

// ServiceStartup is called by Wails when the application starts.
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.baseCtx = ctx
	return nil
}

// ServiceShutdown stops all running watches.
func (s *Service) ServiceShutdown() error {
	s.streams.StopAll()
	return nil
}

// Contexts lists kubeconfig contexts.
func (s *Service) Contexts() ([]ContextInfo, error) {
	return s.mgr.Contexts()
}

func (s *Service) clearOverviewCaches() {
	s.overviewMu.Lock()
	s.crdCache = nil
	s.healthCache = nil
	s.helmCache = nil
	s.overviewMu.Unlock()
}

// Reload re-reads kubeconfig and drops cached clients and watches.
func (s *Service) Reload() {
	s.streams.StopAll()
	s.clearOverviewCaches()
	s.mgr.Reset()
}

// SetKubeconfigPaths replaces the kubeconfig files/directories to load,
// stopping watches and dropping cached clients. An empty list restores the
// standard loading rules ($KUBECONFIG, then ~/.kube/config).
func (s *Service) SetKubeconfigPaths(paths []string) {
	s.streams.StopAll()
	s.clearOverviewCaches()
	s.mgr.SetKubeconfigPaths(paths)
}

// DefaultNamespace returns the namespace configured for a context.
func (s *Service) DefaultNamespace(contextName string) (string, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return "", err
	}
	return c.DefaultNS, nil
}

// ServerVersion returns the cluster's git version (e.g. "v1.31.2").
func (s *Service) ServerVersion(contextName string) (string, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return "", err
	}
	v, err := c.Discovery.ServerVersion()
	if err != nil {
		return "", err
	}
	return v.GitVersion, nil
}

// Namespaces lists namespace names. When listing is forbidden it falls back
// to the context's default namespace.
func (s *Service) Namespaces(contextName string) ([]string, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	list, err := c.Typed.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) {
			return []string{c.DefaultNS}, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(list.Items))
	for _, ns := range list.Items {
		out = append(out, ns.Name)
	}
	sort.Strings(out)
	return out, nil
}

// ResourceType is a listable API resource discovered on the cluster.
type ResourceType struct {
	ResourceRef
	ShortNames []string `json:"shortNames"`
	Verbs      []string `json:"verbs"`
}

// APIResources returns the preferred version of every listable+watchable
// resource. Partial discovery failures (e.g. a broken aggregated API) are
// tolerated.
func (s *Service) APIResources(contextName string) ([]ResourceType, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return nil, err
	}
	lists, err := c.Discovery.ServerPreferredResources()
	if err != nil && !discovery.IsGroupDiscoveryFailedError(err) {
		return nil, err
	}
	var out []ResourceType
	for _, l := range lists {
		gv, perr := schema.ParseGroupVersion(l.GroupVersion)
		if perr != nil {
			continue
		}
		for _, r := range l.APIResources {
			if strings.Contains(r.Name, "/") || !hasVerbs(r.Verbs, "list", "watch") {
				continue
			}
			out = append(out, ResourceType{
				ResourceRef: ResourceRef{
					Group: gv.Group, Version: gv.Version, Resource: r.Name,
					Kind: r.Kind, Namespaced: r.Namespaced,
				},
				ShortNames: r.ShortNames,
				Verbs:      r.Verbs,
			})
		}
	}
	out = append(out, ResourceType{
		ResourceRef: ResourceRef{
			Group:      HelmGroup,
			Version:    HelmVersion,
			Resource:   HelmResource,
			Kind:       HelmKind,
			Namespaced: true,
		},
		ShortNames: []string{"helm", "hr"},
		Verbs:      []string{"get", "list", "watch", "update", "delete"},
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

func hasVerbs(have metav1.Verbs, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

// WatchTopic is the event name for a watch stream.
func WatchTopic(id string) string { return "wailsail:watch:" + id }

// Watch starts a live table watch for a resource type and returns the
// stream ID. Events are published on WatchTopic(id). namespace == ""
// watches all namespaces. Pass a caller-generated streamID so the frontend
// can subscribe before the first event is emitted.
func (s *Service) Watch(contextName string, ref ResourceRef, namespace string, streamID string) (string, error) {
	return s.startWatch(contextName, ref, namespace, watchOptions{}, streamID)
}

// WatchFiltered starts a live table watch scoped by optional Kubernetes
// labelSelector and fieldSelector query filters.
func (s *Service) WatchFiltered(contextName string, ref ResourceRef, namespace, labelSelector, fieldSelector, streamID string) (string, error) {
	return s.startWatch(contextName, ref, namespace, watchOptions{
		labelSelector: labelSelector,
		fieldSelector: fieldSelector,
	}, streamID)
}

func (s *Service) startWatch(contextName string, ref ResourceRef, namespace string, opts watchOptions, streamID string) (string, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return "", err
	}
	ctx, id, done := s.streams.Start(s.baseCtx, streamID)
	topic := WatchTopic(id)
	go func() {
		defer done()
		c.runWatch(ctx, ref, namespace, opts, func(ev WatchEvent) { s.emit(topic, ev) })
	}()
	return id, nil
}

// StopWatch cancels a watch stream.
func (s *Service) StopWatch(streamID string) {
	s.streams.Stop(streamID)
}

func (s *Service) resourceClient(c *Clients, ref ResourceRef, namespace string) dynamic.ResourceInterface {
	gvr := schema.GroupVersionResource{Group: ref.Group, Version: ref.Version, Resource: ref.Resource}
	if ref.Namespaced {
		return c.Dynamic.Resource(gvr).Namespace(namespace)
	}
	return c.Dynamic.Resource(gvr)
}

// EventInfo describes a Kubernetes Event related to a selected object.
type EventInfo struct {
	Type      string `json:"type"`      // "Normal" or "Warning"
	Reason    string `json:"reason"`    // short machine-readable reason
	Message   string `json:"message"`   // human-readable description
	Count     int32  `json:"count"`     // occurrence count
	Source    string `json:"source"`    // reporting component / controller
	SubObject string `json:"subObject"` // involvedObject.fieldPath if set
	FirstSeen string `json:"firstSeen"` // RFC3339 timestamp
	LastSeen  string `json:"lastSeen"`  // RFC3339 timestamp
}

// ContainerMetrics holds parsed live CPU and memory usage for a container.
type ContainerMetrics struct {
	CPUMilli    int64 `json:"cpuMilli"`    // millicores (1000m = 1 core)
	MemoryBytes int64 `json:"memoryBytes"` // bytes
}

// ServiceSummary describes a Kubernetes Service whose selector matches a Pod.
type ServiceSummary struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Type      string `json:"type"`
	ClusterIP string `json:"clusterIP"`
	Ports     string `json:"ports"`
}

// ObjectDetail bundles the structured object, its YAML representation,
// neated YAML, related Kubernetes events, live container metrics, and
// matching Services (for Pods).
type ObjectDetail struct {
	Object           map[string]any              `json:"object"`
	YAML             string                      `json:"yaml"`
	NeatYAML         string                      `json:"neatYaml"`
	Events           []EventInfo                 `json:"events"`
	Metrics          map[string]ContainerMetrics `json:"metrics"`
	MetricsAvailable bool                        `json:"metricsAvailable"`
	Services         []ServiceSummary            `json:"services,omitempty"`
	ResolvedPods     []Row                       `json:"resolvedPods,omitempty"`
}

// PodMetricsResult holds container metrics for pods and whether metrics.k8s.io responded.
type PodMetricsResult struct {
	Available bool                        `json:"available"`
	Metrics   map[string]ContainerMetrics `json:"metrics"`
}

// GetDetail fetches a resource's structured representation, YAML (without
// managedFields), neated YAML, related cluster events, and container usage.
func (s *Service) GetDetail(contextName string, ref ResourceRef, namespace, name string) (ObjectDetail, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return ObjectDetail{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	obj, err := s.resourceClient(c, ref, namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ObjectDetail{}, err
	}
	clean := obj.DeepCopy()
	unstructured.RemoveNestedField(clean.Object, "metadata", "managedFields")
	b, err := yaml.Marshal(clean.Object)
	if err != nil {
		return ObjectDetail{}, err
	}
	neatYAML, err := ObjectToNeatYAML(obj)
	if err != nil {
		neatYAML = string(b)
	}
	evs, _ := s.listObjectEvents(c, ref.Kind, namespace, name, string(obj.GetUID()))
	metrics, metricsAvailable := s.fetchObjectMetrics(c, ref.Kind, namespace, name, clean.Object)
	var services []ServiceSummary
	var resolvedPods []Row
	if ref.Group == "" && ref.Kind == "Pod" && namespace != "" && c.Typed != nil {
		services = s.listPodServices(c, namespace, obj.GetLabels())
	} else if ref.Group == "gateway.networking.k8s.io" && ref.Kind == "HTTPRoute" && c.Typed != nil {
		resolvedPods = s.listHTTPRouteResolvedPods(c, namespace, clean.Object)
	} else if ref.Group == "networking.k8s.io" && ref.Kind == "Ingress" && c.Typed != nil {
		resolvedPods = s.listIngressResolvedPods(c, namespace, clean.Object)
	}
	return ObjectDetail{
		Object:           clean.Object,
		YAML:             string(b),
		NeatYAML:         neatYAML,
		Events:           evs,
		Metrics:          metrics,
		MetricsAvailable: metricsAvailable,
		Services:         services,
		ResolvedPods:     resolvedPods,
	}, nil
}

type resolvedSvcKey struct{ ns, name string }

func (s *Service) listHTTPRouteResolvedPods(c *Clients, defaultNS string, routeObj map[string]any) []Row {
	rules, _, _ := unstructured.NestedSlice(routeObj, "spec", "rules")
	if len(rules) == 0 {
		return nil
	}
	svcSet := map[resolvedSvcKey]struct{}{}
	for _, rr := range rules {
		rm, ok := rr.(map[string]any)
		if !ok {
			continue
		}
		refs, _, _ := unstructured.NestedSlice(rm, "backendRefs")
		for _, br := range refs {
			bm, ok := br.(map[string]any)
			if !ok {
				continue
			}
			grp, _ := bm["group"].(string)
			kind, _ := bm["kind"].(string)
			if kind == "" {
				kind = "Service"
			}
			if (grp != "" && grp != "core") || kind != "Service" {
				continue
			}
			name, _ := bm["name"].(string)
			ns, _ := bm["namespace"].(string)
			if ns == "" {
				ns = defaultNS
			}
			if name != "" && ns != "" {
				svcSet[resolvedSvcKey{ns, name}] = struct{}{}
			}
		}
	}
	return s.resolvePodsForServices(c, svcSet)
}

func (s *Service) listIngressResolvedPods(c *Clients, defaultNS string, ingObj map[string]any) []Row {
	if defaultNS == "" {
		return nil
	}
	svcSet := map[resolvedSvcKey]struct{}{}
	if name, ok, _ := unstructured.NestedString(ingObj, "spec", "defaultBackend", "service", "name"); ok && name != "" {
		svcSet[resolvedSvcKey{defaultNS, name}] = struct{}{}
	}
	rules, _, _ := unstructured.NestedSlice(ingObj, "spec", "rules")
	for _, rr := range rules {
		rm, ok := rr.(map[string]any)
		if !ok {
			continue
		}
		paths, _, _ := unstructured.NestedSlice(rm, "http", "paths")
		for _, pp := range paths {
			pm, ok := pp.(map[string]any)
			if !ok {
				continue
			}
			if name, ok, _ := unstructured.NestedString(pm, "backend", "service", "name"); ok && name != "" {
				svcSet[resolvedSvcKey{defaultNS, name}] = struct{}{}
			}
		}
	}
	return s.resolvePodsForServices(c, svcSet)
}

func (s *Service) resolvePodsForServices(c *Clients, svcSet map[resolvedSvcKey]struct{}) []Row {
	if len(svcSet) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()

	var (
		mu       sync.Mutex
		seenPods = map[string]struct{}{}
		out      []Row
		wg       sync.WaitGroup
		sem      = make(chan struct{}, 4)
	)
	for sk := range svcSet {
		wg.Add(1)
		go func(sk resolvedSvcKey) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			svc, err := c.Typed.CoreV1().Services(sk.ns).Get(ctx, sk.name, metav1.GetOptions{})
			if err != nil || len(svc.Spec.Selector) == 0 {
				return
			}
			pods, err := c.Typed.CoreV1().Pods(sk.ns).List(ctx, metav1.ListOptions{
				LabelSelector: labels.SelectorFromSet(svc.Spec.Selector).String(),
			})
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for i := range pods.Items {
				p := &pods.Items[i]
				key := string(p.UID)
				if key == "" {
					key = p.Namespace + "/" + p.Name
				}
				if _, dup := seenPods[key]; dup {
					continue
				}
				seenPods[key] = struct{}{}
				ready, total, status, restarts := podRowSummary(p)
				out = append(out, Row{
					Key:       key,
					UID:       string(p.UID),
					Name:      p.Name,
					Namespace: p.Namespace,
					Created:   p.CreationTimestamp.UTC().Format(time.RFC3339),
					Cells:     []string{p.Name, fmt.Sprintf("%d/%d", ready, total), status, fmt.Sprintf("%d", restarts)},
				})
			}
		}(sk)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func podRowSummary(p *corev1.Pod) (ready, total int, status string, restarts int32) {
	total = len(p.Spec.Containers)
	for _, cs := range p.Status.ContainerStatuses {
		if cs.Ready {
			ready++
		}
		restarts += cs.RestartCount
	}
	for _, cs := range p.Status.InitContainerStatuses {
		restarts += cs.RestartCount
	}
	status = string(p.Status.Phase)
	if !p.DeletionTimestamp.IsZero() {
		status = "Terminating"
	} else {
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				status = cs.State.Waiting.Reason
				break
			}
		}
	}
	if status == "" {
		status = "Unknown"
	}
	return ready, total, status, restarts
}

func (s *Service) listPodServices(c *Clients, namespace string, podLabels map[string]string) []ServiceSummary {
	if len(podLabels) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	list, err := c.Typed.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	return matchServicesForPod(podLabels, list)
}

func matchServicesForPod(podLabels map[string]string, list *corev1.ServiceList) []ServiceSummary {
	if len(podLabels) == 0 || list == nil || len(list.Items) == 0 {
		return nil
	}
	var out []ServiceSummary
	for i := range list.Items {
		svc := &list.Items[i]
		if len(svc.Spec.Selector) == 0 {
			continue
		}
		matched := true
		for k, v := range svc.Spec.Selector {
			if podLabels[k] != v {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		ports := make([]string, 0, len(svc.Spec.Ports))
		for _, p := range svc.Spec.Ports {
			target := p.TargetPort.String()
			if target == "" || target == "0" {
				target = fmt.Sprintf("%d", p.Port)
			}
			proto := string(p.Protocol)
			if proto == "" {
				proto = "TCP"
			}
			if target != fmt.Sprintf("%d", p.Port) {
				ports = append(ports, fmt.Sprintf("%d->%s/%s", p.Port, target, proto))
			} else {
				ports = append(ports, fmt.Sprintf("%d/%s", p.Port, proto))
			}
		}
		out = append(out, ServiceSummary{
			Name:      svc.Name,
			Namespace: svc.Namespace,
			Type:      string(svc.Spec.Type),
			ClusterIP: svc.Spec.ClusterIP,
			Ports:     strings.Join(ports, ", "),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// CheckObject verifies that a resource still exists on the API server before
// navigating to it, returning a clear error if it has been deleted or cannot be read.
func (s *Service) CheckObject(contextName string, ref ResourceRef, namespace, name string) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	_, err = s.resourceClient(c, ref, namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("Related object %s/%s is deleted (%s)", ref.Kind, name, err.Error())
	}
	return fmt.Errorf("Unable to open %s/%s (%s)", ref.Kind, name, err.Error())
}

type podMetricsPayload struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Containers []struct {
		Name  string `json:"name"`
		Usage struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	} `json:"containers"`
}

type podMetricsListPayload struct {
	Items []podMetricsPayload `json:"items"`
}

// PodMetrics returns live CPU and memory usage for pods in namespace (or all
// namespaces when namespace == ""), along with whether metrics.k8s.io responded.
func (s *Service) PodMetrics(contextName, namespace string) (PodMetricsResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return PodMetricsResult{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	req := c.Typed.CoreV1().RESTClient().Get()
	if namespace != "" {
		req = req.AbsPath("/apis/metrics.k8s.io/v1beta1/namespaces", namespace, "pods")
	} else {
		req = req.AbsPath("/apis/metrics.k8s.io/v1beta1/pods")
	}
	raw, err := req.DoRaw(ctx)
	if err != nil {
		return PodMetricsResult{Available: false, Metrics: map[string]ContainerMetrics{}}, nil
	}
	return PodMetricsResult{Available: true, Metrics: parseAllPodsMetricsJSON(raw)}, nil
}

func parseAllPodsMetricsJSON(raw []byte) map[string]ContainerMetrics {
	var list podMetricsListPayload
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Items) == 0 {
		return map[string]ContainerMetrics{}
	}
	out := make(map[string]ContainerMetrics, len(list.Items)*2)
	for _, item := range list.Items {
		podKey := item.Metadata.Namespace + "/" + item.Metadata.Name
		for i, ct := range item.Containers {
			u := parseContainerUsage(ct.Usage.CPU, ct.Usage.Memory)
			out[podKey+"/"+ct.Name] = u
			if i == 0 {
				out[podKey] = u
			}
		}
	}
	return out
}

func metricsAPIAvailable(c *Clients, baseCtx context.Context) bool {
	ctx, cancel := context.WithTimeout(baseCtx, metaRequestTimeout)
	defer cancel()
	_, err := c.Typed.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1").DoRaw(ctx)
	return err == nil
}

func (s *Service) fetchObjectMetrics(c *Clients, kind, namespace, name string, obj map[string]any) (map[string]ContainerMetrics, bool) {
	if namespace == "" {
		return nil, false
	}
	if kind == "Pod" {
		ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
		defer cancel()
		raw, err := c.Typed.CoreV1().RESTClient().Get().
			AbsPath("/apis/metrics.k8s.io/v1beta1/namespaces", namespace, "pods", name).
			DoRaw(ctx)
		if err != nil {
			// Single-pod 404 may just mean the pod has not emitted its first sample yet.
			return nil, metricsAPIAvailable(c, s.baseCtx)
		}
		return parsePodMetricsJSON(raw), true
	}
	// For workloads, aggregate matching pod metrics.
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
	default:
		return nil, false
	}
	matchLabels, _, _ := unstructured.NestedStringMap(obj, "spec", "selector", "matchLabels")
	if len(matchLabels) == 0 {
		return nil, metricsAPIAvailable(c, s.baseCtx)
	}
	sel := fields.SelectorFromSet(fields.Set(matchLabels)).String()
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	raw, err := c.Typed.CoreV1().RESTClient().Get().
		AbsPath("/apis/metrics.k8s.io/v1beta1/namespaces", namespace, "pods").
		Param("labelSelector", sel).
		DoRaw(ctx)
	if err != nil {
		return nil, false
	}
	return parsePodMetricsListJSON(raw), true
}

func parsePodMetricsJSON(raw []byte) map[string]ContainerMetrics {
	var pm podMetricsPayload
	if err := json.Unmarshal(raw, &pm); err != nil || len(pm.Containers) == 0 {
		return nil
	}
	out := make(map[string]ContainerMetrics, len(pm.Containers))
	for _, ct := range pm.Containers {
		out[ct.Name] = parseContainerUsage(ct.Usage.CPU, ct.Usage.Memory)
	}
	return out
}

func parsePodMetricsListJSON(raw []byte) map[string]ContainerMetrics {
	var list podMetricsListPayload
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Items) == 0 {
		return nil
	}
	totals := map[string]ContainerMetrics{}
	counts := map[string]int64{}
	for _, item := range list.Items {
		for _, ct := range item.Containers {
			u := parseContainerUsage(ct.Usage.CPU, ct.Usage.Memory)
			cur := totals[ct.Name]
			cur.CPUMilli += u.CPUMilli
			cur.MemoryBytes += u.MemoryBytes
			totals[ct.Name] = cur
			counts[ct.Name]++
		}
	}
	for name, tot := range totals {
		if n := counts[name]; n > 1 {
			totals[name] = ContainerMetrics{
				CPUMilli:    tot.CPUMilli / n,
				MemoryBytes: tot.MemoryBytes / n,
			}
		}
	}
	return totals
}

func parseContainerUsage(cpuStr, memStr string) ContainerMetrics {
	var m ContainerMetrics
	if q, err := resource.ParseQuantity(cpuStr); err == nil {
		m.CPUMilli = q.MilliValue()
	}
	if q, err := resource.ParseQuantity(memStr); err == nil {
		m.MemoryBytes = q.Value()
	}
	return m
}

func (s *Service) listObjectEvents(c *Clients, kind, namespace, name, uid string) ([]EventInfo, error) {
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	sel := fields.OneTermEqualSelector("involvedObject.name", name).String()
	list, err := c.Typed.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{FieldSelector: sel})
	if err != nil {
		return []EventInfo{}, err
	}
	return filterAndSortEvents(list.Items, kind, namespace, name, uid), nil
}

func filterAndSortEvents(items []corev1.Event, kind, namespace, name, uid string) []EventInfo {
	out := make([]EventInfo, 0, len(items))
	for _, ev := range items {
		inv := ev.InvolvedObject
		if inv.Name != name {
			continue
		}
		if namespace != "" && inv.Namespace != "" && inv.Namespace != namespace {
			continue
		}
		if kind != "" && inv.Kind != "" && !strings.EqualFold(inv.Kind, kind) {
			continue
		}
		if uid != "" && string(inv.UID) != "" && string(inv.UID) != uid {
			continue
		}
		src := ev.Source.Component
		if src == "" {
			src = ev.ReportingController
		}
		if ev.Source.Host != "" {
			if src != "" {
				src += " (" + ev.Source.Host + ")"
			} else {
				src = ev.Source.Host
			}
		}
		count := ev.Count
		if ev.Series != nil && ev.Series.Count > count {
			count = ev.Series.Count
		}
		if count == 0 {
			count = 1
		}
		first := eventTimestamp(ev.FirstTimestamp, ev.EventTime, ev.CreationTimestamp)
		last := eventLastTimestamp(ev)
		out = append(out, EventInfo{
			Type:      ev.Type,
			Reason:    ev.Reason,
			Message:   ev.Message,
			Count:     count,
			Source:    src,
			SubObject: inv.FieldPath,
			FirstSeen: first,
			LastSeen:  last,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen != out[j].LastSeen {
			return out[i].LastSeen > out[j].LastSeen
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

func eventTimestamp(t metav1.Time, micro metav1.MicroTime, fallback metav1.Time) string {
	if !t.IsZero() {
		return t.UTC().Format(time.RFC3339)
	}
	if !micro.IsZero() {
		return micro.UTC().Format(time.RFC3339)
	}
	if !fallback.IsZero() {
		return fallback.UTC().Format(time.RFC3339)
	}
	return ""
}

func eventLastTimestamp(ev corev1.Event) string {
	if ev.Series != nil && !ev.Series.LastObservedTime.IsZero() {
		return ev.Series.LastObservedTime.UTC().Format(time.RFC3339)
	}
	return eventTimestamp(ev.LastTimestamp, ev.EventTime, ev.CreationTimestamp)
}

// ApplyResult describes one object touched by Apply.
type ApplyResult struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// Apply server-side-applies one or more YAML/JSON documents. Objects
// without a namespace go to defaultNamespace when their kind is namespaced.
func (s *Service) Apply(contextName string, manifest string, defaultNamespace string) ([]ApplyResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return nil, err
	}
	objs, err := DecodeManifest(manifest)
	if err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, errors.New("manifest contains no objects")
	}
	var results []ApplyResult
	for _, obj := range objs {
		res, err := s.applyObject(c, obj, defaultNamespace)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

// Update replaces an existing selected object via HTTP PUT (matching `kubectl edit`
// semantics so removing attributes owned by other field managers, such as
// finalizers or node-role labels, takes effect), rejecting changes to immutable
// resource identity fields (kind, API group, name, namespace). When baseManifest
// is provided and a 409 Conflict occurs (e.g. kubelet Node status heartbeats
// advancing resourceVersion), non-conflicting user changes are rebased onto the
// latest server object and retried.
func (s *Service) Update(contextName string, ref ResourceRef, namespace, name, manifest, baseManifest string) (ApplyResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return ApplyResult{}, err
	}
	objs, err := DecodeManifest(manifest)
	if err != nil {
		return ApplyResult{}, err
	}
	if len(objs) == 0 {
		return ApplyResult{}, errors.New("manifest contains no objects")
	}
	if len(objs) > 1 {
		return ApplyResult{}, errors.New("editing a resource requires a single object manifest")
	}
	if err := validateUpdateTarget(objs[0], ref, namespace, name); err != nil {
		return ApplyResult{}, err
	}
	var baseObj *unstructured.Unstructured
	if strings.TrimSpace(baseManifest) != "" {
		if baseObjs, berr := DecodeManifest(baseManifest); berr == nil && len(baseObjs) == 1 {
			baseObj = baseObjs[0]
		}
	}
	return s.updateObject(c, objs[0], baseObj, namespace)
}

func validateUpdateTarget(obj *unstructured.Unstructured, ref ResourceRef, expectedNamespace, expectedName string) error {
	gvk := obj.GroupVersionKind()
	if gvk.Kind != ref.Kind {
		return fmt.Errorf("%s %q is invalid: kind: Invalid value: %q: field is immutable", ref.Kind, expectedName, gvk.Kind)
	}
	if gvk.Group != ref.Group {
		return fmt.Errorf("%s %q is invalid: apiVersion: Invalid value: %q: field is immutable", ref.Kind, expectedName, obj.GetAPIVersion())
	}
	if obj.GetName() != expectedName {
		return fmt.Errorf("%s %q is invalid: metadata.name: Invalid value: %q: field is immutable", ref.Kind, expectedName, obj.GetName())
	}
	ns := obj.GetNamespace()
	if ref.Namespaced {
		if ns != "" && ns != expectedNamespace {
			return fmt.Errorf("%s %q is invalid: metadata.namespace: Invalid value: %q: field is immutable", ref.Kind, expectedName, ns)
		}
	} else if ns != "" {
		return fmt.Errorf("%s %q is invalid: metadata.namespace: Invalid value: %q: field is immutable", ref.Kind, expectedName, ns)
	}
	return nil
}

func resolveObjectRef(c *Clients, obj *unstructured.Unstructured, defaultNamespace string) (ResourceRef, error) {
	gvk := obj.GroupVersionKind()
	mapping, err := c.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		c.Mapper.Reset()
		if mapping, err = c.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version); err != nil {
			return ResourceRef{}, fmt.Errorf("%s: %w", gvk.Kind, err)
		}
	}
	namespaced := mapping.Scope.Name() == "namespace"
	if namespaced && obj.GetNamespace() == "" {
		ns := defaultNamespace
		if ns == "" {
			ns = c.DefaultNS
		}
		obj.SetNamespace(ns)
	}
	if !namespaced {
		obj.SetNamespace("")
	}
	return ResourceRef{
		Group:      mapping.Resource.Group,
		Version:    mapping.Resource.Version,
		Resource:   mapping.Resource.Resource,
		Kind:       gvk.Kind,
		Namespaced: namespaced,
	}, nil
}

const maxUpdateConflictRetries = 3

func (s *Service) updateObject(c *Clients, obj, baseObj *unstructured.Unstructured, defaultNamespace string) (ApplyResult, error) {
	ref, err := resolveObjectRef(c, obj, defaultNamespace)
	if err != nil {
		return ApplyResult{}, err
	}
	PrepareForUpdate(obj)
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	resClient := s.resourceClient(c, ref, obj.GetNamespace())
	_, err = resClient.Update(ctx, obj, metav1.UpdateOptions{})
	if err == nil {
		return ApplyResult{Kind: ref.Kind, Namespace: obj.GetNamespace(), Name: obj.GetName()}, nil
	}
	if !apierrors.IsConflict(err) || baseObj == nil {
		return ApplyResult{}, fmt.Errorf("%s %s: %w", ref.Kind, obj.GetName(), err)
	}

	baseCopy := baseObj.DeepCopy()
	PrepareForUpdate(baseCopy)
	editedCopy := obj.DeepCopy()
	lastErr := err
	for range maxUpdateConflictRetries {
		latest, getErr := resClient.Get(ctx, editedCopy.GetName(), metav1.GetOptions{})
		if getErr != nil {
			return ApplyResult{}, fmt.Errorf("%s %s: %w", ref.Kind, editedCopy.GetName(), getErr)
		}
		PrepareForUpdate(latest)
		merged, conflicts := rebaseObjectMap(baseCopy.Object, latest.Object, editedCopy.Object)
		if len(conflicts) > 0 {
			return ApplyResult{}, fmt.Errorf("%s %s: %w (concurrent edits on %s)",
				ref.Kind, editedCopy.GetName(), lastErr, strings.Join(conflicts, ", "))
		}
		candidate := &unstructured.Unstructured{Object: merged}
		PrepareForUpdate(candidate)
		_, putErr := resClient.Update(ctx, candidate, metav1.UpdateOptions{})
		if putErr == nil {
			return ApplyResult{Kind: ref.Kind, Namespace: candidate.GetNamespace(), Name: candidate.GetName()}, nil
		}
		if !apierrors.IsConflict(putErr) {
			return ApplyResult{}, fmt.Errorf("%s %s: %w", ref.Kind, editedCopy.GetName(), putErr)
		}
		lastErr = putErr
	}
	return ApplyResult{}, fmt.Errorf("%s %s: %w", ref.Kind, editedCopy.GetName(), lastErr)
}

// rebaseObjectMap performs a 3-way merge of user edits (base -> edited) onto
// the latest server object. Volatile status and server-managed metadata fields
// (resourceVersion, generation, managedFields) always take latest's values so
// background heartbeats (e.g. kubelet Node status updates) never conflict.
func rebaseObjectMap(base, latest, edited map[string]any) (map[string]any, []string) {
	var conflicts []string
	merged := threeWayMergeMap(base, latest, edited, "", &conflicts)
	return merged, conflicts
}

func isServerOwnedPath(path string) bool {
	return path == "status" ||
		path == "metadata.resourceVersion" ||
		path == "metadata.generation" ||
		path == "metadata.managedFields"
}

func threeWayMergeMap(base, latest, edited map[string]any, prefix string, conflicts *[]string) map[string]any {
	keys := make(map[string]struct{}, len(base)+len(latest)+len(edited))
	for k := range base {
		keys[k] = struct{}{}
	}
	for k := range latest {
		keys[k] = struct{}{}
	}
	for k := range edited {
		keys[k] = struct{}{}
	}
	sortedKeys := make([]string, 0, len(keys))
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	out := make(map[string]any, len(sortedKeys))
	for _, k := range sortedKeys {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		lv, inLatest := latest[k]
		if isServerOwnedPath(path) {
			if inLatest {
				out[k] = lv
			}
			continue
		}
		bv, inBase := base[k]
		ev, inEdited := edited[k]

		srvChanged := inBase != inLatest || !reflect.DeepEqual(bv, lv)
		usrChanged := inBase != inEdited || !reflect.DeepEqual(bv, ev)

		if !srvChanged {
			if inEdited {
				out[k] = ev
			}
			continue
		}
		if !usrChanged {
			if inLatest {
				out[k] = lv
			}
			continue
		}
		if inLatest == inEdited && reflect.DeepEqual(lv, ev) {
			if inEdited {
				out[k] = ev
			}
			continue
		}
		bMap, bOK := bv.(map[string]any)
		lMap, lOK := lv.(map[string]any)
		eMap, eOK := ev.(map[string]any)
		if bOK && lOK && eOK {
			out[k] = threeWayMergeMap(bMap, lMap, eMap, path, conflicts)
			continue
		}
		// One side added a nested map on a previously absent parent: treat empty base.
		if !inBase && lOK && eOK {
			out[k] = threeWayMergeMap(map[string]any{}, lMap, eMap, path, conflicts)
			continue
		}
		*conflicts = append(*conflicts, path)
	}
	return out
}

func (s *Service) applyObject(c *Clients, obj *unstructured.Unstructured, defaultNamespace string) (ApplyResult, error) {
	ref, err := resolveObjectRef(c, obj, defaultNamespace)
	if err != nil {
		return ApplyResult{}, err
	}
	PrepareForApply(obj)
	data, err := json.Marshal(obj.Object)
	if err != nil {
		return ApplyResult{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	force := true
	_, err = s.resourceClient(c, ref, obj.GetNamespace()).Patch(ctx, obj.GetName(),
		types.ApplyPatchType, data, metav1.PatchOptions{FieldManager: FieldManager, Force: &force})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("%s %s: %w", ref.Kind, obj.GetName(), err)
	}
	return ApplyResult{Kind: ref.Kind, Namespace: obj.GetNamespace(), Name: obj.GetName()}, nil
}

// PrepareForUpdate removes managedFields before PUT so edits behave like `kubectl edit`
// while preserving metadata.resourceVersion for optimistic concurrency checks.
func PrepareForUpdate(obj *unstructured.Unstructured) {
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
}

// PrepareForApply removes fields that server-side apply rejects or that
// would make an edited copy conflict needlessly.
func PrepareForApply(obj *unstructured.Unstructured) {
	unstructured.RemoveNestedField(obj.Object, "metadata", "managedFields")
	unstructured.RemoveNestedField(obj.Object, "metadata", "creationTimestamp")
	unstructured.RemoveNestedField(obj.Object, "metadata", "generation")
	unstructured.RemoveNestedField(obj.Object, "metadata", "uid")
	unstructured.RemoveNestedField(obj.Object, "status")
}

// DecodeManifest splits a multi-document YAML/JSON manifest into objects,
// expanding `kind: List` wrappers. Uses Unstructured.UnmarshalJSON so integer
// values decode as int64 (matching client-go dynamic objects).
func DecodeManifest(manifest string) ([]*unstructured.Unstructured, error) {
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewBufferString(manifest), 4096)
	var out []*unstructured.Unstructured
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return nil, err
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
			continue
		}
		u := &unstructured.Unstructured{}
		if err := u.UnmarshalJSON(trimmed); err != nil {
			return nil, err
		}
		if len(u.Object) == 0 {
			continue
		}
		if u.IsList() {
			if err := u.EachListItem(func(o runtime.Object) error {
				item, ok := o.(*unstructured.Unstructured)
				if !ok {
					return nil
				}
				if err := validateObject(item); err != nil {
					return err
				}
				out = append(out, item)
				return nil
			}); err != nil {
				return nil, err
			}
			continue
		}
		if err := validateObject(u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
}

func validateObject(u *unstructured.Unstructured) error {
	if u.GetKind() == "" || u.GetAPIVersion() == "" {
		return errors.New("every document needs apiVersion and kind")
	}
	if u.GetName() == "" {
		return fmt.Errorf("%s: metadata.name is required", u.GetKind())
	}
	return nil
}

// Delete deletes an object with background propagation.
func (s *Service) Delete(contextName string, ref ResourceRef, namespace, name string) error {
	if isHelmReleaseRef(ref) {
		return s.UninstallHelmRelease(contextName, namespace, name)
	}
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	policy := metav1.DeletePropagationBackground
	return s.resourceClient(c, ref, namespace).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &policy})
}

// Scale sets spec.replicas through the scale subresource.
func (s *Service) Scale(contextName string, ref ResourceRef, namespace, name string, replicas int32) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	patch := fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas)
	_, err = s.resourceClient(c, ref, namespace).Patch(ctx, name, types.MergePatchType,
		[]byte(patch), metav1.PatchOptions{FieldManager: FieldManager}, "scale")
	return err
}

// Restart triggers a rollout restart of a Deployment/StatefulSet/DaemonSet.
func (s *Service) Restart(contextName string, ref ResourceRef, namespace, name string) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	patch := fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"wailsail.dev/restartedAt":%q}}}}}`,
		metav1.Now().UTC().Format("2006-01-02T15:04:05Z"))
	_, err = s.resourceClient(c, ref, namespace).Patch(ctx, name, types.StrategicMergePatchType,
		[]byte(patch), metav1.PatchOptions{FieldManager: FieldManager})
	return err
}

// ContainerPort is a port declared by a container or service.
type ContainerPort struct {
	Name     string `json:"name"`
	Port     int32  `json:"port"`
	Protocol string `json:"protocol"`
}

// ContainerInfo describes a container in a pod.
type ContainerInfo struct {
	Name  string          `json:"name"`
	Type  string          `json:"type"` // "init", "main" or "ephemeral"
	Image string          `json:"image"`
	Ports []ContainerPort `json:"ports"`
}

// PodContainers returns the containers of a pod (init, main, ephemeral).
func (s *Service) PodContainers(contextName, namespace, pod string) ([]ContainerInfo, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	p, err := c.Typed.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return podContainers(p), nil
}

func podContainers(p *corev1.Pod) []ContainerInfo {
	var out []ContainerInfo
	add := func(typ string, cs []corev1.Container) {
		for _, ct := range cs {
			info := ContainerInfo{Name: ct.Name, Type: typ, Image: ct.Image}
			for _, port := range ct.Ports {
				info.Ports = append(info.Ports, ContainerPort{Name: port.Name, Port: port.ContainerPort, Protocol: string(port.Protocol)})
			}
			out = append(out, info)
		}
	}
	add("main", p.Spec.Containers)
	add("init", p.Spec.InitContainers)
	for _, e := range p.Spec.EphemeralContainers {
		out = append(out, ContainerInfo{Name: e.Name, Type: "ephemeral", Image: e.Image})
	}
	return out
}
