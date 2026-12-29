package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// HealthCard summarizes the health count and status of one cluster resource category.
type HealthCard struct {
	ID         string `json:"id"`
	Subtitle   string `json:"subtitle,omitempty"`
	Title      string `json:"title"`
	TargetKind string `json:"targetKind"`
	Healthy    int    `json:"healthy"`
	Total      int    `json:"total"`
	Verb       string `json:"verb"`
	Tone       string `json:"tone"`
	Note       string `json:"note"`
}

// OverviewEvent describes a recent cluster warning event or container restart.
type OverviewEvent struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Count     int32  `json:"count"`
	LastSeen  string `json:"lastSeen"`
	Tone      string `json:"tone"`
}

// ClusterHealthResult bundles resource health cards and recent warning/restart activity.
type ClusterHealthResult struct {
	Cards  []HealthCard    `json:"cards"`
	Events []OverviewEvent `json:"events"`
	Hours  int             `json:"hours"`
}

// ResourceGauge represents a single labeled usage or allocation progress metric.
type ResourceGauge struct {
	Label     string  `json:"label"`
	UsedText  string  `json:"usedText"`
	TotalText string  `json:"totalText"`
	Pct       float64 `json:"pct"`
	Tone      string  `json:"tone"`
	Available bool    `json:"available"`
}

// NodeAlertLine describes one health or threshold line on a Node summary card.
type NodeAlertLine struct {
	Text string `json:"text"`
	Tone string `json:"tone"`
}

// NodeSummary describes CPU, memory, pod usage and health notes for a single Node.
type NodeSummary struct {
	Name      string          `json:"name"`
	CPU       ResourceGauge   `json:"cpu"`
	Memory    ResourceGauge   `json:"memory"`
	Pods      ResourceGauge   `json:"pods"`
	Messages  []NodeAlertLine `json:"messages"`
}

// NodeAverageSummary holds cluster-wide mean node percentages (inclusive of min and max nodes).
type NodeAverageSummary struct {
	CPUPct           float64 `json:"cpuPct"`
	MemoryPct        float64 `json:"memoryPct"`
	PodsPct          float64 `json:"podsPct"`
	MetricsAvailable bool    `json:"metricsAvailable"`
}

// NamespaceWorkloadUsage holds live pod count and cluster-relative CPU/memory usage for a namespace.
type NamespaceWorkloadUsage struct {
	Namespace        string  `json:"namespace"`
	Pods             int     `json:"pods"`
	CPUMilli         int64   `json:"cpuMilli"`
	MemoryBytes      int64   `json:"memoryBytes"`
	CPUClusterPct    float64 `json:"cpuClusterPct"`
	MemoryClusterPct float64 `json:"memoryClusterPct"`
	CPUTone          string  `json:"cpuTone"`
	MemoryTone       string  `json:"memoryTone"`
}

// ClusterResourcesResult bundles cluster, node (highest/average/lowest), and per-namespace usage.
type ClusterResourcesResult struct {
	MetricsAvailable bool                     `json:"metricsAvailable"`
	Usage            []ResourceGauge          `json:"usage"`
	Allocation       []ResourceGauge          `json:"allocation"`
	HighestNode      *NodeSummary             `json:"highestNode,omitempty"`
	LowestNode       *NodeSummary             `json:"lowestNode,omitempty"`
	NodeAverage      NodeAverageSummary       `json:"nodeAverage"`
	NodeCount        int                      `json:"nodeCount"`
	Workloads        []NamespaceWorkloadUsage `json:"workloads"`
}

const (
	acceptPartialMetaList = "application/json;as=PartialObjectMetadataList;v=v1;g=meta.k8s.io"
	crdCacheTTL           = 5 * time.Minute
	healthCacheTTL        = 10 * time.Second
	helmSyncTTL           = 60 * time.Second
	defaultSnapshotHours  = 24
)

type crdCacheEntry struct {
	gvr       schema.GroupVersionResource
	found     bool
	checkedAt time.Time
}

type cachedHelmManifest struct {
	rv            string
	manifest      string
	syncStatus    string
	syncCheckedAt time.Time
}

type healthSnapshot struct {
	fetchedAt time.Time
	maxHours  int
	cards     []HealthCard
	events    []OverviewEvent
}

// ClusterHealth aggregates health counts across core resources, optional CRDs/Helm,
// and warning events / pod restarts within the trailing hours window.
func (s *Service) ClusterHealth(contextName string, hours int) (ClusterHealthResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return ClusterHealthResult{}, err
	}
	if hours <= 0 {
		hours = 7
	}
	now := time.Now().UTC()

	s.overviewMu.Lock()
	if snap, ok := s.healthCache[c]; ok && now.Sub(snap.fetchedAt) < healthCacheTTL && snap.maxHours >= hours {
		cards := snap.cards
		events := filterOverviewEventsByCutoff(snap.events, now.Add(-time.Duration(hours)*time.Hour))
		s.overviewMu.Unlock()
		return ClusterHealthResult{Cards: cards, Events: events, Hours: hours}, nil
	}
	s.overviewMu.Unlock()

	windowHours := defaultSnapshotHours
	if hours > windowHours {
		windowHours = hours
	}
	full, cacheable := s.computeClusterHealth(c, windowHours, now)

	if cacheable {
		s.overviewMu.Lock()
		if s.healthCache == nil {
			s.healthCache = map[*Clients]healthSnapshot{}
		}
		s.healthCache[c] = healthSnapshot{
			fetchedAt: now,
			maxHours:  windowHours,
			cards:     full.Cards,
			events:    full.Events,
		}
		s.overviewMu.Unlock()
	}

	return ClusterHealthResult{
		Cards:  full.Cards,
		Events: filterOverviewEventsByCutoff(full.Events, now.Add(-time.Duration(hours)*time.Hour)),
		Hours:  hours,
	}, nil
}

