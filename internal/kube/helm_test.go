package kube

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func sampleHelmRelease(rev int, status string, replicas int) *helmRelease {
	return &helmRelease{
		Name:      "webapp",
		Namespace: "prod",
		Version:   rev,
		Info: &helmInfo{
			FirstDeployed: "2026-01-01T00:00:00Z",
			LastDeployed:  "2026-01-02T00:00:00Z",
			Status:        status,
			Description:   "Install complete",
			Notes:         "Visit http://webapp.local",
		},
		Config: map[string]any{
			"replicaCount": replicas,
		},
		Chart: &helmChart{
			Metadata: &helmChartMeta{
				Name:       "webapp",
				Version:    "1.2.0",
				AppVersion: "2.4.1",
			},
			Values: map[string]any{
				"replicaCount": 1,
				"image": map[string]any{
					"repository": "nginx",
					"tag":        "1.27",
				},
			},
			Templates: []*helmFile{
				{
					Name: "templates/_helpers.tpl",
					Data: []byte(`{{- define "webapp.fullname" -}}{{ .Release.Name }}-{{ .Chart.Name }}{{- end -}}`),
				},
				{
					Name: "templates/deployment.yaml",
					Data: []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "webapp.fullname" . }}
  namespace: {{ .Release.Namespace }}
spec:
  replicas: {{ .Values.replicaCount | default 1 }}
  template:
    spec:
      containers:
        - name: {{ .Chart.Name }}
          image: {{ printf "%s:%s" .Values.image.repository (.Values.image.tag | default .Chart.AppVersion) | quote }}`),
				},
				{
					Name: "templates/NOTES.txt",
					Data: []byte(`Release {{ .Release.Name }} rev {{ .Release.Revision }} minor {{ (semver .Capabilities.KubeVersion.Version).Minor }} api {{ .Capabilities.APIVersions.Has "apps/v1" }} running {{ .Values.replicaCount }} replicas.`),
				},
			},
		},
	}
}

func TestHelmEncodeDecodeAndTracker(t *testing.T) {
	r1 := sampleHelmRelease(1, "superseded", 1)
	r2 := sampleHelmRelease(2, "deployed", 3)

	b1, err := encodeHelmReleaseData(r1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := encodeHelmReleaseData(r2)
	if err != nil {
		t.Fatal(err)
	}

	dec2, err := decodeHelmReleaseData(b2)
	if err != nil {
		t.Fatal(err)
	}
	if dec2.Name != "webapp" || dec2.Version != 2 || dec2.chartFullName() != "webapp-1.2.0" {
		t.Fatalf("unexpected decoded release: %+v", dec2)
	}

	tr := newHelmTracker()
	sec1 := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: helmSecretName("webapp", 1), Namespace: "prod"},
		Data:       map[string][]byte{"release": b1},
	}
	sec2 := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: helmSecretName("webapp", 2), Namespace: "prod"},
		Data:       map[string][]byte{"release": b2},
	}
	tr.putSecret(sec1)
	tr.putSecret(sec2)

	rows := tr.allLatestRows()
	if len(rows) != 1 {
		t.Fatalf("expected 1 deduplicated release row, got %d", len(rows))
	}
	if rows[0].Cells[1] != "2" || rows[0].Cells[2] != "deployed" || rows[0].Cells[3] != "webapp-1.2.0" {
		t.Fatalf("unexpected latest row cells: %+v", rows[0].Cells)
	}

	// Deleting revision 2 falls back to revision 1; deleting revision 1 removes the row.
	tr.deleteSecret(sec2)
	row1, ok := tr.latestRow("prod/webapp")
	if !ok || row1.Cells[1] != "1" {
		t.Fatalf("expected fallback to revision 1, got %v %+v", ok, row1)
	}
	tr.deleteSecret(sec1)
	if _, ok := tr.latestRow("prod/webapp"); ok {
		t.Fatal("expected release row removed after all secrets deleted")
	}
}

func TestRenderHelmChartAndCoalesceValues(t *testing.T) {
	rel := sampleHelmRelease(1, "deployed", 1)
	override := map[string]any{
		"replicaCount": 5,
		"image": map[string]any{
			"tag": "1.28-alpine",
		},
	}
	merged := coalesceValues(rel.Chart.Values, override)
	img, _ := toStringAnyMap(merged["image"])
	if img["repository"] != "nginx" || img["tag"] != "1.28-alpine" || merged["replicaCount"] != 5 {
		t.Fatalf("unexpected merged values: %+v", merged)
	}

	manifest, notes, err := renderHelmChart(rel.Chart, "webapp", "prod", 2, override, "v1.31.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: webapp-webapp", "replicas: 5", `image: "nginx:1.28-alpine"`} {
		if !strings.Contains(manifest, want) {
			t.Fatalf("rendered manifest missing %q:\n%s", want, manifest)
		}
	}
	if !strings.Contains(notes, "rev 2 minor 31 api false running 5 replicas") {
		t.Fatalf("unexpected rendered notes: %q", notes)
	}
}

func TestHelmSprigFunctions(t *testing.T) {
	ch := &helmChart{
		Metadata: &helmChartMeta{Name: "cilium", Version: "1.16.0"},
		Templates: []*helmFile{
			{
				Name: "templates/cm.yaml",
				Data: []byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  minor: {{ (semver .Capabilities.KubeVersion.GitVersion).Minor | quote }}
  cmp: {{ semverCompare "^1.30.0" .Capabilities.KubeVersion.GitVersion | quote }}
  arr: {{ (fromYamlArray "[a, b]") | len | quote }}`),
			},
		},
	}
	m, _, err := renderHelmChart(ch, "cilium", "kube-system", 1, map[string]any{}, "v1.31.2", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`minor: "31"`, `cmp: "true"`, `arr: "2"`} {
		if !strings.Contains(m, want) {
			t.Fatalf("missing %q in:\n%s", want, m)
		}
	}
}

