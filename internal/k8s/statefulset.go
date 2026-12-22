package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	fluxCDReconcileAnnotation     = "kustomize.toolkit.fluxcd.io/reconcile"
	argoCDSkipReconcileAnnotation = "argocd.argoproj.io/skip-reconcile"

	// savedStateAnnotation holds the state to restore (JSON savedState). It is
	// set with the scale down and removed with the scale up, so it is only
	// left behind by a run killed in between (OOM, node lost).
	savedStateAnnotation = "k8s-plex-backup/saved-state"
)

// pauseValues are the values ScaleDown gives to the GitOps annotations.
var pauseValues = map[string]string{
	fluxCDReconcileAnnotation:     "disabled",
	argoCDSkipReconcileAnnotation: "true",
}

type savedState struct {
	Replicas    int32             `json:"replicas"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// readSavedState returns the state left by a killed run, or nil if there is none.
func readSavedState(sts *appsv1.StatefulSet) (*savedState, error) {
	raw, ok := sts.Annotations[savedStateAnnotation]
	if !ok {
		return nil, nil
	}
	var saved savedState
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return nil, fmt.Errorf("invalid annotation %s: %w", savedStateAnnotation, err)
	}
	return &saved, nil
}

// GitOpsOptions controls which GitOps controllers should pause reconciliation during scaling.
type GitOpsOptions struct {
	FluxCD bool
	ArgoCD bool
	// PreviousAnnotations holds the values the GitOps annotations had before
	// the scale down (a missing key means the annotation was not set).
	// ScaleUp restores these values instead of always removing the
	// annotations. Fill it with CaptureGitOpsAnnotations.
	PreviousAnnotations map[string]string
}

// CaptureGitOpsAnnotations reads the StatefulSet and returns a copy of
// options whose PreviousAnnotations holds the current values of the enabled
// GitOps annotations. Call it before ScaleDown so ScaleUp can put them back.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
func CaptureGitOpsAnnotations(ctx context.Context, clientset kubernetes.Interface, namespace, name string, options GitOpsOptions) (GitOpsOptions, error) {
	options.PreviousAnnotations = map[string]string{}
	if !options.FluxCD && !options.ArgoCD {
		return options, nil
	}
	sts, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return options, fmt.Errorf("failed to read annotations of statefulset %s/%s: %w", namespace, name, err)
	}
	saved, err := readSavedState(sts)
	if err != nil {
		return options, fmt.Errorf("statefulset %s/%s: %w", namespace, name, err)
	}
	for _, key := range options.annotationKeys() {
		v, ok := sts.Annotations[key]
		if saved != nil && v == pauseValues[key] {
			// Paused by a killed run, not by the user.
			v, ok = saved.Annotations[key]
		}
		if ok {
			options.PreviousAnnotations[key] = v
		}
	}
	return options, nil
}

// annotationKeys returns the GitOps annotations managed with these options.
func (o GitOpsOptions) annotationKeys() []string {
	var keys []string
	if o.FluxCD {
		keys = append(keys, fluxCDReconcileAnnotation)
	}
	if o.ArgoCD {
		keys = append(keys, argoCDSkipReconcileAnnotation)
	}
	return keys
}

// Func allow to scale down a StatefulSet with his namespace and name.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
// originalReplicas: Replica count to restore, saved on the StatefulSet in case this run is killed
func ScaleDown(ctx context.Context, clientset kubernetes.Interface, namespace, name string, originalReplicas int32, options GitOpsOptions) error {
	log.Printf("Trying to scale down %s/%s", namespace, name)
	saved, err := json.Marshal(savedState{Replicas: originalReplicas, Annotations: options.PreviousAnnotations})
	if err != nil {
		return fmt.Errorf("scale down failed for statefulset %s/%s: %w", namespace, name, err)
	}
	annotations := map[string]interface{}{savedStateAnnotation: string(saved)}
	for _, key := range options.annotationKeys() {
		annotations[key] = pauseValues[key]
	}
	patch, err := scalePatch(0, annotations)
	if err != nil {
		return fmt.Errorf("scale down failed for statefulset %s/%s: %w", namespace, name, err)
	}
	_, err = clientset.AppsV1().StatefulSets(namespace).Patch(
		ctx,
		name,
		types.MergePatchType,
		patch,
		metav1.PatchOptions{},
	)
	if err != nil {
		return fmt.Errorf("scale down failed for statefulset %s/%s: %w", namespace, name, err)
	}
	log.Printf("%s/%s scaled down", namespace, name)
	return nil
}

// GetReplicas returns the desired number of replicas (spec.replicas) of a
// StatefulSet. A nil spec.replicas means 1, as defaulted by Kubernetes. If a
// killed run left it at 0, the count saved by that run is returned instead.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
func GetReplicas(ctx context.Context, clientset kubernetes.Interface, namespace, name string) (int32, error) {
	sts, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return 0, fmt.Errorf("failed to get statefulset %s/%s: %w", namespace, name, err)
	}
	if sts.Spec.Replicas == nil {
		return 1, nil
	}
	if *sts.Spec.Replicas == 0 {
		saved, err := readSavedState(sts)
		if err != nil {
			return 0, fmt.Errorf("statefulset %s/%s: %w", namespace, name, err)
		}
		if saved != nil {
			log.Printf("A previous run did not scale %s/%s back up, restoring its %d replica(s)", namespace, name, saved.Replicas)
			return saved.Replicas, nil
		}
	}
	return *sts.Spec.Replicas, nil
}

// Func allow to scale up a StatefulSet with his namespace and name.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
// replicas: Number of replicas to restore (the value read before the scale down)
func ScaleUp(ctx context.Context, clientset kubernetes.Interface, namespace, name string, replicas int32, options GitOpsOptions) error {
	log.Printf("Trying to scale up %s/%s to %d replica(s)", namespace, name, replicas)
	annotations := map[string]interface{}{savedStateAnnotation: nil}
	for _, key := range options.annotationKeys() {
		// Put back the value the user had set before the backup, or
		// remove the annotation if there was none (nil deletes the key
		// in a JSON merge patch).
		if previous, ok := options.PreviousAnnotations[key]; ok {
			annotations[key] = previous
		} else {
			annotations[key] = nil
		}
	}
	patch, err := scalePatch(replicas, annotations)
	if err != nil {
		return fmt.Errorf("scale up failed for statefulset %s/%s: %w", namespace, name, err)
	}
	_, err = clientset.AppsV1().StatefulSets(namespace).Patch(
		ctx,
		name,
		types.MergePatchType,
		patch,
		metav1.PatchOptions{},
	)
	if err != nil {
		return fmt.Errorf("scale up failed for statefulset %s/%s: %w", namespace, name, err)
	}
	log.Printf("%s/%s scaled up", namespace, name)
	return nil
}

func scalePatch(replicas int32, annotations map[string]interface{}) ([]byte, error) {
	patch := map[string]interface{}{"spec": map[string]int32{"replicas": replicas}}
	if len(annotations) > 0 {
		patch["metadata"] = map[string]interface{}{"annotations": annotations}
	}
	return json.Marshal(patch)
}

// Find the State of the pod. Return True if it is Ready, else return False.
// pod: Pod resource to check
func IsPodReady(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

// Pull (with interval and timeout) a Pod resource until it's Ready.
// clientset: Kubernetes clientset
// namespace: Namespace of the Pod
// podName: Name of the Pod
// interval: Interval between checks
// timeout: Timeout for waiting for the pod to be ready
func WaitForPodReady(ctx context.Context, clientset kubernetes.Interface, namespace, podName string, interval, timeout time.Duration) error {
	return wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, err
		}
		return IsPodReady(pod), nil
	})
}

// Pull (with interval and timeout) a Pod resource until it is fully terminated,
// i.e. until it no longer exists in the cluster.
// clientset: Kubernetes clientset
// namespace: Namespace of the Pod
// podName: Name of the Pod
// interval: Interval between checks
// timeout: Timeout for waiting for the pod to be terminated
func WaitForPodTerminated(ctx context.Context, clientset kubernetes.Interface, namespace, podName string, interval, timeout time.Duration) error {
	return wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		_, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, err
		}
		return false, nil
	})
}

// Pull (with interval and timeout) a Pod resource until it's Ready trough the WaitForPodReady Func.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
// ordinal: Ordinal of the pod to wait for readiness
// interval: Interval between checks
// timeout: Timeout for waiting for the pod to be ready
func WaitForStatefulSetPodReady(ctx context.Context, clientset kubernetes.Interface, namespace, name string, ordinal int, interval, timeout time.Duration) error {
	log.Printf("Waiting %s/%s StatefulSet Pod Readiness", namespace, name)
	podName := fmt.Sprintf("%s-%d", name, ordinal)
	return WaitForPodReady(ctx, clientset, namespace, podName, interval, timeout)
}

// Pull (with interval and timeout) a StatefulSet pod until it is fully terminated trough the WaitForPodTerminated Func.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
// ordinal: Ordinal of the pod to wait for termination
// interval: Interval between checks
// timeout: Timeout for waiting for the pod to be terminated
func WaitForStatefulSetPodTerminated(ctx context.Context, clientset kubernetes.Interface, namespace, name string, ordinal int, interval, timeout time.Duration) error {
	log.Printf("Waiting %s/%s StatefulSet Pod Termination", namespace, name)
	podName := fmt.Sprintf("%s-%d", name, ordinal)
	return WaitForPodTerminated(ctx, clientset, namespace, podName, interval, timeout)
}

// Pull (with interval and timeout) a StatefulSet resource until the ReadyReplicas match the target.
// clientset: Kubernetes clientset
// namespace: Namespace of the StatefulSet
// name: Name of the StatefulSet
// target: Target number of ready replicas
// interval: Interval between checks
// timeout: Timeout for waiting for the StatefulSet to reach the target number of ready replicas
func WaitForStatefulSetReplicas(ctx context.Context, clientset kubernetes.Interface, namespace, name string, target int32, interval, timeout time.Duration) error {
	log.Printf("Waiting %s/%s StatefulSet ReplicaSet as %d", namespace, name, target)
	return wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		sts, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		return sts.Status.ReadyReplicas == target, nil
	})
}
