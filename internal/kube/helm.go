package kube

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"
)

const (
	HelmGroup    = "helm.sh"
	HelmVersion  = "v1"
	HelmResource = "releases"
	HelmKind     = "Release"

	maxHelmReleaseBytes = 64 << 20 // 64 MiB safety cap for gzip decompression
)

func isHelmReleaseRef(ref ResourceRef) bool {
	return ref.Group == HelmGroup && ref.Resource == HelmResource
}

// HelmRevisionInfo summarizes one revision in a Helm release's history.
type HelmRevisionInfo struct {
	Revision    int    `json:"revision"`
	Updated     string `json:"updated"`
	Status      string `json:"status"`
	Chart       string `json:"chart"`
	AppVersion  string `json:"appVersion"`
	Description string `json:"description"`
}

// HelmResourceStatus summarizes live cluster state vs desired manifest resources.
type HelmResourceStatus struct {
	SyncStatus string   `json:"syncStatus"`
	Desired    int      `json:"desired"`
	Present    int      `json:"present"`
	Ready      int      `json:"ready"`
	Missing    int      `json:"missing"`
	Drifted    int      `json:"drifted"`
	Diffs      []string `json:"diffs,omitempty"`
}

// HelmReleaseDetail bundles full inspection data for a selected Helm release.
type HelmReleaseDetail struct {
	Name           string             `json:"name"`
	Namespace      string             `json:"namespace"`
	Revision       int                `json:"revision"`
	Status         string             `json:"status"`
	Description    string             `json:"description"`
	FirstDeployed  string             `json:"firstDeployed"`
	LastDeployed   string             `json:"lastDeployed"`
	Chart          string             `json:"chart"`
	ChartVersion   string             `json:"chartVersion"`
	AppVersion     string             `json:"appVersion"`
	Notes          string             `json:"notes"`
	UserValues     string             `json:"userValues"`
	MergedValues   string             `json:"mergedValues"`
	Manifest       string             `json:"manifest"`
	History        []HelmRevisionInfo `json:"history"`
	ResourceStatus HelmResourceStatus `json:"resourceStatus"`
}

// Internal wire structures matching Helm v3/v4 in-cluster release JSON.
type helmRelease struct {
	Name      string            `json:"name"`
	Info      *helmInfo         `json:"info,omitempty"`
	Chart     *helmChart        `json:"chart,omitempty"`
	Config    map[string]any    `json:"config,omitempty"`
	Manifest  string            `json:"manifest,omitempty"`
	Hooks     []any             `json:"hooks,omitempty"`
	Version   int               `json:"version,omitempty"`
	Namespace string            `json:"namespace,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type helmInfo struct {
	FirstDeployed string `json:"first_deployed,omitempty"`
	LastDeployed  string `json:"last_deployed,omitempty"`
	Deleted       string `json:"deleted,omitempty"`
	Description   string `json:"description,omitempty"`
	Status        string `json:"status,omitempty"`
	Notes         string `json:"notes,omitempty"`
}

type helmChart struct {
	Metadata     *helmChartMeta `json:"metadata,omitempty"`
	Lock         any            `json:"lock,omitempty"`
	Templates    []*helmFile    `json:"templates,omitempty"`
	Values       map[string]any `json:"values,omitempty"`
	Schema       []byte         `json:"schema,omitempty"`
	Files        []*helmFile    `json:"files,omitempty"`
	Dependencies []*helmChart   `json:"dependencies,omitempty"`
}

type helmChartMeta struct {
	Name         string            `json:"name,omitempty"`
	Home         string            `json:"home,omitempty"`
	Sources      []string          `json:"sources,omitempty"`
	Version      string            `json:"version,omitempty"`
	Description  string            `json:"description,omitempty"`
	Keywords     []string          `json:"keywords,omitempty"`
	Maintainers  []any             `json:"maintainers,omitempty"`
	Icon         string            `json:"icon,omitempty"`
	APIVersion   string            `json:"apiVersion,omitempty"`
	Condition    string            `json:"condition,omitempty"`
	Tags         string            `json:"tags,omitempty"`
	AppVersion   string            `json:"appVersion,omitempty"`
	Deprecated   bool              `json:"deprecated,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
	KubeVersion  string            `json:"kubeVersion,omitempty"`
	Dependencies []any             `json:"dependencies,omitempty"`
	Type         string            `json:"type,omitempty"`
}

