package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const podTable = `{
 "kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":"42"},
 "columnDefinitions":[
  {"name":"Name","type":"string","priority":0},
  {"name":"Ready","type":"string","priority":0},
  {"name":"Restarts","type":"integer","priority":0},
  {"name":"Age","type":"string","priority":0},
  {"name":"IP","type":"string","priority":1}],
 "rows":[{"cells":["web-1","1/1",3,"5d","10.0.0.4"],
  "object":{"kind":"PartialObjectMetadata","metadata":{"name":"web-1","namespace":"prod","uid":"u-1","resourceVersion":"41","creationTimestamp":"2024-01-02T03:04:05Z"}}}]}`

func TestParseTable(t *testing.T) {
	res, err := parseTable([]byte(podTable), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Columns) != 4 {
		t.Fatalf("Age column should be dropped, got %+v", res.Columns)
	}
	if res.Columns[3].Name != "IP" || res.Columns[3].Priority != 1 {
		t.Fatalf("unexpected columns %+v", res.Columns)
	}
	r := res.Rows[0]
	if r.Key != "u-1" || r.Namespace != "prod" || r.Created != "2024-01-02T03:04:05Z" {
		t.Fatalf("bad row identity %+v", r)
	}
	want := []string{"web-1", "1/1", "3", "10.0.0.4"}
	for i, w := range want {
		if r.Cells[i] != w {
			t.Fatalf("cell %d = %q, want %q", i, r.Cells[i], w)
		}
	}
	if res.ResourceVersion != "42" {
		t.Fatalf("rv = %s, want 42", res.ResourceVersion)
	}

	// A watch event without column definitions reuses the previous layout
	// and falls back to the row's resourceVersion when the outer table omits it.
	ev := `{"kind":"Table","columnDefinitions":[],"rows":[{"cells":["web-2","0/1",0,"1s","10.0.0.5"],
	 "object":{"metadata":{"name":"web-2","namespace":"prod","uid":"u-2","resourceVersion":"50"}}}]}`
	res2, err := parseTable([]byte(ev), res)
	if err != nil {
		t.Fatal(err)
	}
	if got := res2.Rows[0].Cells; len(got) != 4 || got[3] != "10.0.0.5" {
		t.Fatalf("cells %v", got)
	}
	if res2.ResourceVersion != "50" {
		t.Fatalf("watch rv = %s, want 50", res2.ResourceVersion)
	}
}