func (s *Service) lookupOptionalCRD(c *Clients, gk schema.GroupKind, now time.Time) (schema.GroupVersionResource, bool) {
	if c.Dynamic == nil || c.Mapper == nil {
		return schema.GroupVersionResource{}, false
	}
	s.overviewMu.Lock()
	if byGK := s.crdCache[c]; byGK != nil {
		if entry, ok := byGK[gk]; ok && now.Sub(entry.checkedAt) < crdCacheTTL {
			s.overviewMu.Unlock()
			return entry.gvr, entry.found
		}
	}
	s.overviewMu.Unlock()

	m, err := c.Mapper.RESTMapping(gk)
	entry := crdCacheEntry{checkedAt: now}
	if err == nil {
		entry.gvr = m.Resource
		entry.found = true
	}

	s.overviewMu.Lock()
	if s.crdCache == nil {
		s.crdCache = map[*Clients]map[schema.GroupKind]crdCacheEntry{}
	}
	if s.crdCache[c] == nil {
		s.crdCache[c] = map[schema.GroupKind]crdCacheEntry{}
	}
	s.crdCache[c][gk] = entry
	s.overviewMu.Unlock()
	return entry.gvr, entry.found
}

func filterOverviewEventsByCutoff(events []OverviewEvent, cutoff time.Time) []OverviewEvent {
	if len(events) == 0 {
		return nil
	}
	cutoffStr := cutoff.UTC().Format(time.RFC3339)
	out := make([]OverviewEvent, 0, len(events))
	for _, ev := range events {
		if ev.LastSeen >= cutoffStr {
			out = append(out, ev)
		}
		if len(out) >= 100 {
			break
		}
	}
	return out
}

func (s *Service) computeClusterHealth(c *Clients, hours int, now time.Time) (ClusterHealthResult, bool) {
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()

	var (
		nodes    *corev1.NodeList
		nodesErr error
		deps     *appsv1.DeploymentList
		ds       *appsv1.DaemonSetList
		sts      *appsv1.StatefulSetList
		jobs     *batchv1.JobList
		pvs      *corev1.PersistentVolumeList
		pvcs     *corev1.PersistentVolumeClaimList
		pods     *corev1.PodList
		podsErr  error
		events   *corev1.EventList
		helmCard HealthCard
		hasHelm  bool
		certs    *unstructured.UnstructuredList
		apps     *unstructured.UnstructuredList
	)

	var wg sync.WaitGroup
	wg.Add(10)
	go func() { defer wg.Done(); nodes, nodesErr = c.Typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); deps, _ = c.Typed.AppsV1().Deployments("").List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); ds, _ = c.Typed.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); sts, _ = c.Typed.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); jobs, _ = c.Typed.BatchV1().Jobs("").List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); pvs, _ = c.Typed.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); pvcs, _ = c.Typed.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); pods, podsErr = c.Typed.CoreV1().Pods("").List(ctx, metav1.ListOptions{}) }()
	go func() {
		defer wg.Done()
		events, _ = c.Typed.CoreV1().Events("").List(ctx, metav1.ListOptions{FieldSelector: "type=Warning"})
	}()
	go func() {
		defer wg.Done()
		helmCard, hasHelm = s.fetchHelmHealthSummary(ctx, c)
	}()

	if gvr, ok := s.lookupOptionalCRD(c, schema.GroupKind{Group: "cert-manager.io", Kind: "Certificate"}, now); ok {
		wg.Add(1)
		go func(gvr schema.GroupVersionResource) {
			defer wg.Done()
			certs, _ = c.Dynamic.Resource(gvr).Namespace("").List(ctx, metav1.ListOptions{})
		}(gvr)
	}
	if gvr, ok := s.lookupOptionalCRD(c, schema.GroupKind{Group: "argoproj.io", Kind: "Application"}, now); ok {
		wg.Add(1)
		go func(gvr schema.GroupVersionResource) {
			defer wg.Done()
			apps, _ = c.Dynamic.Resource(gvr).Namespace("").List(ctx, metav1.ListOptions{})
		}(gvr)
	}
	wg.Wait()

	cards := make([]HealthCard, 0, 10)
	addCard := func(c HealthCard) {
		if c.Total > 0 {
			cards = append(cards, c)
		}
	}
	addCard(summarizeNodeHealth(nodes))
	addCard(summarizeDeploymentHealth(deps))
	addCard(summarizeDaemonSetHealth(ds))
	addCard(summarizeStatefulSetHealth(sts))
	addCard(summarizeJobHealth(jobs))
	addCard(summarizePVHealth(pvs))
	addCard(summarizePVCHealth(pvcs))
	if certs != nil {
		addCard(summarizeDynamicReadyHealth("certs", "cert-manager.io", "Certificates", "cert-manager.io/Certificate", "certificate", "certificates", certs))
	}
	if apps != nil {
		addCard(summarizeArgoHealth(apps))
	}
	if hasHelm && helmCard.Total > 0 {
		cards = append(cards, helmCard)
	}

	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	recent := collectOverviewEvents(events, pods, cutoff)
	cacheable := ctx.Err() == nil && nodesErr == nil && podsErr == nil
	return ClusterHealthResult{
		Cards:  cards,
		Events: recent,
		Hours:  hours,
	}, cacheable
}