type helmFile struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

var helmColumns = []Column{
	{Name: "Name", Type: "string"},
	{Name: "Revision", Type: "integer"},
	{Name: "Status", Type: "string"},
	{Name: "Chart", Type: "string"},
	{Name: "App Version", Type: "string"},
	{Name: "Sync Status", Type: "string"},
}

// decodeHelmReleaseData decodes a Helm release payload from Secret.Data["release"]
// (or ConfigMap.Data["release"]), handling base64 + optional gzip layers.
func decodeHelmReleaseData(raw []byte) (*helmRelease, error) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return nil, errors.New("empty helm release payload")
	}
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		decoded, err := base64.StdEncoding.DecodeString(string(b))
		if err != nil {
			return nil, fmt.Errorf("base64 decode helm release: %w", err)
		}
		b = decoded
	}
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("gunzip helm release: %w", err)
		}
		defer zr.Close()
		b, err = io.ReadAll(io.LimitReader(zr, maxHelmReleaseBytes))
		if err != nil {
			return nil, fmt.Errorf("read gunzipped helm release: %w", err)
		}
	}
	var rel helmRelease
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, fmt.Errorf("unmarshal helm release: %w", err)
	}
	return &rel, nil
}

// encodeHelmReleaseData serializes a Helm release into the standard
// base64(gzip(json)) byte payload stored in Secret.Data["release"].
func encodeHelmReleaseData(rel *helmRelease) ([]byte, error) {
	rawJSON, err := json.Marshal(rel)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(rawJSON); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return []byte(base64.StdEncoding.EncodeToString(buf.Bytes())), nil
}

func helmSecretName(releaseName string, revision int) string {
	return fmt.Sprintf("sh.helm.release.v1.%s.v%d", releaseName, revision)
}

func (r *helmRelease) chartFullName() string {
	if r.Chart == nil || r.Chart.Metadata == nil {
		return ""
	}
	m := r.Chart.Metadata
	if m.Name != "" && m.Version != "" {
		return m.Name + "-" + m.Version
	}
	return m.Name
}

func (r *helmRelease) chartName() string {
	if r.Chart == nil || r.Chart.Metadata == nil {
		return ""
	}
	return r.Chart.Metadata.Name
}

func (r *helmRelease) chartVersion() string {
	if r.Chart == nil || r.Chart.Metadata == nil {
		return ""
	}
	return r.Chart.Metadata.Version
}

func (r *helmRelease) appVersion() string {
	if r.Chart == nil || r.Chart.Metadata == nil {
		return ""
	}
	return r.Chart.Metadata.AppVersion
}

func (r *helmRelease) status() string {
	if r.Info == nil || r.Info.Status == "" {
		return "unknown"
	}
	return r.Info.Status
}

func (r *helmRelease) lastDeployed() string {
	if r.Info == nil {
		return ""
	}
	if r.Info.LastDeployed != "" {
		return r.Info.LastDeployed
	}
	return r.Info.FirstDeployed
}

func helmReleaseRow(rel *helmRelease, fallbackNS string) Row {
	ns := rel.Namespace
	if ns == "" {
		ns = fallbackNS
	}
	key := ns + "/" + rel.Name
	created := ""
	if ts := rel.lastDeployed(); ts != "" {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			created = t.UTC().Format("2006-01-02T15:04:05Z")
		} else if t, err := time.Parse(time.RFC3339, ts); err == nil {
			created = t.UTC().Format("2006-01-02T15:04:05Z")
		}
	}
	rev := strconv.Itoa(rel.Version)
	return Row{
		Key:       key,
		UID:       key,
		Name:      rel.Name,
		Namespace: ns,
		Created:   created,
		Cells: []string{
			rel.Name,
			rev,
			rel.status(),
			rel.chartFullName(),
			rel.appVersion(),
			"Checking…",
		},
	}
}


type storedHelmRecord struct {
	secret *corev1.Secret
	rel    *helmRelease
}