func TestParsePlainList(t *testing.T) {
	raw := `{"kind":"FooList","metadata":{"resourceVersion":"7"},"items":[{"metadata":{"name":"a","namespace":"x"}}]}`
	res, err := parseTable([]byte(raw), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ResourceVersion != "7" || len(res.Rows) != 1 || res.Rows[0].Key != "x/a" {
		t.Fatalf("%+v", res)
	}
}

func TestResourcePath(t *testing.T) {
	pods := ResourceRef{Version: "v1", Resource: "pods", Namespaced: true}
	if got := pods.Path("ns", "p"); got != "/api/v1/namespaces/ns/pods/p" {
		t.Fatal(got)
	}
	if got := pods.Path("", ""); got != "/api/v1/pods" {
		t.Fatal(got)
	}
	nodes := ResourceRef{Group: "apps", Version: "v1", Resource: "deployments", Namespaced: true}
	if got := nodes.Path("a", ""); got != "/apis/apps/v1/namespaces/a/deployments" {
		t.Fatal(got)
	}
}

func TestBatcher(t *testing.T) {
	b := newBatcher()
	if _, ok := b.take(); ok {
		t.Fatal("empty batcher should have nothing")
	}
	b.doReset([]Column{{Name: "Name"}}, []Row{{Key: "a"}, {Key: "b"}})
	b.remove("a")
	b.upsert(Row{Key: "c"})
	ev, ok := b.take()
	if !ok || !ev.Reset || len(ev.Upserts) != 2 || len(ev.Deletes) != 0 {
		t.Fatalf("%+v", ev)
	}
	b.upsert(Row{Key: "d"})
	b.remove("d")
	b.remove("b")
	ev, _ = b.take()
	if ev.Reset || len(ev.Upserts) != 0 || len(ev.Deletes) != 2 {
		t.Fatalf("%+v", ev)
	}
}

func TestDecodeManifest(t *testing.T) {
	m := `apiVersion: v1
kind: ConfigMap
metadata:
  name: a
---
apiVersion: v1
kind: List
items:
- apiVersion: v1
  kind: Secret
  metadata: {name: b}
`
	objs, err := DecodeManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 || objs[1].GetKind() != "Secret" {
		t.Fatalf("%v", objs)
	}
	if _, err := DecodeManifest("kind: ConfigMap\nmetadata: {name: x}\n"); err == nil {
		t.Fatal("expected missing apiVersion error")
	}
	badList := `apiVersion: v1
kind: List
items:
- apiVersion: v1
  kind: ConfigMap
  metadata: {}
`
	if _, err := DecodeManifest(badList); err == nil {
		t.Fatal("expected missing metadata.name error inside List")
	}
}

func TestFilterAndSortEvents(t *testing.T) {
	t1 := metav1.NewTime(time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC))
	t2 := metav1.NewTime(time.Date(2026, 11, 16, 10, 5, 0, 0, time.UTC))
	items := []corev1.Event{
		{
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Namespace: "prod", Name: "web-1", UID: types.UID("u-1")},
			Type:           "Normal",
			Reason:         "Scheduled",
			Message:        "Successfully assigned prod/web-1 to node-1",
			Source:         corev1.EventSource{Component: "default-scheduler"},
			LastTimestamp:  t1,
		},
		{
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Namespace: "prod", Name: "web-1", UID: types.UID("u-1"), FieldPath: "spec.containers{app}"},
			Type:           "Warning",
			Reason:         "BackOff",
			Message:        "Back-off restarting failed container",
			Count:          4,
			Source:         corev1.EventSource{Component: "kubelet", Host: "node-1"},
			LastTimestamp:  t2,
		},
		{
			// Different Kind with same name should be excluded.
			InvolvedObject: corev1.ObjectReference{Kind: "Service", Namespace: "prod", Name: "web-1", UID: types.UID("u-2")},
			Type:           "Normal",
			Reason:         "Updated",
			LastTimestamp:  t2,
		},
	}

	got := filterAndSortEvents(items, "Pod", "prod", "web-1", "u-1")
	if len(got) != 2 {
		t.Fatalf("expected 2 events, got %+v", got)
	}
	if got[0].Reason != "BackOff" || got[0].Count != 4 || got[0].Source != "kubelet (node-1)" {
		t.Fatalf("newest event should be first: %+v", got[0])
	}
	if got[1].Reason != "Scheduled" || got[1].Count != 1 {
		t.Fatalf("second event: %+v", got[1])
	}
}

func TestParsePodMetrics(t *testing.T) {
	raw := []byte(`{"containers":[{"name":"app","usage":{"cpu":"250m","memory":"64Mi"}},{"name":"sidecar","usage":{"cpu":"1","memory":"1Gi"}}]}`)
	m := parsePodMetricsJSON(raw)
	if m["app"].CPUMilli != 250 || m["app"].MemoryBytes != 64*1024*1024 {
		t.Fatalf("unexpected app metrics: %+v", m["app"])
	}
	if m["sidecar"].CPUMilli != 1000 || m["sidecar"].MemoryBytes != 1024*1024*1024 {
		t.Fatalf("unexpected sidecar metrics: %+v", m["sidecar"])
	}

	listRaw := []byte(`{"items":[
		{"containers":[{"name":"app","usage":{"cpu":"100m","memory":"100Mi"}}]},
		{"containers":[{"name":"app","usage":{"cpu":"300m","memory":"300Mi"}}]}
	]}`)
	avg := parsePodMetricsListJSON(listRaw)
	if avg["app"].CPUMilli != 200 || avg["app"].MemoryBytes != 200*1024*1024 {
		t.Fatalf("unexpected averaged metrics: %+v", avg["app"])
	}

	allRaw := []byte(`{"items":[{"metadata":{"name":"web-1","namespace":"prod"},"containers":[{"name":"app","usage":{"cpu":"125m","memory":"32Mi"}}]}]}`)
	all := parseAllPodsMetricsJSON(allRaw)
	if all["prod/web-1/app"].CPUMilli != 125 || all["prod/web-1"].MemoryBytes != 32*1024*1024 {
		t.Fatalf("unexpected all pods metrics: %+v", all)
	}
}