func (s *Service) fetchHelmHealthSummary(ctx context.Context, c *Clients) (HealthCard, bool) {
	// Fetch metadata only to avoid downloading full gzipped Helm chart payloads on every refresh.
	if raw, err := c.Typed.CoreV1().RESTClient().Get().
		AbsPath("/api/v1/secrets").
		Param("labelSelector", "owner=helm").
		SetHeader("Accept", acceptPartialMetaList).
		DoRaw(ctx); err == nil {
		var metaList metav1.PartialObjectMetadataList
		if json.Unmarshal(raw, &metaList) == nil {
			if latest, ok := latestHelmMeta(&metaList); ok {
				if len(latest) == 0 {
					return HealthCard{}, false
				}
				syncByKey := s.checkLatestHelmSync(ctx, c, latest)
				return summarizeHelmLatestMeta(latest, syncByKey), true
			}
		}
	}
	secrets, err := c.Typed.CoreV1().Secrets("").List(ctx, metav1.ListOptions{LabelSelector: "owner=helm"})
	if err != nil {
		return HealthCard{}, false
	}
	return summarizeHelmHealthWithSync(ctx, c, secrets)
}

type helmMetaRev struct {
	namespace  string
	secretName string
	rv         string
	version    int
	status     string
}

func latestHelmMeta(list *metav1.PartialObjectMetadataList) (map[string]helmMetaRev, bool) {
	if list == nil {
		return nil, false
	}
	latest := make(map[string]helmMetaRev)
	for i := range list.Items {
		m := &list.Items[i]
		name := m.Labels["name"]
		verStr := m.Labels["version"]
		status := m.Labels["status"]
		if name == "" || verStr == "" || status == "" {
			return nil, false
		}
		ver, err := strconv.Atoi(verStr)
		if err != nil {
			return nil, false
		}
		key := m.Namespace + "/" + name
		if prev, exists := latest[key]; !exists || ver > prev.version {
			latest[key] = helmMetaRev{
				namespace:  m.Namespace,
				secretName: m.Name,
				rv:         m.ResourceVersion,
				version:    ver,
				status:     status,
			}
		}
	}
	return latest, true
}

func (s *Service) checkLatestHelmSync(ctx context.Context, c *Clients, latest map[string]helmMetaRev) map[string]string {
	syncByKey := make(map[string]string, len(latest))
	if c == nil || c.Dynamic == nil || len(latest) == 0 {
		return syncByKey
	}
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for key, metaRev := range latest {
		if !strings.EqualFold(metaRev.status, "deployed") {
			continue
		}
		if metaRev.rv != "" {
			s.overviewMu.Lock()
			if entry, ok := s.helmCache[c][key]; ok && entry.rv == metaRev.rv && entry.syncStatus != "" && time.Since(entry.syncCheckedAt) < helmSyncTTL {
				syncByKey[key] = entry.syncStatus
				s.overviewMu.Unlock()
				continue
			}
			s.overviewMu.Unlock()
		}
		wg.Add(1)
		go func(k string, mr helmMetaRev) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			manifest, ok := s.getCachedHelmManifest(ctx, c, k, mr)
			if !ok {
				return
			}
			st := computeHelmResourceStatus(ctx, c, mr.namespace, manifest)
			if ctx.Err() == nil && st.SyncStatus != "" && mr.rv != "" {
				s.overviewMu.Lock()
				if byKey := s.helmCache[c]; byKey != nil {
					entry := byKey[k]
					if entry.rv == mr.rv {
						entry.syncStatus = st.SyncStatus
						entry.syncCheckedAt = time.Now().UTC()
						byKey[k] = entry
					}
				}
				s.overviewMu.Unlock()
			}
			mu.Lock()
			syncByKey[k] = st.SyncStatus
			mu.Unlock()
		}(key, metaRev)
	}
	wg.Wait()

	// Prune cache entries for releases no longer present.
	s.overviewMu.Lock()
	if byKey := s.helmCache[c]; byKey != nil {
		for k := range byKey {
			if _, ok := latest[k]; !ok {
				delete(byKey, k)
			}
		}
	}
	s.overviewMu.Unlock()
	return syncByKey
}

func (s *Service) getCachedHelmManifest(ctx context.Context, c *Clients, key string, mr helmMetaRev) (string, bool) {
	if mr.rv != "" {
		s.overviewMu.Lock()
		if entry, ok := s.helmCache[c][key]; ok && entry.rv == mr.rv {
			s.overviewMu.Unlock()
			return entry.manifest, true
		}
		s.overviewMu.Unlock()
	}
	sec, err := c.Typed.CoreV1().Secrets(mr.namespace).Get(ctx, mr.secretName, metav1.GetOptions{})
	if err != nil {
		return "", false
	}
	raw := sec.Data["release"]
	if len(raw) == 0 {
		return "", false
	}
	rel, err := decodeHelmReleaseData(raw)
	if err != nil {
		return "", false
	}
	rv := sec.ResourceVersion
	if rv == "" {
		rv = mr.rv
	}
	if rv != "" {
		s.overviewMu.Lock()
		if s.helmCache == nil {
			s.helmCache = map[*Clients]map[string]cachedHelmManifest{}
		}
		if s.helmCache[c] == nil {
			s.helmCache[c] = map[string]cachedHelmManifest{}
		}
		s.helmCache[c][key] = cachedHelmManifest{rv: rv, manifest: rel.Manifest}
		s.overviewMu.Unlock()
	}
	return rel.Manifest, true
}

func summarizeHelmLatestMeta(latest map[string]helmMetaRev, syncByKey map[string]string) HealthCard {
	healthy := 0
	for key, r := range latest {
		if strings.EqualFold(r.status, "deployed") && !strings.EqualFold(syncByKey[key], "Desynced") {
			healthy++
		}
	}
	return makeHealthCard("helm-releases", "Helm", "Releases", "helm.sh/Release", "healthy", "release", "releases", healthy, len(latest))
}

func summarizeHelmHealthMeta(list *metav1.PartialObjectMetadataList) (HealthCard, bool) {
	latest, ok := latestHelmMeta(list)
	if !ok {
		return HealthCard{}, false
	}
	if len(latest) == 0 {
		return HealthCard{}, true
	}
	return summarizeHelmLatestMeta(latest, nil), true
}