func (s *Service) listHelmReleaseRecords(ctx context.Context, c *Clients, namespace, name string) ([]storedHelmRecord, error) {
	sel := fmt.Sprintf("owner=helm,name=%s", name)
	list, err := c.Typed.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{LabelSelector: sel})
	if err != nil {
		return nil, err
	}
	var records []storedHelmRecord
	for i := range list.Items {
		sec := &list.Items[i]
		raw := sec.Data["release"]
		if len(raw) == 0 {
			continue
		}
		rel, derr := decodeHelmReleaseData(raw)
		if derr != nil {
			continue
		}
		if rel.Namespace == "" {
			rel.Namespace = sec.Namespace
		}
		records = append(records, storedHelmRecord{secret: sec, rel: rel})
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].rel.Version > records[j].rel.Version
	})
	return records, nil
}

// GetHelmRelease returns the detail, user/merged values, rendered manifest,
// and revision history for a Helm release.
func (s *Service) GetHelmRelease(contextName, namespace, name string) (HelmReleaseDetail, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return HelmReleaseDetail{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	records, err := s.listHelmReleaseRecords(ctx, c, namespace, name)
	if err != nil {
		return HelmReleaseDetail{}, err
	}
	if len(records) == 0 {
		return HelmReleaseDetail{}, fmt.Errorf("helm release %q not found in namespace %q", name, namespace)
	}

	latest := records[0].rel
	history := make([]HelmRevisionInfo, 0, len(records))
	for _, rec := range records {
		r := rec.rel
		desc := ""
		if r.Info != nil {
			desc = r.Info.Description
		}
		history = append(history, HelmRevisionInfo{
			Revision:    r.Version,
			Updated:     r.lastDeployed(),
			Status:      r.status(),
			Chart:       r.chartFullName(),
			AppVersion:  r.appVersion(),
			Description: desc,
		})
	}

	userValues := ""
	if len(latest.Config) > 0 {
		if b, yerr := yaml.Marshal(latest.Config); yerr == nil {
			userValues = string(b)
		}
	}
	var defaultVals map[string]any
	if latest.Chart != nil {
		defaultVals = latest.Chart.Values
	}
	mergedMap := coalesceValues(defaultVals, latest.Config)
	mergedValues := ""
	if len(mergedMap) > 0 {
		if b, yerr := yaml.Marshal(mergedMap); yerr == nil {
			mergedValues = string(b)
		}
	}

	firstDep, lastDep, desc, notes := "", "", "", ""
	if latest.Info != nil {
		firstDep = latest.Info.FirstDeployed
		lastDep = latest.Info.LastDeployed
		desc = latest.Info.Description
		notes = latest.Info.Notes
	}

	return HelmReleaseDetail{
		Name:          latest.Name,
		Namespace:     namespace,
		Revision:      latest.Version,
		Status:        latest.status(),
		Description:   desc,
		FirstDeployed: firstDep,
		LastDeployed:  lastDep,
		Chart:         latest.chartName(),
		ChartVersion:  latest.chartVersion(),
		AppVersion:    latest.appVersion(),
		Notes:         notes,
		UserValues:    userValues,
		MergedValues:  mergedValues,
		Manifest: strings.TrimSpace(latest.Manifest),
		History:  history,
	}, nil
}

// HelmReleaseStatus asynchronously compares a Helm release's desired manifest
// against live cluster objects and reports Synced / Desynced drift details.
func (s *Service) HelmReleaseStatus(contextName, namespace, name string) (HelmResourceStatus, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return HelmResourceStatus{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	records, err := s.listHelmReleaseRecords(ctx, c, namespace, name)
	if err != nil {
		return HelmResourceStatus{}, err
	}
	if len(records) == 0 {
		return HelmResourceStatus{SyncStatus: "Unknown"}, fmt.Errorf("helm release %q not found in namespace %q", name, namespace)
	}
	latest := records[0].rel
	return computeHelmResourceStatus(ctx, c, namespace, latest.Manifest), nil
}

func computeHelmResourceStatus(parentCtx context.Context, c *Clients, defaultNamespace, manifest string) HelmResourceStatus {
	var st HelmResourceStatus
	if strings.TrimSpace(manifest) == "" || c == nil || c.Dynamic == nil {
		st.SyncStatus = "Unknown"
		return st
	}
	objs, err := DecodeManifest(manifest)
	if err != nil || len(objs) == 0 {
		st.SyncStatus = "Unknown"
		return st
	}
	st.Desired = len(objs)
	ctx, cancel := context.WithTimeout(parentCtx, metaRequestTimeout)
	defer cancel()

	type itemResult struct {
		present bool
		ready   bool
		missing bool
		diffs   []string
		err     bool
	}
	results := make([]itemResult, len(objs))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, obj := range objs {
		wg.Add(1)
		go func(idx int, desired *unstructured.Unstructured) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = itemResult{err: true}
				return
			}

			ref, rerr := resolveObjectRef(c, desired, defaultNamespace)
			if rerr != nil {
				results[idx] = itemResult{missing: true, diffs: []string{fmt.Sprintf("%s/%s: resource type unavailable", desired.GetKind(), desired.GetName())}}
				return
			}
			got, gerr := resourceClientFor(c, ref, desired.GetNamespace()).Get(ctx, desired.GetName(), metav1.GetOptions{})
			if gerr != nil {
				if apierrors.IsNotFound(gerr) {
					results[idx] = itemResult{missing: true, diffs: []string{fmt.Sprintf("%s/%s: missing in cluster", desired.GetKind(), desired.GetName())}}
				} else {
					results[idx] = itemResult{err: true}
				}
				return
			}
			results[idx] = itemResult{
				present: true,
				ready:   isUnstructuredReady(got),
				diffs:   diffHelmObject(desired, got),
			}
		}(i, obj)
	}
	wg.Wait()

	hadErr := false
	for _, r := range results {
		if r.err {
			hadErr = true
			continue
		}
		if r.missing {
			st.Missing++
			st.Diffs = append(st.Diffs, r.diffs...)
			continue
		}
		if r.present {
			st.Present++
		}
		if r.ready {
			st.Ready++
		}
		if len(r.diffs) > 0 {
			st.Drifted++
			st.Diffs = append(st.Diffs, r.diffs...)
		}
	}
	sort.Strings(st.Diffs)
	switch {
	case st.Missing > 0 || st.Drifted > 0:
		st.SyncStatus = "Desynced"
	case hadErr:
		st.SyncStatus = "Unknown"
	default:
		st.SyncStatus = "Synced"
	}
	return st
}