func TestParseTableOwnerAndPodResources(t *testing.T) {
	raw := []byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1",
	"columnDefinitions":[{"name":"Name","type":"string","priority":0}],
	"rows":[{"cells":["web-1"],
	"object":{"kind":"Pod","metadata":{"name":"web-1","namespace":"prod","uid":"u-1",
	"ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"web-rs","uid":"rs-1","controller":true}]},
	"spec":{"containers":[{"name":"app","resources":{"requests":{"cpu":"250m","memory":"128Mi"},"limits":{"cpu":"500m","memory":"256Mi"}}},{"name":"sidecar","resources":{"requests":{"cpu":"50m"}}}]}}}]}`)
	res, err := parseTable(raw, nil)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("parseTable: %v %+v", err, res)
	}
	r := res.Rows[0]
	if r.Owner == nil || r.Owner.Kind != "ReplicaSet" || r.Owner.Name != "web-rs" || r.Owner.UID != "rs-1" {
		t.Fatalf("expected owner ReplicaSet/web-rs (rs-1), got %+v", r.Owner)
	}
	if r.PodResources == nil || r.PodResources.Container != "app" || r.PodResources.CPURequest != "250m" || r.PodResources.MemoryLimit != "256Mi" {
		t.Fatalf("expected main container podResources, got %+v", r.PodResources)
	}
}

func TestNeatObject(t *testing.T) {
	u := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]any{
			"name":              "web-1",
			"namespace":         "prod",
			"uid":               "abc",
			"resourceVersion":   "99",
			"creationTimestamp": "2026-01-01T00:00:00Z",
			"annotations": map[string]any{
				"kubectl.kubernetes.io/last-applied-configuration": "{}",
				"custom/keep": "yes",
			},
		},
		"spec": map[string]any{
			"nodeName":                      "node-1",
			"dnsPolicy":                     "ClusterFirst",
			"restartPolicy":                 "Always",
			"schedulerName":                 "default-scheduler",
			"serviceAccountName":            "default",
			"terminationGracePeriodSeconds": int64(30),
			"volumes": []any{
				map[string]any{"name": "kube-api-access-xyz"},
				map[string]any{"name": "data", "emptyDir": map[string]any{}},
			},
			"containers": []any{
				map[string]any{
					"name":                     "app",
					"image":                    "nginx:1.25",
					"imagePullPolicy":          "IfNotPresent",
					"terminationMessagePath":   "/dev/termination-log",
					"terminationMessagePolicy": "File",
					"resources":                map[string]any{},
					"volumeMounts": []any{
						map[string]any{"name": "kube-api-access-xyz", "mountPath": "/var/run/secrets/kubernetes.io/serviceaccount"},
						map[string]any{"name": "data", "mountPath": "/data"},
					},
				},
			},
		},
		"status": map[string]any{"phase": "Running"},
	}}
	out, err := ObjectToNeatYAML(u)
	if err != nil {
		t.Fatal(err)
	}
	for _, drop := range []string{"status:", "uid:", "resourceVersion:", "nodeName:", "ClusterFirst", "kube-api-access-xyz", "last-applied-configuration"} {
		if strings.Contains(out, drop) {
			t.Fatalf("expected %q stripped from neat YAML:\n%s", drop, out)
		}
	}
	for _, keep := range []string{"name: web-1", "custom/keep: \"yes\"", "image: nginx:1.25", "mountPath: /data"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("expected %q preserved in neat YAML:\n%s", keep, out)
		}
	}
}

func TestListTableWithSelectors(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(podTable))
	}))
	defer srv.Close()

	c := &Clients{Config: &rest.Config{Host: srv.URL}, HTTP: srv.Client()}
	ref := ResourceRef{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true}
	opts := watchOptions{labelSelector: "app=web", fieldSelector: "spec.nodeName=node-1"}
	res, err := c.listTable(context.Background(), ref, "prod", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(res.Rows))
	}
	for _, want := range []string{"labelSelector=app%3Dweb", "fieldSelector=spec.nodeName%3Dnode-1", "includeObject=Object"} {
		if !strings.Contains(gotQuery, want) {
			t.Fatalf("query %q missing %q", gotQuery, want)
		}
	}
}

func TestValidateUpdateTarget(t *testing.T) {
	ref := ResourceRef{Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment", Namespaced: true}
	makeObj := func(apiVersion, kind, ns, name string) *unstructured.Unstructured {
		meta := map[string]any{"name": name}
		if ns != "" {
			meta["namespace"] = ns
		}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": apiVersion,
			"kind":       kind,
			"metadata":   meta,
		}}
	}

	if err := validateUpdateTarget(makeObj("apps/v1", "Deployment", "prod", "web"), ref, "prod", "web"); err != nil {
		t.Fatalf("matching target failed: %v", err)
	}
	if err := validateUpdateTarget(makeObj("apps/v1", "Deployment", "", "web"), ref, "prod", "web"); err != nil {
		t.Fatalf("omitted namespace on same object should default cleanly, got: %v", err)
	}

	for _, tc := range []struct {
		name string
		obj  *unstructured.Unstructured
		want string
	}{
		{"renamed", makeObj("apps/v1", "Deployment", "prod", "web-2"), "metadata.name"},
		{"re-namespaced", makeObj("apps/v1", "Deployment", "staging", "web"), "metadata.namespace"},
		{"wrong kind", makeObj("apps/v1", "StatefulSet", "prod", "web"), "kind"},
		{"wrong group", makeObj("v1", "Deployment", "prod", "web"), "apiVersion"},
	} {
		err := validateUpdateTarget(tc.obj, ref, "prod", "web")
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "field is immutable") {
			t.Fatalf("%s: expected immutable error mentioning %q, got %v", tc.name, tc.want, err)
		}
	}

	nsRef := ResourceRef{Group: "", Version: "v1", Resource: "namespaces", Kind: "Namespace", Namespaced: false}
	if err := validateUpdateTarget(makeObj("v1", "Namespace", "extra", "prod"), nsRef, "", "prod"); err == nil {
		t.Fatal("expected cluster-scoped object with namespace to be rejected")
	}
}

type testResetMapper struct {
	*meta.DefaultRESTMapper
}

func (testResetMapper) Reset() {}

func TestUpdateObjectUsesPutAndPreservesResourceVersion(t *testing.T) {
	var gotMethod string
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	dyn, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	baseMapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Version: "v1"}})
	baseMapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "PersistentVolume"}, meta.RESTScopeRoot)

	svc := &Service{baseCtx: context.Background()}
	clients := &Clients{Dynamic: dyn, Mapper: testResetMapper{baseMapper}}
	pv := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "PersistentVolume",
		"metadata": map[string]any{
			"name":            "pv-1",
			"resourceVersion": "99",
			"managedFields":   []any{map[string]any{"manager": "kube-controller-manager"}},
		},
	}}

	res, err := svc.updateObject(clients, pv, nil, "")
	if err != nil {
		t.Fatalf("updateObject failed: %v", err)
	}
	if res.Kind != "PersistentVolume" || res.Name != "pv-1" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/v1/persistentvolumes/pv-1" {
		t.Fatalf("got %s %s, want PUT /api/v1/persistentvolumes/pv-1", gotMethod, gotPath)
	}
	metaOut, _ := gotBody["metadata"].(map[string]any)
	if metaOut["resourceVersion"] != "99" {
		t.Fatalf("resourceVersion = %v, want 99", metaOut["resourceVersion"])
	}
	if _, hasManaged := metaOut["managedFields"]; hasManaged {
		t.Fatal("expected managedFields to be stripped before PUT")
	}
	if _, hasFinalizers := metaOut["finalizers"]; hasFinalizers {
		t.Fatal("expected omitted finalizers not to be re-added")
	}
}

func TestRunWatchRelistsOn410Gone(t *testing.T) {
	listCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("watch") != "" {
			if r.URL.Query().Get("resourceVersion") == "1" {
				// Simulate 410 Gone watch expiry.
				_, _ = w.Write([]byte(`{"type":"ERROR","object":{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Expired","code":410}}` + "\n"))
				return
			}
			// Keep second watch open until client cancels.
			<-r.Context().Done()
			return
		}
		listCalls++
		rv := "1"
		name := "pod-a"
		if listCalls >= 2 {
			rv = "2"
			name = "pod-b"
		}
		_, _ = w.Write([]byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":"` + rv + `"},"columnDefinitions":[{"name":"Name","type":"string"}],"rows":[{"cells":["` + name + `"],"object":{"metadata":{"uid":"` + name + `","name":"` + name + `","namespace":"default"}}}]}`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	c := &Clients{
		Config: &rest.Config{Host: srv.URL},
		HTTP:   srv.Client(),
	}
	ref := ResourceRef{Version: "v1", Resource: "pods", Kind: "Pod", Namespaced: true}
	var lastName string
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.runWatch(ctx, ref, "default", watchOptions{}, func(ev WatchEvent) {
			if ev.Reset && len(ev.Upserts) > 0 {
				lastName = ev.Upserts[0].Name
				if lastName == "pod-b" {
					cancel()
				}
			}
		})
	}()
	<-done

	if listCalls != 2 || lastName != "pod-b" {
		t.Fatalf("expected relist after 410 Gone (listCalls=2, pod-b), got listCalls=%d lastName=%q", listCalls, lastName)
	}
}