func makeHealthCard(id, subtitle, title, targetKind, verb, singular, plural string, healthy, total int) HealthCard {
	tone := "ok"
	var note string
	if total == 0 {
		note = "No " + plural + " found."
	} else if healthy == total {
		if verb == "succeed" {
			note = "All " + plural + " succeeded."
		} else {
			note = "All " + plural + " are healthy."
		}
	} else {
		unhealthy := total - healthy
		if healthy == 0 {
			tone = "bad"
			note = "All " + plural + " need attention."
		} else {
			tone = "warn"
			if unhealthy == 1 {
				note = fmt.Sprintf("1 %s needs attention.", singular)
			} else {
				note = fmt.Sprintf("%d %s need attention.", unhealthy, plural)
			}
		}
	}
	return HealthCard{
		ID:         id,
		Subtitle:   subtitle,
		Title:      title,
		TargetKind: targetKind,
		Healthy:    healthy,
		Total:      total,
		Verb:       verb,
		Tone:       tone,
		Note:       note,
	}
}

func summarizeNodeHealth(list *corev1.NodeList) HealthCard {
	if list == nil {
		return makeHealthCard("nodes", "", "Nodes", "/Node", "healthy", "node", "nodes", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		if isNodeHealthy(&list.Items[i]) {
			healthy++
		}
	}
	return makeHealthCard("nodes", "", "Nodes", "/Node", "healthy", "node", "nodes", healthy, len(list.Items))
}

func isNodeHealthy(n *corev1.Node) bool {
	if n.Spec.Unschedulable {
		return false
	}
	ready := false
	for _, cond := range n.Status.Conditions {
		switch cond.Type {
		case corev1.NodeReady:
			ready = cond.Status == corev1.ConditionTrue
		case corev1.NodeMemoryPressure, corev1.NodeDiskPressure, corev1.NodePIDPressure, corev1.NodeNetworkUnavailable:
			if cond.Status == corev1.ConditionTrue {
				return false
			}
		}
	}
	return ready
}

func summarizeDeploymentHealth(list *appsv1.DeploymentList) HealthCard {
	if list == nil {
		return makeHealthCard("deployments", "", "Deployments", "apps/Deployment", "healthy", "deployment", "deployments", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		d := &list.Items[i]
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		if d.Status.ObservedGeneration >= d.Generation &&
			d.Status.UpdatedReplicas == desired &&
			d.Status.ReadyReplicas == desired &&
			d.Status.AvailableReplicas == desired {
			healthy++
		}
	}
	return makeHealthCard("deployments", "", "Deployments", "apps/Deployment", "healthy", "deployment", "deployments", healthy, len(list.Items))
}

func summarizeDaemonSetHealth(list *appsv1.DaemonSetList) HealthCard {
	if list == nil {
		return makeHealthCard("daemonsets", "", "Daemonsets", "apps/DaemonSet", "healthy", "daemonset", "daemonsets", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		d := &list.Items[i]
		desired := d.Status.DesiredNumberScheduled
		if d.Status.ObservedGeneration >= d.Generation &&
			(desired == 0 || (d.Status.NumberReady == desired && d.Status.UpdatedNumberScheduled == desired && d.Status.NumberAvailable == desired)) {
			healthy++
		}
	}
	return makeHealthCard("daemonsets", "", "Daemonsets", "apps/DaemonSet", "healthy", "daemonset", "daemonsets", healthy, len(list.Items))
}

func summarizeStatefulSetHealth(list *appsv1.StatefulSetList) HealthCard {
	if list == nil {
		return makeHealthCard("statefulsets", "", "Statefulsets", "apps/StatefulSet", "healthy", "statefulset", "statefulsets", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		st := &list.Items[i]
		desired := int32(1)
		if st.Spec.Replicas != nil {
			desired = *st.Spec.Replicas
		}
		if st.Status.ObservedGeneration >= st.Generation &&
			st.Status.ReadyReplicas == desired &&
			st.Status.CurrentReplicas == desired &&
			st.Status.UpdatedReplicas == desired {
			healthy++
		}
	}
	return makeHealthCard("statefulsets", "", "Statefulsets", "apps/StatefulSet", "healthy", "statefulset", "statefulsets", healthy, len(list.Items))
}

func summarizeJobHealth(list *batchv1.JobList) HealthCard {
	if list == nil {
		return makeHealthCard("jobs", "", "Jobs", "batch/Job", "succeed", "job", "jobs", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		j := &list.Items[i]
		done := false
		for _, cond := range j.Status.Conditions {
			if cond.Type == batchv1.JobComplete && cond.Status == corev1.ConditionTrue {
				done = true
				break
			}
		}
		if !done && j.Spec.Completions != nil && *j.Spec.Completions > 0 && j.Status.Succeeded >= *j.Spec.Completions && j.Status.Failed == 0 {
			done = true
		}
		if done {
			healthy++
		}
	}
	return makeHealthCard("jobs", "", "Jobs", "batch/Job", "succeed", "job", "jobs", healthy, len(list.Items))
}

func summarizePVHealth(list *corev1.PersistentVolumeList) HealthCard {
	if list == nil {
		return makeHealthCard("pvs", "", "PVs", "/PersistentVolume", "healthy", "PV", "PVs", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		p := list.Items[i].Status.Phase
		if p == corev1.VolumeBound || p == corev1.VolumeAvailable {
			healthy++
		}
	}
	return makeHealthCard("pvs", "", "PVs", "/PersistentVolume", "healthy", "PV", "PVs", healthy, len(list.Items))
}

func summarizePVCHealth(list *corev1.PersistentVolumeClaimList) HealthCard {
	if list == nil {
		return makeHealthCard("pvcs", "", "PVCs", "/PersistentVolumeClaim", "healthy", "PVC", "PVCs", 0, 0)
	}
	healthy := 0
	for i := range list.Items {
		if list.Items[i].Status.Phase == corev1.ClaimBound {
			healthy++
		}
	}
	return makeHealthCard("pvcs", "", "PVCs", "/PersistentVolumeClaim", "healthy", "PVC", "PVCs", healthy, len(list.Items))
}

func summarizeDynamicReadyHealth(id, subtitle, title, targetKind, singular, plural string, list *unstructured.UnstructuredList) HealthCard {
	healthy := 0
	for i := range list.Items {
		conds, _, _ := unstructured.NestedSlice(list.Items[i].Object, "status", "conditions")
		for _, raw := range conds {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if m["type"] == "Ready" && m["status"] == "True" {
				healthy++
				break
			}
		}
	}
	return makeHealthCard(id, subtitle, title, targetKind, "healthy", singular, plural, healthy, len(list.Items))
}

func summarizeArgoHealth(list *unstructured.UnstructuredList) HealthCard {
	healthy := 0
	for i := range list.Items {
		h, _, _ := unstructured.NestedString(list.Items[i].Object, "status", "health", "status")
		if strings.EqualFold(h, "Healthy") {
			healthy++
		}
	}
	return makeHealthCard("argo-apps", "argoproj.io", "Applications", "argoproj.io/Application", "healthy", "application", "applications", healthy, len(list.Items))
}

func summarizeHelmHealthWithSync(ctx context.Context, c *Clients, secrets *corev1.SecretList) (HealthCard, bool) {
	if secrets == nil || len(secrets.Items) == 0 {
		return HealthCard{}, false
	}
	tracker := newHelmTracker()
	latestManifest := map[string]struct {
		ns       string
		version  int
		manifest string
	}{}
	for i := range secrets.Items {
		sec := &secrets.Items[i]
		raw := sec.Data["release"]
		if len(raw) == 0 {
			continue
		}
		rel, err := decodeHelmReleaseData(raw)
		if err != nil || rel.Name == "" {
			continue
		}
		ns := rel.Namespace
		if ns == "" {
			ns = sec.Namespace
		}
		key := ns + "/" + rel.Name
		tracker.putSecret(sec)
		if prev, ok := latestManifest[key]; !ok || rel.Version > prev.version {
			latestManifest[key] = struct {
				ns       string
				version  int
				manifest string
			}{ns: ns, version: rel.Version, manifest: rel.Manifest}
		}
	}
	rows := tracker.allLatestRows()
	if len(rows) == 0 {
		return HealthCard{}, false
	}
	syncByKey := map[string]string{}
	if c != nil && c.Dynamic != nil {
		var mu sync.Mutex
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for _, r := range rows {
			status := ""
			if len(r.Cells) > 2 {
				status = r.Cells[2]
			}
			lm, ok := latestManifest[r.Key]
			if !ok || !strings.EqualFold(status, "deployed") {
				continue
			}
			wg.Add(1)
			go func(k, ns, manifest string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				st := computeHelmResourceStatus(ctx, c, ns, manifest)
				mu.Lock()
				syncByKey[k] = st.SyncStatus
				mu.Unlock()
			}(r.Key, lm.ns, lm.manifest)
		}
		wg.Wait()
	}
	healthy := 0
	for _, r := range rows {
		status := ""
		if len(r.Cells) > 2 {
			status = r.Cells[2]
		}
		if strings.EqualFold(status, "deployed") && !strings.EqualFold(syncByKey[r.Key], "Desynced") {
			healthy++
		}
	}
	return makeHealthCard("helm-releases", "Helm", "Releases", "helm.sh/Release", "healthy", "release", "releases", healthy, len(rows)), true
}

func summarizeHelmHealth(secrets *corev1.SecretList) (HealthCard, bool) {
	return summarizeHelmHealthWithSync(context.Background(), nil, secrets)
}

func collectOverviewEvents(events *corev1.EventList, pods *corev1.PodList, cutoff time.Time) []OverviewEvent {
	var out []OverviewEvent
	if events != nil {
		for _, ev := range events.Items {
			if ev.Type != corev1.EventTypeWarning {
				continue
			}
			ts := eventTimeUTC(ev)
			if ts.IsZero() || ts.Before(cutoff) {
				continue
			}
			count := ev.Count
			if ev.Series != nil && ev.Series.Count > count {
				count = ev.Series.Count
			}
			if count == 0 {
				count = 1
			}
			out = append(out, OverviewEvent{
				Kind:      ev.InvolvedObject.Kind,
				Namespace: ev.InvolvedObject.Namespace,
				Name:      ev.InvolvedObject.Name,
				Reason:    ev.Reason,
				Message:   ev.Message,
				Count:     count,
				LastSeen:  ts.Format(time.RFC3339),
				Tone:      "warn",
			})
		}
	}
	if pods != nil {
		for i := range pods.Items {
			p := &pods.Items[i]
			allStatuses := append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...)
			allStatuses = append(allStatuses, p.Status.ContainerStatuses...)
			for _, cs := range allStatuses {
				term := cs.LastTerminationState.Terminated
				if cs.RestartCount <= 0 || term == nil || term.FinishedAt.IsZero() {
					continue
				}
				ft := term.FinishedAt.Time.UTC()
				if ft.Before(cutoff) {
					continue
				}
				reason := term.Reason
				if reason == "" {
					reason = fmt.Sprintf("ContainerRestart (exit %d)", term.ExitCode)
				}
				tone := "warn"
				if term.ExitCode != 0 {
					tone = "bad"
				}
				msg := fmt.Sprintf("Container %q restarted", cs.Name)
				if term.Message != "" {
					msg += ": " + term.Message
				}
				out = append(out, OverviewEvent{
					Kind:      "Pod",
					Namespace: p.Namespace,
					Name:      p.Name,
					Reason:    reason,
					Message:   msg,
					Count:     cs.RestartCount,
					LastSeen:  ft.Format(time.RFC3339),
					Tone:      tone,
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen != out[j].LastSeen {
			return out[i].LastSeen > out[j].LastSeen
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func eventTimeUTC(ev corev1.Event) time.Time {
	if ev.Series != nil && !ev.Series.LastObservedTime.IsZero() {
		return ev.Series.LastObservedTime.Time.UTC()
	}
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time.UTC()
	}
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time.UTC()
	}
	return ev.CreationTimestamp.Time.UTC()
}

type nodeMetricsListPayload struct {
	Items []struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Usage struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	} `json:"items"`
}

// ClusterResources computes cluster-level CPU/memory/pod usage & allocation,
// highest/average/lowest node usage, and per-namespace workload resource usage.
func (s *Service) ClusterResources(contextName string) (ClusterResourcesResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return ClusterResourcesResult{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()

	var (
		nodes          *corev1.NodeList
		nodesErr       error
		pods           *corev1.PodList
		nodeMetricsRaw []byte
		nodeMetricsErr error
		podMetricsRaw  []byte
		podMetricsErr  error
	)

	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); nodes, nodesErr = c.Typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{}) }()
	go func() { defer wg.Done(); pods, _ = c.Typed.CoreV1().Pods("").List(ctx, metav1.ListOptions{}) }()
	go func() {
		defer wg.Done()
		nodeMetricsRaw, nodeMetricsErr = c.Typed.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").DoRaw(ctx)
	}()
	go func() {
		defer wg.Done()
		podMetricsRaw, podMetricsErr = c.Typed.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1/pods").DoRaw(ctx)
	}()
	wg.Wait()

	if nodesErr != nil {
		return ClusterResourcesResult{}, nodesErr
	}

	nodeMetrics := map[string]ContainerMetrics{}
	nodeMetricsAvail := nodeMetricsErr == nil
	if nodeMetricsAvail {
		nodeMetrics = parseNodeMetricsListJSON(nodeMetricsRaw)
	}
	podMetricsAvail := podMetricsErr == nil

	var podMetrics map[string]ContainerMetrics
	if podMetricsAvail {
		podMetrics = parseAllPodsMetricsJSON(podMetricsRaw)
	}
	var rawPodList podMetricsListPayload
	if podMetricsAvail {
		_ = json.Unmarshal(podMetricsRaw, &rawPodList)
	}
	_ = podMetrics // namespace aggregation uses rawPodList containers cleanly

	return computeClusterResources(nodes, pods, nodeMetrics, &rawPodList, nodeMetricsAvail, podMetricsAvail), nil
}

func parseNodeMetricsListJSON(raw []byte) map[string]ContainerMetrics {
	var list nodeMetricsListPayload
	if err := json.Unmarshal(raw, &list); err != nil {
		return map[string]ContainerMetrics{}
	}
	out := make(map[string]ContainerMetrics, len(list.Items))
	for _, item := range list.Items {
		out[item.Metadata.Name] = parseContainerUsage(item.Usage.CPU, item.Usage.Memory)
	}
	return out
}

func computeClusterResources(
	nodes *corev1.NodeList,
	pods *corev1.PodList,
	nodeMetrics map[string]ContainerMetrics,
	podMetricsList *podMetricsListPayload,
	nodeMetricsAvailable bool,
	podMetricsAvailable bool,
) ClusterResourcesResult {
	var (
		clusterCPUAlloc int64
		clusterMemAlloc int64
		clusterPodsCap  int64
		clusterCPUUsed  int64
		clusterMemUsed  int64
		clusterCPUReq   int64
		clusterMemReq   int64
		totalActivePods int64
	)

	nodePodCounts := map[string]int64{}
	nsPodCounts := map[string]int{}
	if pods != nil {
		for i := range pods.Items {
			p := &pods.Items[i]
			if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			totalActivePods++
			nsPodCounts[p.Namespace]++
			if p.Spec.NodeName != "" {
				nodePodCounts[p.Spec.NodeName]++
			}
			cpuReq, memReq := effectivePodRequests(p)
			clusterCPUReq += cpuReq
			clusterMemReq += memReq
		}
	}

	type scoredNode struct {
		summary NodeSummary
		score   float64
		cpuPct  float64
		memPct  float64
		podsPct float64
	}

	nodeCount := 0
	var scored []scoredNode
	if nodes != nil {
		nodeCount = len(nodes.Items)
		scored = make([]scoredNode, 0, nodeCount)
		for i := range nodes.Items {
			n := &nodes.Items[i]
			cpuAlloc, memAlloc, podsCap := nodeAllocatable(n)
			clusterCPUAlloc += cpuAlloc
			clusterMemAlloc += memAlloc
			clusterPodsCap += podsCap

			podCnt := nodePodCounts[n.Name]
			u, hasU := nodeMetrics[n.Name]
			nodeMetricsOK := nodeMetricsAvailable && hasU
			if nodeMetricsOK {
				clusterCPUUsed += u.CPUMilli
				clusterMemUsed += u.MemoryBytes
			}

			cpuPct := pctOf(u.CPUMilli, cpuAlloc)
			memPct := pctOf(u.MemoryBytes, memAlloc)
			podsPct := pctOf(podCnt, podsCap)

			cpuGauge := ResourceGauge{
				Label:     "CPU",
				UsedText:  valueOrNA(nodeMetricsOK, fmtCPUMilli(u.CPUMilli)),
				TotalText: fmtCPUMilli(cpuAlloc),
				Pct:       cpuPct,
				Tone:      pctTone(cpuPct),
				Available: nodeMetricsOK,
			}
			memGauge := ResourceGauge{
				Label:     "Memory",
				UsedText:  valueOrNA(nodeMetricsOK, fmtMemBytes(u.MemoryBytes)),
				TotalText: fmtMemBytes(memAlloc),
				Pct:       memPct,
				Tone:      pctTone(memPct),
				Available: nodeMetricsOK,
			}
			podsGauge := ResourceGauge{
				Label:     "Pods",
				UsedText:  strconv.FormatInt(podCnt, 10),
				TotalText: strconv.FormatInt(podsCap, 10),
				Pct:       podsPct,
				Tone:      pctTone(podsPct),
				Available: true,
			}

			score := podsPct
			if nodeMetricsOK {
				score = (cpuPct + memPct) / 2
			}
			scored = append(scored, scoredNode{
				summary: NodeSummary{
					Name:     n.Name,
					CPU:      cpuGauge,
					Memory:   memGauge,
					Pods:     podsGauge,
					Messages: nodeHealthMessages(n, nodeMetricsOK, cpuPct, memPct, podCnt),
				},
				score:   score,
				cpuPct:  cpuPct,
				memPct:  memPct,
				podsPct: podsPct,
			})
		}
	}

	var avg NodeAverageSummary
	avg.MetricsAvailable = nodeMetricsAvailable
	if len(scored) > 0 {
		var sumCPU, sumMem, sumPods float64
		for _, sn := range scored {
			sumCPU += sn.cpuPct
			sumMem += sn.memPct
			sumPods += sn.podsPct
		}
		nF := float64(len(scored))
		avg.CPUPct = math.Round(sumCPU / nF)
		avg.MemoryPct = math.Round(sumMem / nF)
		avg.PodsPct = math.Round(sumPods / nF)
	}

	var highest, lowest *NodeSummary
	if len(scored) > 0 {
		sort.Slice(scored, func(i, j int) bool {
			if scored[i].score != scored[j].score {
				return scored[i].score > scored[j].score
			}
			return scored[i].summary.Name < scored[j].summary.Name
		})
		hi := scored[0].summary
		highest = &hi
		if len(scored) > 1 {
			lo := scored[len(scored)-1].summary
			lowest = &lo
		}
	}

	clusterCPUPct := pctOf(clusterCPUUsed, clusterCPUAlloc)
	clusterMemPct := pctOf(clusterMemUsed, clusterMemAlloc)
	usage := []ResourceGauge{
		{
			Label:     "CPU",
			UsedText:  valueOrNA(nodeMetricsAvailable, fmtCPUMilli(clusterCPUUsed)),
			TotalText: fmtCPUMilli(clusterCPUAlloc),
			Pct:       clusterCPUPct,
			Tone:      pctTone(clusterCPUPct),
			Available: nodeMetricsAvailable,
		},
		{
			Label:     "Memory",
			UsedText:  valueOrNA(nodeMetricsAvailable, fmtMemBytes(clusterMemUsed)),
			TotalText: fmtMemBytes(clusterMemAlloc),
			Pct:       clusterMemPct,
			Tone:      pctTone(clusterMemPct),
			Available: nodeMetricsAvailable,
		},
	}

	allocCPUPct := pctOf(clusterCPUReq, clusterCPUAlloc)
	allocMemPct := pctOf(clusterMemReq, clusterMemAlloc)
	allocPodsPct := pctOf(totalActivePods, clusterPodsCap)
	allocation := []ResourceGauge{
		{
			Label:     "CPU",
			UsedText:  fmtCPUMilli(clusterCPUReq),
			TotalText: fmtCPUMilli(clusterCPUAlloc),
			Pct:       allocCPUPct,
			Tone:      pctTone(allocCPUPct),
			Available: true,
		},
		{
			Label:     "Memory",
			UsedText:  fmtMemBytes(clusterMemReq),
			TotalText: fmtMemBytes(clusterMemAlloc),
			Pct:       allocMemPct,
			Tone:      pctTone(allocMemPct),
			Available: true,
		},
		{
			Label:     "Pods",
			UsedText:  strconv.FormatInt(totalActivePods, 10),
			TotalText: strconv.FormatInt(clusterPodsCap, 10),
			Pct:       allocPodsPct,
			Tone:      pctTone(allocPodsPct),
			Available: true,
		},
	}

	// Aggregate per-namespace workload metrics and scale bar % to total cluster allocatable capacity.
	nsUsage := map[string]ContainerMetrics{}
	if podMetricsAvailable && podMetricsList != nil {
		for _, item := range podMetricsList.Items {
			ns := item.Metadata.Namespace
			cur := nsUsage[ns]
			for _, ct := range item.Containers {
				u := parseContainerUsage(ct.Usage.CPU, ct.Usage.Memory)
				cur.CPUMilli += u.CPUMilli
				cur.MemoryBytes += u.MemoryBytes
			}
			nsUsage[ns] = cur
		}
	}

	nsSet := make(map[string]struct{}, len(nsPodCounts)+len(nsUsage))
	for ns := range nsPodCounts {
		nsSet[ns] = struct{}{}
	}
	for ns := range nsUsage {
		nsSet[ns] = struct{}{}
	}
	workloads := make([]NamespaceWorkloadUsage, 0, len(nsSet))
	for ns := range nsSet {
		u := nsUsage[ns]
		cpuPct := pctOfExact(u.CPUMilli, clusterCPUAlloc)
		memPct := pctOfExact(u.MemoryBytes, clusterMemAlloc)
		workloads = append(workloads, NamespaceWorkloadUsage{
			Namespace:        ns,
			Pods:             nsPodCounts[ns],
			CPUMilli:         u.CPUMilli,
			MemoryBytes:      u.MemoryBytes,
			CPUClusterPct:    cpuPct,
			MemoryClusterPct: memPct,
			CPUTone:          pctTone(cpuPct),
			MemoryTone:       pctTone(memPct),
		})
	}
	sort.Slice(workloads, func(i, j int) bool {
		if workloads[i].CPUMilli != workloads[j].CPUMilli {
			return workloads[i].CPUMilli > workloads[j].CPUMilli
		}
		if workloads[i].MemoryBytes != workloads[j].MemoryBytes {
			return workloads[i].MemoryBytes > workloads[j].MemoryBytes
		}
		if workloads[i].Pods != workloads[j].Pods {
			return workloads[i].Pods > workloads[j].Pods
		}
		return workloads[i].Namespace < workloads[j].Namespace
	})

	return ClusterResourcesResult{
		MetricsAvailable: nodeMetricsAvailable || podMetricsAvailable,
		Usage:            usage,
		Allocation:       allocation,
		HighestNode:      highest,
		LowestNode:       lowest,
		NodeAverage:      avg,
		NodeCount:        nodeCount,
		Workloads:        workloads,
	}
}

func nodeAllocatable(n *corev1.Node) (cpuMilli, memBytes, pods int64) {
	pick := func(res corev1.ResourceName) (int64, bool) {
		if q, ok := n.Status.Allocatable[res]; ok {
			return q.Value(), true
		}
		if q, ok := n.Status.Capacity[res]; ok {
			return q.Value(), true
		}
		return 0, false
	}
	if q, ok := n.Status.Allocatable[corev1.ResourceCPU]; ok {
		cpuMilli = q.MilliValue()
	} else if q, ok := n.Status.Capacity[corev1.ResourceCPU]; ok {
		cpuMilli = q.MilliValue()
	}
	if v, ok := pick(corev1.ResourceMemory); ok {
		memBytes = v
	}
	if v, ok := pick(corev1.ResourcePods); ok {
		pods = v
	}
	return cpuMilli, memBytes, pods
}

func effectivePodRequests(p *corev1.Pod) (cpuMilli, memBytes int64) {
	for _, c := range p.Spec.Containers {
		if q, ok := c.Resources.Requests[corev1.ResourceCPU]; ok {
			cpuMilli += q.MilliValue()
		}
		if q, ok := c.Resources.Requests[corev1.ResourceMemory]; ok {
			memBytes += q.Value()
		}
	}
	for _, ic := range p.Spec.InitContainers {
		if q, ok := ic.Resources.Requests[corev1.ResourceCPU]; ok && q.MilliValue() > cpuMilli {
			cpuMilli = q.MilliValue()
		}
		if q, ok := ic.Resources.Requests[corev1.ResourceMemory]; ok && q.Value() > memBytes {
			memBytes = q.Value()
		}
	}
	return cpuMilli, memBytes
}

func nodeHealthMessages(n *corev1.Node, metricsOK bool, cpuPct, memPct float64, podCnt int64) []NodeAlertLine {
	var msgs []NodeAlertLine
	if n.Spec.Unschedulable {
		msgs = append(msgs, NodeAlertLine{Text: "Node is cordoned.", Tone: "warn"})
	}
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady && cond.Status != corev1.ConditionTrue {
			msgs = append(msgs, NodeAlertLine{Text: "Node is NotReady.", Tone: "bad"})
		} else if (cond.Type == corev1.NodeMemoryPressure || cond.Type == corev1.NodeDiskPressure || cond.Type == corev1.NodePIDPressure || cond.Type == corev1.NodeNetworkUnavailable) && cond.Status == corev1.ConditionTrue {
			msgs = append(msgs, NodeAlertLine{Text: string(cond.Type) + " detected.", Tone: "bad"})
		}
	}
	if metricsOK {
		if cpuPct >= 85 {
			msgs = append(msgs, NodeAlertLine{Text: "CPU usage exceeds 85%.", Tone: pctTone(cpuPct)})
		}
		if memPct >= 85 {
			msgs = append(msgs, NodeAlertLine{Text: "Memory usage exceeds 85%.", Tone: pctTone(memPct)})
		}
	}
	if podCnt > 100 {
		msgs = append(msgs, NodeAlertLine{Text: "Above 100 pods is running.", Tone: "warn"})
	}
	if len(msgs) == 0 {
		msgs = append(msgs, NodeAlertLine{Text: "Node is healthy.", Tone: "ok"})
	}
	return msgs
}

func pctOf(num, denom int64) float64 {
	if denom <= 0 || num <= 0 {
		return 0
	}
	return math.Min(100, math.Round((float64(num)/float64(denom))*100))
}

func pctOfExact(num, denom int64) float64 {
	if denom <= 0 || num <= 0 {
		return 0
	}
	return math.Min(100, (float64(num)/float64(denom))*100)
}

func pctTone(pct float64) string {
	if pct >= 95 {
		return "bad"
	}
	if pct >= 80 {
		return "warn"
	}
	return "ok"
}

func valueOrNA(ok bool, val string) string {
	if !ok {
		return "N/A"
	}
	return val
}

func fmtCPUMilli(milli int64) string {
	if milli < 0 {
		milli = 0
	}
	return strconv.FormatInt(milli, 10) + "m"
}

func fmtMemBytes(bytes int64) string {
	if bytes <= 0 {
		return "0Mi"
	}
	const gi = 1024 * 1024 * 1024
	const mi = 1024 * 1024
	const ki = 1024
	if bytes >= gi {
		v := float64(bytes) / float64(gi)
		if math.Mod(float64(bytes), float64(gi)) == 0 {
			return fmt.Sprintf("%.0fGi", v)
		}
		decimals := 2
		if v >= 10 {
			decimals = 1
		}
		s := strconv.FormatFloat(v, 'f', decimals, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return s + "Gi"
	}
	if bytes >= mi {
		v := float64(bytes) / float64(mi)
		if math.Mod(float64(bytes), float64(mi)) == 0 {
			return fmt.Sprintf("%.0fMi", v)
		}
		decimals := 1
		if v >= 10 {
			decimals = 0
		}
		s := strconv.FormatFloat(v, 'f', decimals, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return s + "Mi"
	}
	if bytes >= ki {
		return fmt.Sprintf("%dKi", (bytes+ki/2)/ki)
	}
	return fmt.Sprintf("%dB", bytes)
}

var _ = meta.NoKindMatchError{}