func resourceClientFor(c *Clients, ref ResourceRef, namespace string) interface {
	Get(context.Context, string, metav1.GetOptions, ...string) (*unstructured.Unstructured, error)
} {
	gvr := schema.GroupVersionResource{Group: ref.Group, Version: ref.Version, Resource: ref.Resource}
	if ref.Namespaced {
		return c.Dynamic.Resource(gvr).Namespace(namespace)
	}
	return c.Dynamic.Resource(gvr)
}

func diffHelmObject(desired, live *unstructured.Unstructured) []string {
	if desired == nil || live == nil {
		return nil
	}
	id := fmt.Sprintf("%s/%s", desired.GetKind(), desired.GetName())
	var diffs []string
	kind := desired.GetKind()

	switch kind {
	case "Deployment", "StatefulSet", "ReplicaSet":
		dRep, found, _ := unstructured.NestedInt64(desired.Object, "spec", "replicas")
		if !found {
			dRep = 1
		}
		lRep, lFound, _ := unstructured.NestedInt64(live.Object, "spec", "replicas")
		if !lFound {
			lRep = 1
		}
		if dRep != lRep {
			diffs = append(diffs, fmt.Sprintf("%s: replicas desired %d, live %d", id, dRep, lRep))
		}
	}

	// Compare container & initContainer images for workload kinds.
	if kind == "Deployment" || kind == "StatefulSet" || kind == "ReplicaSet" || kind == "DaemonSet" || kind == "Job" || kind == "CronJob" {
		podPath := []string{"spec", "template", "spec"}
		if kind == "CronJob" {
			podPath = []string{"spec", "jobTemplate", "spec", "template", "spec"}
		}
		for _, field := range []string{"initContainers", "containers"} {
			dImgs := containerImagesMap(desired.Object, append(append([]string(nil), podPath...), field)...)
			lImgs := containerImagesMap(live.Object, append(append([]string(nil), podPath...), field)...)
			for name, dImg := range dImgs {
				if lImg, ok := lImgs[name]; !ok {
					diffs = append(diffs, fmt.Sprintf("%s: container %s missing", id, name))
				} else if lImg != dImg {
					diffs = append(diffs, fmt.Sprintf("%s: container %s image desired %s, live %s", id, name, dImg, lImg))
				}
			}
		}
	}

	if kind == "ConfigMap" || kind == "Secret" {
		dData, _, _ := unstructured.NestedStringMap(desired.Object, "data")
		lData, _, _ := unstructured.NestedStringMap(live.Object, "data")
		var changedKeys []string
		for k, dv := range dData {
			if lv, ok := lData[k]; !ok || lv != dv {
				changedKeys = append(changedKeys, k)
			}
		}
		if len(changedKeys) > 0 {
			sort.Strings(changedKeys)
			diffs = append(diffs, fmt.Sprintf("%s: data drift in %s", id, strings.Join(changedKeys, ", ")))
		}
	}

	if kind == "Service" {
		if dType, ok, _ := unstructured.NestedString(desired.Object, "spec", "type"); ok && dType != "" {
			lType, _, _ := unstructured.NestedString(live.Object, "spec", "type")
			if lType == "" {
				lType = "ClusterIP"
			}
			if dType != lType {
				diffs = append(diffs, fmt.Sprintf("%s: type desired %s, live %s", id, dType, lType))
			}
		}
		dPorts := servicePortsKey(desired.Object)
		lPorts := servicePortsKey(live.Object)
		if dPorts != "" && dPorts != lPorts {
			diffs = append(diffs, fmt.Sprintf("%s: ports desired [%s], live [%s]", id, dPorts, lPorts))
		}
	}

	return diffs
}

