package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// NodeMetricsResult holds live CPU/memory usage and allocatable capacity per node.
type NodeMetricsResult struct {
	Available   bool                        `json:"available"`
	Metrics     map[string]ContainerMetrics `json:"metrics"`
	Allocatable map[string]ContainerMetrics `json:"allocatable"`
}

// DrainOptions controls which pods may be evicted or deleted when draining a node.
type DrainOptions struct {
	IgnoreDaemonSets   bool  `json:"ignoreDaemonSets"`
	DeleteEmptyDirData bool  `json:"deleteEmptyDirData"`
	Force              bool  `json:"force"`
	DisableEviction    bool  `json:"disableEviction"`
	GracePeriodSeconds int64 `json:"gracePeriodSeconds"`
}

// DrainResult summarizes the outcome of draining a node.
type DrainResult struct {
	Cordoned bool     `json:"cordoned"`
	Evicted  int      `json:"evicted"`
	Skipped  int      `json:"skipped"`
	Errors   []string `json:"errors,omitempty"`
}

// NodeMetrics returns live CPU/memory usage and allocatable capacity for all nodes.
func (s *Service) NodeMetrics(contextName string) (NodeMetricsResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return NodeMetricsResult{}, err
	}
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()

	res := NodeMetricsResult{
		Metrics:     map[string]ContainerMetrics{},
		Allocatable: map[string]ContainerMetrics{},
	}
	if nodes, err := c.Typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{}); err == nil {
		for i := range nodes.Items {
			n := &nodes.Items[i]
			cpu, mem, _ := nodeAllocatable(n)
			res.Allocatable[n.Name] = ContainerMetrics{CPUMilli: cpu, MemoryBytes: mem}
		}
	}
	if raw, err := c.Typed.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").DoRaw(ctx); err == nil {
		res.Available = true
		res.Metrics = parseNodeMetricsListJSON(raw)
	}
	return res, nil
}

// CordonNode marks a node unschedulable (cordon) or schedulable (uncordon).
func (s *Service) CordonNode(contextName, name string, unschedulable bool) error {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return err
	}
	return s.cordonNode(c, name, unschedulable)
}

func (s *Service) cordonNode(c *Clients, name string, unschedulable bool) error {
	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout)
	defer cancel()
	patch, _ := json.Marshal(map[string]any{
		"spec": map[string]any{"unschedulable": unschedulable},
	})
	_, err := c.Typed.CoreV1().Nodes().Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

type drainAction int

const (
	drainEvict drainAction = iota
	drainSkip
	drainReject
)

func classifyDrainPod(p *corev1.Pod, opts DrainOptions) (drainAction, string) {
	if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
		return drainSkip, "completed"
	}
	if _, isMirror := p.Annotations[corev1.MirrorPodAnnotationKey]; isMirror {
		return drainSkip, "mirror pod"
	}
	isDS := false
	for _, ref := range p.OwnerReferences {
		if ref.Kind == "DaemonSet" {
			isDS = true
			break
		}
	}
	if isDS {
		if opts.IgnoreDaemonSets {
			return drainSkip, "DaemonSet"
		}
		return drainReject, "DaemonSet-managed pod (enable Ignore DaemonSets)"
	}
	if len(p.OwnerReferences) == 0 && !opts.Force {
		return drainReject, "unmanaged pod without controller (enable Force)"
	}
	if !opts.DeleteEmptyDirData {
		for _, v := range p.Spec.Volumes {
			if v.EmptyDir != nil {
				return drainReject, fmt.Sprintf("uses emptyDir volume %q (enable Delete emptyDir data)", v.Name)
			}
		}
	}
	return drainEvict, ""
}

// DrainNode cordons a node and evicts (or deletes) eligible pods according to opts.
func (s *Service) DrainNode(contextName, name string, opts DrainOptions) (DrainResult, error) {
	c, err := s.mgr.For(contextName)
	if err != nil {
		return DrainResult{}, err
	}
	return s.drainNode(c, name, opts)
}

func (s *Service) drainNode(c *Clients, name string, opts DrainOptions) (DrainResult, error) {
	if err := s.cordonNode(c, name, true); err != nil {
		return DrainResult{}, fmt.Errorf("cordon node %s: %w", name, err)
	}
	res := DrainResult{Cordoned: true}

	ctx, cancel := context.WithTimeout(s.baseCtx, metaRequestTimeout*3)
	defer cancel()
	pods, err := c.Typed.CoreV1().Pods("").List(ctx, metav1.ListOptions{
		FieldSelector: "spec.nodeName=" + name,
	})
	if err != nil {
		return res, err
	}

	delOpts := metav1.DeleteOptions{}
	if opts.GracePeriodSeconds >= 0 {
		gp := opts.GracePeriodSeconds
		delOpts.GracePeriodSeconds = &gp
	}

	for i := range pods.Items {
		p := &pods.Items[i]
		act, reason := classifyDrainPod(p, opts)
		switch act {
		case drainSkip:
			res.Skipped++
			continue
		case drainReject:
			res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %s", p.Namespace, p.Name, reason))
			continue
		}
		if opts.DisableEviction {
			err = c.Typed.CoreV1().Pods(p.Namespace).Delete(ctx, p.Name, delOpts)
		} else {
			ev := &policyv1.Eviction{
				ObjectMeta:    metav1.ObjectMeta{Namespace: p.Namespace, Name: p.Name},
				DeleteOptions: &delOpts,
			}
			err = c.Typed.CoreV1().Pods(p.Namespace).EvictV1(ctx, ev)
		}
		if err != nil && !apierrors.IsNotFound(err) {
			res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %s", p.Namespace, p.Name, strings.TrimSpace(err.Error())))
			continue
		}
		res.Evicted++
	}
	return res, nil
}