type resettableMapper struct {
	meta.RESTMapper
}

func (resettableMapper) Reset() {}

func newTestHelmClients() (*Clients, *dynamicfake.FakeDynamicClient) {
	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClient(scheme)
	// FakeDynamicClient does not handle server-side apply patches by default.
	dyn.PrependReactor("patch", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &unstructured.Unstructured{}, nil
	})
	dm := meta.NewDefaultRESTMapper([]schema.GroupVersion{
		{Group: "", Version: "v1"},
		{Group: "rbac.authorization.k8s.io", Version: "v1"},
	})
	dm.Add(schema.GroupVersionKind{Group: "", Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)
	dm.Add(schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"}, meta.RESTScopeRoot)
	return &Clients{
		Dynamic:   dyn,
		Mapper:    resettableMapper{dm},
		DefaultNS: "default",
	}, dyn
}

func TestReconcileHelmManifestKeepsClusterScopedResources(t *testing.T) {
	c, dyn := newTestHelmClients()
	svc := &Service{baseCtx: context.Background()}

	oldManifest := `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: webapp-role
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: keep-cm
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: drop-cm
`
	newManifest := `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: webapp-role
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: keep-cm
`

	if err := svc.reconcileHelmManifest(c, "prod", oldManifest, newManifest); err != nil {
		t.Fatalf("reconcileHelmManifest failed: %v", err)
	}

	var deleted []string
	for _, a := range dyn.Actions() {
		if da, ok := a.(k8stesting.DeleteAction); ok {
			deleted = append(deleted, da.GetResource().Resource+"/"+da.GetNamespace()+"/"+da.GetName())
		}
	}
	if len(deleted) != 1 || deleted[0] != "configmaps/prod/drop-cm" {
		t.Fatalf("expected only configmaps/prod/drop-cm deleted, got %v", deleted)
	}
}

func TestDiffHelmObjectDetectsReplicaImageDataAndServiceDrift(t *testing.T) {
	desiredDep := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]any{"name": "web", "namespace": "prod"},
		"spec": map[string]any{
			"replicas": int64(3),
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{map[string]any{"name": "app", "image": "nginx:1.27"}},
				},
			},
		},
	}}
	liveDep := desiredDep.DeepCopy()
	_ = unstructured.SetNestedField(liveDep.Object, int64(2), "spec", "replicas")
	diffs := diffHelmObject(desiredDep, liveDep)
	if len(diffs) != 1 || !strings.Contains(diffs[0], "replicas desired 3, live 2") {
		t.Fatalf("expected replica drift diff, got %+v", diffs)
	}
	if same := diffHelmObject(desiredDep, desiredDep); len(same) != 0 {
		t.Fatalf("expected no diffs when matching, got %+v", same)
	}

	desiredCM := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "cfg"},
		"data": map[string]any{"MODE": "prod"},
	}}
	liveCM := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "cfg"},
		"data": map[string]any{"MODE": "dev"},
	}}
	if cmDiffs := diffHelmObject(desiredCM, liveCM); len(cmDiffs) != 1 || !strings.Contains(cmDiffs[0], "MODE") {
		t.Fatalf("expected ConfigMap drift diff, got %+v", cmDiffs)
	}
}