func containerImagesMap(obj map[string]any, path ...string) map[string]string {
	list, _, _ := unstructured.NestedSlice(obj, path...)
	if len(list) == 0 {
		return nil
	}
	out := make(map[string]string, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		img, _ := m["image"].(string)
		if name != "" && img != "" {
			out[name] = img
		}
	}
	return out
}

func servicePortsKey(obj map[string]any) string {
	ports, _, _ := unstructured.NestedSlice(obj, "spec", "ports")
	if len(ports) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		m, ok := p.(map[string]any)
		if !ok {
			continue
		}
		port := fmt.Sprint(m["port"])
		proto, _ := m["protocol"].(string)
		if proto == "" {
			proto = "TCP"
		}
		target := ""
		if tp, ok := m["targetPort"]; ok && tp != nil {
			target = fmt.Sprint(tp)
		} else {
			target = port
		}
		parts = append(parts, fmt.Sprintf("%s->%s/%s", port, target, proto))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func isUnstructuredReady(obj *unstructured.Unstructured) bool {
	if obj == nil {
		return false
	}
	switch obj.GetKind() {
	case "Deployment":
		rep, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if !found {
			rep = 1
		}
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
		return ready >= rep
	case "StatefulSet":
		rep, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if !found {
			rep = 1
		}
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
		return ready >= rep
	case "DaemonSet":
		desired, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredNumberScheduled")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "numberReady")
		return desired == 0 || ready >= desired
	case "Job":
		conds, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
		for _, raw := range conds {
			m, ok := raw.(map[string]any)
			if ok && m["type"] == "Complete" && m["status"] == "True" {
				return true
			}
		}
		return false
	default:
		return true
	}
}

// RollbackHelmRelease rolls a Helm release back to a previous revision by
// reconciling its rendered manifest and recording revision v<latest+1>.
func (s *Service) RollbackHelmRelease(contextName, namespace, name string, revision int) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	return s.rollbackHelmRelease(c, namespace, name, revision)
}

