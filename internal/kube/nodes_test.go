package kube

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestClassifyDrainPod(t *testing.T) {
	controller := []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-abc"}}
	dsOwner := []metav1.OwnerReference{{Kind: "DaemonSet", Name: "agent"}}

	tests := []struct {
		name string
		pod  corev1.Pod
		opts DrainOptions
		want drainAction
	}{
		{
			name: "completed pod skipped",
			pod:  corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodSucceeded}},
			want: drainSkip,
		},
		{
			name: "mirror pod skipped",
			pod:  corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{corev1.MirrorPodAnnotationKey: "hash"}}},
			want: drainSkip,
		},
		{
			name: "daemonset skipped when ignored",
			pod:  corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: dsOwner}},
			opts: DrainOptions{IgnoreDaemonSets: true},
			want: drainSkip,
		},
		{
			name: "daemonset rejected when not ignored",
			pod:  corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: dsOwner}},
			opts: DrainOptions{IgnoreDaemonSets: false},
			want: drainReject,
		},
		{
			name: "unmanaged rejected without force",
			pod:  corev1.Pod{},
			opts: DrainOptions{Force: false},
			want: drainReject,
		},
		{
			name: "unmanaged allowed with force",
			pod:  corev1.Pod{},
			opts: DrainOptions{Force: true},
			want: drainEvict,
		},
		{
			name: "emptyDir rejected without deleteEmptyDirData",
			pod: corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{OwnerReferences: controller},
				Spec:       corev1.PodSpec{Volumes: []corev1.Volume{{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}},
			},
			opts: DrainOptions{DeleteEmptyDirData: false},
			want: drainReject,
		},
		{
			name: "normal controlled pod evicted",
			pod:  corev1.Pod{ObjectMeta: metav1.ObjectMeta{OwnerReferences: controller}},
			opts: DrainOptions{IgnoreDaemonSets: true},
			want: drainEvict,
		},
	}

	for _, tc := range tests {
		got, _ := classifyDrainPod(&tc.pod, tc.opts)
		if got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDrainNodeEvictionAndDeleteModes(t *testing.T) {
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-1"}}
	rsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "web-1",
			Namespace:       "prod",
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-rs"}},
		},
		Spec: corev1.PodSpec{NodeName: "worker-1"},
	}
	dsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "agent-1",
			Namespace:       "kube-system",
			OwnerReferences: []metav1.OwnerReference{{Kind: "DaemonSet", Name: "agent"}},
		},
		Spec: corev1.PodSpec{NodeName: "worker-1"},
	}

	// Eviction API mode with gracePeriodSeconds=30.
	fakeEvict := k8sfake.NewSimpleClientset(node.DeepCopy(), rsPod.DeepCopy(), dsPod.DeepCopy())
	var evictedGrace *int64
	fakeEvict.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		ca, ok := action.(k8stesting.CreateAction)
		if ok && ca.GetSubresource() == "eviction" {
			if ev, ok := ca.GetObject().(*policyv1.Eviction); ok && ev.DeleteOptions != nil {
				evictedGrace = ev.DeleteOptions.GracePeriodSeconds
			}
			return true, ca.GetObject(), nil
		}
		return false, nil, nil
	})
	svc := &Service{baseCtx: context.Background()}
	res, err := svc.drainNode(&Clients{Typed: fakeEvict}, "worker-1", DrainOptions{
		IgnoreDaemonSets:   true,
		GracePeriodSeconds: 30,
	})
	if err != nil {
		t.Fatalf("drainNode (evict): %v", err)
	}
	if !res.Cordoned || res.Evicted != 1 || res.Skipped != 1 || len(res.Errors) != 0 {
		t.Fatalf("unexpected evict result: %+v", res)
	}
	if evictedGrace == nil || *evictedGrace != 30 {
		t.Fatalf("expected eviction gracePeriodSeconds=30, got %v", evictedGrace)
	}
	gotNode, _ := fakeEvict.CoreV1().Nodes().Get(context.Background(), "worker-1", metav1.GetOptions{})
	if !gotNode.Spec.Unschedulable {
		t.Fatal("expected worker-1 to be cordoned")
	}

	// DisableEviction mode deletes the pod directly.
	fakeDel := k8sfake.NewSimpleClientset(node.DeepCopy(), rsPod.DeepCopy(), dsPod.DeepCopy())
	res2, err := svc.drainNode(&Clients{Typed: fakeDel}, "worker-1", DrainOptions{
		IgnoreDaemonSets:   true,
		DisableEviction:    true,
		GracePeriodSeconds: 0,
	})
	if err != nil {
		t.Fatalf("drainNode (delete): %v", err)
	}
	if !res2.Cordoned || res2.Evicted != 1 || res2.Skipped != 1 {
		t.Fatalf("unexpected delete result: %+v", res2)
	}
	if _, err := fakeDel.CoreV1().Pods("prod").Get(context.Background(), "web-1", metav1.GetOptions{}); err == nil {
		t.Fatal("expected web-1 to be deleted in DisableEviction mode")
	}
}
