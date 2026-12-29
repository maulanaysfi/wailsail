package kube

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHealthSummaries(t *testing.T) {
	rep := int32(2)
	deps := &appsv1.DeploymentList{Items: []appsv1.Deployment{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Generation: 1},
			Spec:       appsv1.DeploymentSpec{Replicas: &rep},
			Status:     appsv1.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 2, ReadyReplicas: 2, AvailableReplicas: 2},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "api", Generation: 2},
			Spec:       appsv1.DeploymentSpec{Replicas: &rep},
			Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, UpdatedReplicas: 2, ReadyReplicas: 1, AvailableReplicas: 1},
		},
	}}
	card := summarizeDeploymentHealth(deps)
	if card.Healthy != 1 || card.Total != 2 || card.Tone != "warn" || card.Note != "1 deployment needs attention." {
		t.Fatalf("unexpected deployment card: %+v", card)
	}

	comp := int32(1)
	jobs := &batchv1.JobList{Items: []batchv1.Job{
		{Spec: batchv1.JobSpec{Completions: &comp}, Status: batchv1.JobStatus{Failed: 1}},
		{Spec: batchv1.JobSpec{Completions: &comp}, Status: batchv1.JobStatus{Active: 1}},
	}}
	jobCard := summarizeJobHealth(jobs)
	if jobCard.Healthy != 0 || jobCard.Total != 2 || jobCard.Tone != "bad" || jobCard.Verb != "succeed" {
		t.Fatalf("unexpected job card: %+v", jobCard)
	}

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	events := &corev1.EventList{Items: []corev1.Event{
		{
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Namespace: "prod", Name: "web-1"},
			Type:           corev1.EventTypeWarning,
			Reason:         "BackOff",
			Message:        "Back-off restarting failed container",
			Count:          3,
			LastTimestamp:  metav1.NewTime(now.Add(-30 * time.Minute)),
		},
		{
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Namespace: "prod", Name: "old"},
			Type:           corev1.EventTypeWarning,
			Reason:         "OldEvent",
			LastTimestamp:  metav1.NewTime(now.Add(-10 * time.Hour)),
		},
	}}
	gotEvents := collectOverviewEvents(events, nil, now.Add(-7*time.Hour))
	if len(gotEvents) != 1 || gotEvents[0].Reason != "BackOff" || gotEvents[0].Count != 3 {
		t.Fatalf("unexpected overview events: %+v", gotEvents)
	}

	// Empty resource lists should produce Total == 0 and be omitted from ClusterHealth cards.
	if emptyCard := summarizePVHealth(nil); emptyCard.Total != 0 {
		t.Fatalf("expected nil PV list Total=0, got %+v", emptyCard)
	}

	// Helm metadata-only summary picks latest revision per (namespace, name).
	helmMeta := &metav1.PartialObjectMetadataList{Items: []metav1.PartialObjectMetadata{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: "sh.helm.release.v1.web.v1", Labels: map[string]string{"name": "web", "version": "1", "status": "failed"}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: "sh.helm.release.v1.web.v2", Labels: map[string]string{"name": "web", "version": "2", "status": "deployed"}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "db", Name: "sh.helm.release.v1.pg.v1", Labels: map[string]string{"name": "pg", "version": "1", "status": "failed"}}},
	}}
	helmCard, ok := summarizeHelmHealthMeta(helmMeta)
	if !ok || helmCard.Healthy != 1 || helmCard.Total != 2 || helmCard.Tone != "warn" {
		t.Fatalf("unexpected helm metadata card (ok=%v): %+v", ok, helmCard)
	}
	// Desynced deployed release counts as unhealthy.
	latest, ok := latestHelmMeta(helmMeta)
	if !ok {
		t.Fatalf("expected latestHelmMeta ok=true")
	}
	desyncCard := summarizeHelmLatestMeta(latest, map[string]string{"app/web": "Desynced"})
	if desyncCard.Healthy != 0 || desyncCard.Total != 2 || desyncCard.Tone != "bad" {
		t.Fatalf("expected Desynced release unhealthy, got %+v", desyncCard)
	}
	// Missing labels should signal fallback to full Secret decode.
	incompleteMeta := &metav1.PartialObjectMetadataList{Items: []metav1.PartialObjectMetadata{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: "sh.helm.release.v1.web.v1", Labels: map[string]string{"owner": "helm"}}},
	}}
	if _, ok := summarizeHelmHealthMeta(incompleteMeta); ok {
		t.Fatalf("expected incomplete helm metadata to return ok=false for fallback")
	}

	// Cached event snapshot filtering respects requested trailing window.
	snapshotEvents := []OverviewEvent{
		{Name: "recent", LastSeen: now.Add(-30 * time.Minute).Format(time.RFC3339)},
		{Name: "mid", LastSeen: now.Add(-4 * time.Hour).Format(time.RFC3339)},
		{Name: "old", LastSeen: now.Add(-12 * time.Hour).Format(time.RFC3339)},
	}
	if f1 := filterOverviewEventsByCutoff(snapshotEvents, now.Add(-1*time.Hour)); len(f1) != 1 || f1[0].Name != "recent" {
		t.Fatalf("expected 1 event within 1h, got %+v", f1)
	}
	if f7 := filterOverviewEventsByCutoff(snapshotEvents, now.Add(-7*time.Hour)); len(f7) != 2 {
		t.Fatalf("expected 2 events within 7h, got %+v", f7)
	}
	if f24 := filterOverviewEventsByCutoff(snapshotEvents, now.Add(-24*time.Hour)); len(f24) != 3 {
		t.Fatalf("expected 3 events within 24h, got %+v", f24)
	}
}