func (s *Service) rollbackHelmRelease(c *Clients, namespace, name string, revision int) error {
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	records, err := s.listHelmReleaseRecords(ctx, c, namespace, name)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return fmt.Errorf("helm release %q not found", name)
	}
	latest := records[0].rel
	var target *helmRelease
	for _, rec := range records {
		if rec.rel.Version == revision {
			target = rec.rel
			break
		}
	}
	if target == nil {
		return fmt.Errorf("revision %d not found for release %q", revision, name)
	}

	if err := s.reconcileHelmManifest(c, namespace, latest.Manifest, target.Manifest); err != nil {
		return err
	}

	nextRev := latest.Version + 1
	now := time.Now().UTC().Format(time.RFC3339)
	firstDep := now
	if latest.Info != nil && latest.Info.FirstDeployed != "" {
		firstDep = latest.Info.FirstDeployed
	}
	notes := ""
	if target.Info != nil {
		notes = target.Info.Notes
	}

	newRel := &helmRelease{
		Name:      name,
		Namespace: namespace,
		Version:   nextRev,
		Chart:     target.Chart,
		Config:    target.Config,
		Manifest:  target.Manifest,
		Hooks:     target.Hooks,
		Labels:    target.Labels,
		Info: &helmInfo{
			FirstDeployed: firstDep,
			LastDeployed:  now,
			Status:        "deployed",
			Description:   fmt.Sprintf("Rollback to %d", revision),
			Notes:         notes,
		},
	}
	return s.commitHelmRevision(c, namespace, records, newRel)
}

// UpgradeHelmRelease re-renders the release's chart templates with edited YAML
// values, reconciles the cluster resources via Server-Side Apply, and records
// revision v<latest+1>.
func (s *Service) UpgradeHelmRelease(contextName, namespace, name, valuesYAML string) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	return s.upgradeHelmRelease(c, namespace, name, valuesYAML)
}

func (s *Service) upgradeHelmRelease(c *Clients, namespace, name, valuesYAML string) error {
	newConfig := map[string]any{}
	if strings.TrimSpace(valuesYAML) != "" {
		if err := yaml.Unmarshal([]byte(valuesYAML), &newConfig); err != nil {
			return fmt.Errorf("invalid values YAML: %w", err)
		}
		if newConfig == nil {
			newConfig = map[string]any{}
		}
	}

	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	records, err := s.listHelmReleaseRecords(ctx, c, namespace, name)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return fmt.Errorf("helm release %q not found", name)
	}
	latest := records[0].rel
	if latest.Chart == nil {
		return fmt.Errorf("release %q has no embedded chart metadata", name)
	}

	nextRev := latest.Version + 1
	kubeVer := "v1.30.0"
	if c.Discovery != nil {
		if v, verr := c.Discovery.ServerVersion(); verr == nil && v != nil && v.GitVersion != "" {
			kubeVer = v.GitVersion
		}
	}

	newManifest, newNotes, err := renderHelmChart(latest.Chart, name, namespace, nextRev, newConfig, kubeVer, c)
	if err != nil {
		return fmt.Errorf("render chart templates: %w", err)
	}

	if err := s.reconcileHelmManifest(c, namespace, latest.Manifest, newManifest); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	firstDep := now
	if latest.Info != nil && latest.Info.FirstDeployed != "" {
		firstDep = latest.Info.FirstDeployed
	}
	if newNotes == "" && latest.Info != nil {
		newNotes = latest.Info.Notes
	}

	newRel := &helmRelease{
		Name:      name,
		Namespace: namespace,
		Version:   nextRev,
		Chart:     latest.Chart,
		Config:    newConfig,
		Manifest:  newManifest,
		Hooks:     latest.Hooks,
		Labels:    latest.Labels,
		Info: &helmInfo{
			FirstDeployed: firstDep,
			LastDeployed:  now,
			Status:        "deployed",
			Description:   "Upgrade complete",
			Notes:         newNotes,
		},
	}
	return s.commitHelmRevision(c, namespace, records, newRel)
}

// UninstallHelmRelease deletes all Kubernetes objects managed by the release's
// latest manifest and removes its release history Secrets.
func (s *Service) UninstallHelmRelease(contextName, namespace, name string) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	return s.uninstallHelmRelease(c, namespace, name)
}