func TestUpdateObjectRebasesOn409Conflict(t *testing.T) {
	putCount := 0
	var finalBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPut:
			putCount++
			b, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			metaMap, _ := body["metadata"].(map[string]any)
			if metaMap["resourceVersion"] == "10" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","code":409,"message":"Operation cannot be fulfilled on nodes \"worker-1\": the object has been modified; please apply your changes to the latest version and try again"}`))
				return
			}
			finalBody = body
			_, _ = w.Write(b)
		case http.MethodGet:
			_, _ = w.Write([]byte(`{
				"apiVersion":"v1","kind":"Node",
				"metadata":{
					"name":"worker-1","resourceVersion":"11",
					"labels":{"role":"worker","remove-me":"yes"},
					"annotations":{"node.alpha.kubernetes.io/ttl":"0","kubelet/hb":"2"}
				},
				"spec":{"unschedulable":false},
				"status":{"conditions":[{"type":"Ready","status":"True","lastHeartbeatTime":"t2"}]}
			}`))
		}
	}))
	defer srv.Close()

	dyn, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	baseMapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Version: "v1"}})
	baseMapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "Node"}, meta.RESTScopeRoot)

	svc := &Service{baseCtx: context.Background()}
	clients := &Clients{Dynamic: dyn, Mapper: testResetMapper{baseMapper}}

	base := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata": map[string]any{
			"name":            "worker-1",
			"resourceVersion": "10",
			"labels":          map[string]any{"role": "worker", "remove-me": "yes"},
			"annotations":     map[string]any{"node.alpha.kubernetes.io/ttl": "0"},
		},
		"spec":   map[string]any{"unschedulable": false},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "lastHeartbeatTime": "t1"}}},
	}}
	edited := base.DeepCopy()
	_ = unstructured.SetNestedMap(edited.Object, map[string]any{"role": "worker", "team": "platform"}, "metadata", "labels")

	res, err := svc.updateObject(clients, edited, base, "")
	if err != nil {
		t.Fatalf("expected 409 rebase to succeed, got %v", err)
	}
	if res.Name != "worker-1" || putCount != 2 {
		t.Fatalf("res=%+v putCount=%d", res, putCount)
	}
	metaOut := finalBody["metadata"].(map[string]any)
	if metaOut["resourceVersion"] != "11" {
		t.Fatalf("expected latest resourceVersion 11, got %v", metaOut["resourceVersion"])
	}
	labels := metaOut["labels"].(map[string]any)
	if labels["team"] != "platform" || labels["remove-me"] != nil {
		t.Fatalf("expected user label edit and deletion preserved, got %+v", labels)
	}
	ann := metaOut["annotations"].(map[string]any)
	if ann["kubelet/hb"] != "2" {
		t.Fatalf("expected server concurrent annotation preserved, got %+v", ann)
	}
}

func TestRebaseObjectMapDetectsRealConflict(t *testing.T) {
	base := map[string]any{
		"metadata": map[string]any{"name": "worker-1", "resourceVersion": "1"},
		"spec":     map[string]any{"unschedulable": false},
	}
	latest := map[string]any{
		"metadata": map[string]any{"name": "worker-1", "resourceVersion": "2"},
		"spec":     map[string]any{"unschedulable": true},
	}
	edited := map[string]any{
		"metadata": map[string]any{"name": "worker-1", "resourceVersion": "1"},
		"spec":     map[string]any{"taints": []any{"a"}, "unschedulable": "custom"},
	}
	_, conflicts := rebaseObjectMap(base, latest, edited)
	if len(conflicts) != 1 || conflicts[0] != "spec.unschedulable" {
		t.Fatalf("expected conflict on spec.unschedulable, got %v", conflicts)
	}
}

func TestFetchObjectMetricsAvailability(t *testing.T) {
	hasMetrics := false
	hasPodSample := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !hasMetrics {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
			return
		}
		switch r.URL.Path {
		case "/apis/metrics.k8s.io/v1beta1":
			_, _ = w.Write([]byte(`{"kind":"APIResourceList","groupVersion":"metrics.k8s.io/v1beta1"}`))
		case "/apis/metrics.k8s.io/v1beta1/namespaces/prod/pods/web-1":
			if !hasPodSample {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
				return
			}
			_, _ = w.Write([]byte(`{"containers":[{"name":"app","usage":{"cpu":"100m","memory":"64Mi"}}]}`))
		case "/apis/metrics.k8s.io/v1beta1/namespaces/prod/pods":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{baseCtx: context.Background()}
	c := &Clients{Typed: cs}

	if m, avail := svc.fetchObjectMetrics(c, "Pod", "prod", "web-1", nil); avail || len(m) != 0 {
		t.Fatalf("expected unavailable metrics without metrics-server, got avail=%v metrics=%+v", avail, m)
	}

	hasMetrics = true
	if m, avail := svc.fetchObjectMetrics(c, "Pod", "prod", "web-1", nil); !avail || len(m) != 0 {
		t.Fatalf("expected avail=true when metrics-server exists even without sample yet, got avail=%v metrics=%+v", avail, m)
	}

	hasPodSample = true
	if m, avail := svc.fetchObjectMetrics(c, "Pod", "prod", "web-1", nil); !avail || m["app"].CPUMilli != 100 {
		t.Fatalf("expected pod sample with avail=true, got avail=%v metrics=%+v", avail, m)
	}
}

func TestMatchServicesForPod(t *testing.T) {
	list := &corev1.ServiceList{Items: []corev1.Service{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod"},
			Spec: corev1.ServiceSpec{
				Type:      corev1.ServiceTypeClusterIP,
				ClusterIP: "10.96.0.10",
				Selector:  map[string]string{"app": "web", "tier": "fe"},
				Ports:     []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(8080)}},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "prod"},
			Spec:       corev1.ServiceSpec{Selector: map[string]string{"app": "api"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "headless-no-sel", Namespace: "prod"},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName},
		},
	}}
	got := matchServicesForPod(map[string]string{"app": "web", "tier": "fe", "pod-template-hash": "abc"}, list)
	if len(got) != 1 || got[0].Name != "web" || got[0].Ports != "80->8080/TCP" {
		t.Fatalf("unexpected matching services: %+v", got)
	}
}

func TestParseTableHTTPRouteConditions(t *testing.T) {
	raw := []byte(`{
		"kind":"Table","apiVersion":"meta.k8s.io/v1","metadata":{"resourceVersion":"9"},
		"columnDefinitions":[{"name":"Name","type":"string"}],
		"rows":[{
			"cells":["app-route"],
			"object":{
				"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute",
				"metadata":{"name":"app-route","namespace":"prod","uid":"u1"},
				"status":{"parents":[
					{"conditions":[{"type":"Accepted","status":"True"},{"type":"ResolvedRefs","status":"False"}]}
				]}
			}
		}]
	}`)
	res, err := parseTable(raw, nil)
	if err != nil {
		t.Fatalf("parseTable: %v", err)
	}
	if len(res.Columns) != 3 || res.Columns[1].Name != "Accepted" || res.Columns[2].Name != "Resolved" {
		t.Fatalf("unexpected columns: %+v", res.Columns)
	}
	if res.Rows[0].Cells[1] != "true" || res.Rows[0].Cells[2] != "false" {
		t.Fatalf("unexpected cells: %+v", res.Rows[0].Cells)
	}
}

func TestDecodeManifestInt64RebaseConsistency(t *testing.T) {
	objs, err := DecodeManifest(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
spec:
  replicas: 4
`)
	if err != nil || len(objs) != 1 {
		t.Fatalf("DecodeManifest: err=%v len=%d", err, len(objs))
	}
	rep, found, err := unstructured.NestedInt64(objs[0].Object, "spec", "replicas")
	if err != nil || !found || rep != 4 {
		t.Fatalf("expected int64(4), got rep=%d found=%v err=%v", rep, found, err)
	}
}

func TestNeatObjectPreservesRequiredEmptyMaps(t *testing.T) {
	np := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "deny-all", "namespace": "prod", "uid": "u1"},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []any{"Ingress"},
		},
	}}
	out, err := ObjectToNeatYAML(np)
	if err != nil {
		t.Fatalf("ObjectToNeatYAML(NetworkPolicy): %v", err)
	}
	if !strings.Contains(out, "podSelector: {}") {
		t.Fatalf("expected podSelector: {} to be preserved, got:\n%s", out)
	}

	pdb := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "policy/v1",
		"kind":       "PodDisruptionBudget",
		"metadata":   map[string]any{"name": "all-pods", "namespace": "prod"},
		"spec": map[string]any{
			"minAvailable": int64(1),
			"selector":     map[string]any{},
		},
	}}
	pdbOut, err := ObjectToNeatYAML(pdb)
	if err != nil {
		t.Fatalf("ObjectToNeatYAML(PDB): %v", err)
	}
	if !strings.Contains(pdbOut, "selector: {}") {
		t.Fatalf("expected selector: {} to be preserved, got:\n%s", pdbOut)
	}
}