func TestUninstallHelmReleasePreservesSecretsOnDeleteError(t *testing.T) {
	c, dyn := newTestHelmClients()
	rel := sampleHelmRelease(1, "deployed", 1)
	rel.Manifest = `apiVersion: v1
kind: ConfigMap
metadata:
  name: protected-cm
`
	raw, err := encodeHelmReleaseData(rel)
	if err != nil {
		t.Fatal(err)
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      helmSecretName("webapp", 1),
			Namespace: "prod",
			Labels:    map[string]string{"owner": "helm", "name": "webapp"},
		},
		Type: "helm.sh/release.v1",
		Data: map[string][]byte{"release": raw},
	}
	c.Typed = k8sfake.NewSimpleClientset(sec)
	dyn.PrependReactor("delete", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "protected-cm", nil)
	})

	svc := &Service{baseCtx: context.Background()}
	err = svc.uninstallHelmRelease(c, "prod", "webapp")
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("expected forbidden delete error, got %v", err)
	}

	got, getErr := c.Typed.CoreV1().Secrets("prod").Get(context.Background(), sec.Name, metav1.GetOptions{})
	if getErr != nil || got == nil {
		t.Fatalf("expected release Secret to be preserved on delete failure, got err=%v", getErr)
	}
}

func TestDecodeManifestPreservesInt64ForHelmDiff(t *testing.T) {
	objs, err := DecodeManifest(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  replicas: 3
  template:
    spec:
      containers:
        - name: app
          image: nginx:1.25
`)
	if err != nil || len(objs) != 1 {
		t.Fatalf("DecodeManifest: objs=%d err=%v", len(objs), err)
	}
	liveSame := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]any{"name": "web"},
		"spec": map[string]any{
			"replicas": int64(3),
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{map[string]any{"name": "app", "image": "nginx:1.25"}},
				},
			},
		},
	}}
	if diffs := diffHelmObject(objs[0], liveSame); len(diffs) != 0 {
		t.Fatalf("expected no drift when replicas match int64(3), got %+v", diffs)
	}
	liveDrift := liveSame.DeepCopy()
	_ = unstructured.SetNestedField(liveDrift.Object, int64(2), "spec", "replicas")
	diffs := diffHelmObject(objs[0], liveDrift)
	if len(diffs) != 1 || !strings.Contains(diffs[0], "replicas desired 3, live 2") {
		t.Fatalf("expected replicas desired 3, live 2 diff, got %+v", diffs)
	}
}

func TestHelmTrackerTenPlusRevisionsSelectsLatest(t *testing.T) {
	// Alphabetical Secret order: v1, v10, v2..v9.
	versions := []int{1, 10, 2, 3, 4, 5, 6, 7, 8, 9}
	tracker := newHelmTracker()
	latestVer := map[string]int{}
	latestName := map[string]string{}

	for _, v := range versions {
		status := "superseded"
		if v == 10 {
			status = "deployed"
		}
		raw, err := encodeHelmReleaseData(sampleHelmRelease(v, status, 1))
		if err != nil {
			t.Fatal(err)
		}
		sec := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: helmSecretName("webapp", v), Namespace: "prod"},
			Data:       map[string][]byte{"release": raw},
		}
		rKey, ver, ok := tracker.putSecret(sec)
		if !ok || ver != v {
			t.Fatalf("putSecret(v%d): ok=%v ver=%d", v, ok, ver)
		}
		if prev, seen := latestVer[rKey]; !seen || ver > prev {
			latestVer[rKey] = ver
			latestName[rKey] = sec.Name
		}
	}

	if latestVer["prod/webapp"] != 10 || latestName["prod/webapp"] != helmSecretName("webapp", 10) {
		t.Fatalf("expected latest v10, got ver=%d secret=%s", latestVer["prod/webapp"], latestName["prod/webapp"])
	}
	if row, ok := tracker.setSyncStatus("prod/webapp", 10, "Synced"); !ok || row.Cells[5] != "Synced" {
		t.Fatalf("setSyncStatus(v10) failed: ok=%v row=%+v", ok, row)
	}
	if _, ok := tracker.setSyncStatus("prod/webapp", 9, "Desynced"); ok {
		t.Fatal("stale v9 sync status must not overwrite v10")
	}
}

func TestRenderHelmChartExcludesHooks(t *testing.T) {
	ch := &helmChart{
		Metadata: &helmChartMeta{Name: "demo", Version: "1.0.0"},
		Templates: []*helmFile{
			{
				Name: "templates/configmap.yaml",
				Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-cm\ndata:\n  k: v\n"),
			},
			{
				Name: "templates/tests/test-connection.yaml",
				Data: []byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: {{ .Release.Name }}-test\n  annotations:\n    \"helm.sh/hook\": test\nspec:\n  containers: []\n"),
			},
			{
				Name: "templates/mixed.yaml",
				Data: []byte("apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: cleanup\n  annotations:\n    helm.sh/hook: post-delete\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .Release.Name }}-svc\n"),
			},
		},
	}
	manifest, _, err := renderHelmChart(ch, "demo", "prod", 2, nil, "v1.30.0", nil)
	if err != nil {
		t.Fatalf("renderHelmChart: %v", err)
	}
	objs, err := DecodeManifest(manifest)
	if err != nil {
		t.Fatalf("DecodeManifest: %v", err)
	}
	if len(objs) != 2 {
		t.Fatalf("expected 2 non-hook objects (ConfigMap, Service), got %d:\n%s", len(objs), manifest)
	}
	for _, o := range objs {
		if o.GetAnnotations()["helm.sh/hook"] != "" {
			t.Fatalf("hook object leaked into rendered manifest: %s/%s", o.GetKind(), o.GetName())
		}
	}
}

func TestCommitHelmRevisionCreatesBeforeSuperseding(t *testing.T) {
	oldRel := sampleHelmRelease(1, "deployed", 1)
	raw, err := encodeHelmReleaseData(oldRel)
	if err != nil {
		t.Fatal(err)
	}
	oldSec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      helmSecretName("webapp", 1),
			Namespace: "prod",
			Labels:    map[string]string{"owner": "helm", "name": "webapp", "version": "1", "status": "deployed"},
		},
		Type: "helm.sh/release.v1",
		Data: map[string][]byte{"release": raw},
	}

	// Failure on Create must leave v1 deployed.
	fakeFail := k8sfake.NewSimpleClientset(oldSec.DeepCopy())
	fakeFail.PrependReactor("create", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "v2", nil)
	})
	svc := &Service{baseCtx: context.Background()}
	err = svc.commitHelmRevision(&Clients{Typed: fakeFail}, "prod", []storedHelmRecord{{secret: oldSec.DeepCopy(), rel: sampleHelmRelease(1, "deployed", 1)}}, sampleHelmRelease(2, "deployed", 2))
	if err == nil {
		t.Fatal("expected create error")
	}
	stillDeployed, err := fakeFail.CoreV1().Secrets("prod").Get(context.Background(), oldSec.Name, metav1.GetOptions{})
	if err != nil || stillDeployed.Labels["status"] != "deployed" {
		t.Fatalf("expected v1 to remain deployed on Create failure, got status=%q err=%v", stillDeployed.Labels["status"], err)
	}

	// Success on Create must create v2 and mark v1 superseded.
	fakeOK := k8sfake.NewSimpleClientset(oldSec.DeepCopy())
	if err := svc.commitHelmRevision(&Clients{Typed: fakeOK}, "prod", []storedHelmRecord{{secret: oldSec.DeepCopy(), rel: sampleHelmRelease(1, "deployed", 1)}}, sampleHelmRelease(2, "deployed", 2)); err != nil {
		t.Fatalf("commitHelmRevision failed: %v", err)
	}
	v1, _ := fakeOK.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 1), metav1.GetOptions{})
	v2, _ := fakeOK.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 2), metav1.GetOptions{})
	if v1 == nil || v1.Labels["status"] != "superseded" {
		t.Fatalf("expected v1 superseded, got %+v", v1)
	}
	if v2 == nil || v2.Labels["status"] != "deployed" {
		t.Fatalf("expected v2 deployed, got %+v", v2)
	}
}

func TestComputeHelmResourceStatusPartialErrorReturnsUnknown(t *testing.T) {
	c, dyn := newTestHelmClients()
	cmOK := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": "cm-ok", "namespace": "prod"},
		"data":       map[string]any{"a": "1"},
	}}
	_, err := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("prod").Create(context.Background(), cmOK, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dyn.PrependReactor("get", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		ga := action.(k8stesting.GetAction)
		if ga.GetName() == "cm-denied" {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "cm-denied", nil)
		}
		return false, nil, nil
	})

	manifest := `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm-ok
data:
  a: "1"
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm-denied
data:
  b: "2"
`
	st := computeHelmResourceStatus(context.Background(), c, "prod", manifest)
	if st.SyncStatus != "Unknown" {
		t.Fatalf("expected SyncStatus=Unknown on partial 403 error, got %+v", st)
	}
	if st.Present != 1 || st.Desired != 2 {
		t.Fatalf("expected Present=1 Desired=2, got %+v", st)
	}
}

func TestUpgradeAndRollbackHelmRelease(t *testing.T) {
	c, dyn := newTestHelmClients()
	rel1 := sampleHelmRelease(1, "deployed", 1)
	rel1.Chart = &helmChart{
		Metadata: &helmChartMeta{Name: "webapp", Version: "1.0.0"},
		Values:   map[string]any{"greeting": "hello"},
		Templates: []*helmFile{{
			Name: "templates/cm.yaml",
			Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: webapp-cfg\ndata:\n  greeting: {{ .Values.greeting | quote }}\n"),
		}},
	}
	rel1.Config = map[string]any{"greeting": "hello"}
	rel1.Manifest = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: webapp-cfg\ndata:\n  greeting: \"hello\"\n"
	raw1, err := encodeHelmReleaseData(rel1)
	if err != nil {
		t.Fatal(err)
	}
	sec1 := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      helmSecretName("webapp", 1),
			Namespace: "prod",
			Labels:    map[string]string{"owner": "helm", "name": "webapp", "version": "1", "status": "deployed"},
		},
		Type: "helm.sh/release.v1",
		Data: map[string][]byte{"release": raw1},
	}
	c.Typed = k8sfake.NewSimpleClientset(sec1)

	var applied []string
	dyn.PrependReactor("patch", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		pa := action.(k8stesting.PatchAction)
		applied = append(applied, string(pa.GetPatch()))
		return true, &unstructured.Unstructured{}, nil
	})

	svc := &Service{baseCtx: context.Background()}
	if err := svc.upgradeHelmRelease(c, "prod", "webapp", "greeting: world\n"); err != nil {
		t.Fatalf("upgradeHelmRelease: %v", err)
	}
	if len(applied) != 1 || !strings.Contains(applied[0], `"world"`) {
		t.Fatalf("expected SSA patch with greeting=world, got %+v", applied)
	}
	s1, _ := c.Typed.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 1), metav1.GetOptions{})
	s2, _ := c.Typed.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 2), metav1.GetOptions{})
	if s1.Labels["status"] != "superseded" || s2 == nil || s2.Labels["status"] != "deployed" {
		t.Fatalf("expected v1 superseded and v2 deployed, got v1=%v v2=%v", s1.Labels["status"], s2)
	}

	if err := svc.rollbackHelmRelease(c, "prod", "webapp", 1); err != nil {
		t.Fatalf("rollbackHelmRelease: %v", err)
	}
	if len(applied) != 2 || !strings.Contains(applied[1], `"hello"`) {
		t.Fatalf("expected rollback SSA patch with greeting=hello, got %+v", applied)
	}
	s2After, _ := c.Typed.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 2), metav1.GetOptions{})
	s3, _ := c.Typed.CoreV1().Secrets("prod").Get(context.Background(), helmSecretName("webapp", 3), metav1.GetOptions{})
	if s2After.Labels["status"] != "superseded" || s3 == nil || s3.Labels["status"] != "deployed" {
		t.Fatalf("expected v2 superseded and v3 deployed after rollback, got v2=%v v3=%v", s2After.Labels["status"], s3)
	}
}