func (s *Service) uninstallHelmRelease(c *Clients, namespace, name string) error {
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	records, err := s.listHelmReleaseRecords(ctx, c, namespace, name)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return fmt.Errorf("helm release %q not found", name)
	}

	var active *helmRelease
	for _, rec := range records {
		if rec.rel.status() == "deployed" {
			active = rec.rel
			break
		}
	}
	if active == nil {
		active = records[0].rel
	}

	if strings.TrimSpace(active.Manifest) != "" {
		objs, err := DecodeManifest(active.Manifest)
		if err != nil {
			return fmt.Errorf("decode release manifest: %w", err)
		}
		var delErrs []error
		for i := len(objs) - 1; i >= 0; i-- {
			if err := s.deleteUnstructuredObject(c, namespace, objs[i]); err != nil {
				delErrs = append(delErrs, fmt.Errorf("delete %s %s: %w", objs[i].GetKind(), objs[i].GetName(), err))
			}
		}
		if len(delErrs) > 0 {
			return errors.Join(delErrs...)
		}
	}

	for _, rec := range records {
		if err := c.Typed.CoreV1().Secrets(namespace).Delete(ctx, rec.secret.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (s *Service) reconcileHelmManifest(c *Clients, namespace, oldManifest, newManifest string) error {
	var newObjs []*unstructured.Unstructured
	if strings.TrimSpace(newManifest) != "" {
		var err error
		newObjs, err = DecodeManifest(newManifest)
		if err != nil {
			return fmt.Errorf("decode manifest: %w", err)
		}
	}
	newKeys := make(map[string]struct{}, len(newObjs))
	for _, obj := range newObjs {
		res, err := s.applyObject(c, obj, namespace)
		if err != nil {
			return err
		}
		newKeys[objectIdentityKey(obj.GroupVersionKind().Group, res.Kind, res.Namespace, res.Name)] = struct{}{}
	}

	if strings.TrimSpace(oldManifest) != "" {
		oldObjs, _ := DecodeManifest(oldManifest)
		for i := len(oldObjs) - 1; i >= 0; i-- {
			oldObj := oldObjs[i]
			ref, err := resolveObjectRef(c, oldObj, namespace)
			if err != nil {
				continue
			}
			k := objectIdentityKey(oldObj.GroupVersionKind().Group, ref.Kind, oldObj.GetNamespace(), oldObj.GetName())
			if _, keep := newKeys[k]; !keep {
				_ = s.deleteUnstructuredObject(c, namespace, oldObj)
			}
		}
	}
	return nil
}

func objectIdentityKey(group, kind, namespace, name string) string {
	return group + "/" + kind + "/" + namespace + "/" + name
}

func (s *Service) deleteUnstructuredObject(c *Clients, defaultNamespace string, obj *unstructured.Unstructured) error {
	ref, err := resolveObjectRef(c, obj, defaultNamespace)
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	err = s.resourceClient(c, ref, obj.GetNamespace()).Delete(ctx, obj.GetName(), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *Service) commitHelmRevision(c *Clients, namespace string, existing []storedHelmRecord, newRel *helmRelease) error {
	encoded, err := encodeHelmReleaseData(newRel)
	if err != nil {
		return err
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      helmSecretName(newRel.Name, newRel.Version),
			Namespace: namespace,
			Labels: map[string]string{
				"owner":      "helm",
				"name":       newRel.Name,
				"version":    strconv.Itoa(newRel.Version),
				"status":     newRel.status(),
				"modifiedAt": strconv.FormatInt(time.Now().Unix(), 10),
			},
		},
		Type: corev1.SecretType("helm.sh/release.v1"),
		Data: map[string][]byte{
			"release": encoded,
		},
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, mutationRequestTimeout)
	defer cancel()
	if _, err := c.Typed.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
		return err
	}

	var firstErr error
	for _, rec := range existing {
		if rec.rel.status() != "deployed" {
			continue
		}
		if rec.rel.Info == nil {
			rec.rel.Info = &helmInfo{}
		}
		rec.rel.Info.Status = "superseded"
		enc, err := encodeHelmReleaseData(rec.rel)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		secCopy := rec.secret.DeepCopy()
		if secCopy.Labels == nil {
			secCopy.Labels = map[string]string{}
		}
		secCopy.Labels["status"] = "superseded"
		secCopy.Data["release"] = enc
		if _, err := c.Typed.CoreV1().Secrets(namespace).Update(ctx, secCopy, metav1.UpdateOptions{}); err != nil && !apierrors.IsNotFound(err) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