func TestComputeClusterResources(t *testing.T) {
	nodes := &corev1.NodeList{Items: []corev1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "node-hi"},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("4"),
					corev1.ResourceMemory: resource.MustParse("16Gi"),
					corev1.ResourcePods:   resource.MustParse("110"),
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "node-lo"},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("4"),
					corev1.ResourceMemory: resource.MustParse("16Gi"),
					corev1.ResourcePods:   resource.MustParse("110"),
				},
			},
		},
	}}
	pods := &corev1.PodList{Items: []corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "kube-system"},
			Spec: corev1.PodSpec{
				NodeName: "node-hi",
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("800m"),
						corev1.ResourceMemory: resource.MustParse("2Gi"),
					},
				}}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	}}
	nodeMetrics := map[string]ContainerMetrics{
		"node-hi": {CPUMilli: 1200, MemoryBytes: 144 * 1024 * 1024 * 1024 / 10},
		"node-lo": {CPUMilli: 400, MemoryBytes: 1600 * 1024 * 1024},
	}
	var podMetricsList podMetricsListPayload
	podMetricsList.Items = []podMetricsPayload{
		func() podMetricsPayload {
			var p podMetricsPayload
			p.Metadata.Name = "p1"
			p.Metadata.Namespace = "kube-system"
			p.Containers = []struct {
				Name  string `json:"name"`
				Usage struct {
					CPU    string `json:"cpu"`
					Memory string `json:"memory"`
				} `json:"usage"`
			}{{Name: "c", Usage: struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			}{CPU: "800m", Memory: "2Gi"}}}
			return p
		}(),
	}

	res := computeClusterResources(nodes, pods, nodeMetrics, &podMetricsList, true, true)
	if !res.MetricsAvailable || res.NodeCount != 2 {
		t.Fatalf("unexpected cluster resources header: %+v", res)
	}
	if res.HighestNode == nil || res.HighestNode.Name != "node-hi" {
		t.Fatalf("expected node-hi highest, got %+v", res.HighestNode)
	}
	if res.LowestNode == nil || res.LowestNode.Name != "node-lo" {
		t.Fatalf("expected node-lo lowest, got %+v", res.LowestNode)
	}
	// Cluster CPU allocatable = 8000m, kube-system usage = 800m -> 10% cluster CPU!
	if len(res.Workloads) != 1 || res.Workloads[0].CPUClusterPct != 10 {
		t.Fatalf("expected kube-system CPUClusterPct=10, got %+v", res.Workloads)
	}
	// Average CPU across node-hi (30%) and node-lo (10%) = 20% (inclusive of min and max nodes).
	if res.NodeAverage.CPUPct != 20 {
		t.Fatalf("expected NodeAverage.CPUPct=20, got %+v", res.NodeAverage)
	}
}
