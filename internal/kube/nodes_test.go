package kube

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
