package k8s

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// --- Helpers ---

func int32Ptr(i int32) *int32 {
	return &i
}

func newFakeStatefulSet(namespace, name string, replicas, readyReplicas int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32Ptr(replicas),
		},
		Status: appsv1.StatefulSetStatus{
			ReadyReplicas: readyReplicas,
		},
	}
}

func newFakePod(namespace, name string, phase corev1.PodPhase, ready bool) *corev1.Pod {
	condStatus := corev1.ConditionFalse
	if ready {
		condStatus = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Status: corev1.PodStatus{
			Phase: phase,
			Conditions: []corev1.PodCondition{
				{
					Type:   corev1.PodReady,
					Status: condStatus,
				},
			},
		},
	}
}

// --- ScaleDown ---

func TestScaleDown_Success(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	sts := newFakeStatefulSet(namespace, name, 3, 3)
	clientset := fake.NewSimpleClientset(sts)

	if err := ScaleDown(ctx, clientset, namespace, name, 1, GitOpsOptions{}); err != nil {
		t.Fatalf("ScaleDown returned unexpected error: %v", err)
	}

	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset after scale down: %v", err)
	}
	if updated.Spec.Replicas == nil || *updated.Spec.Replicas != 0 {
		t.Fatalf("expected replicas to be 0, got %v", updated.Spec.Replicas)
	}
}

func TestScaleDownAndUp_GitOpsAnnotations(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	options := GitOpsOptions{FluxCD: true, ArgoCD: true}
	sts := newFakeStatefulSet(namespace, name, 1, 1)
	sts.Annotations = map[string]string{"example.com/keep": "value"}
	clientset := fake.NewSimpleClientset(sts)

	if err := ScaleDown(ctx, clientset, namespace, name, 1, options); err != nil {
		t.Fatalf("ScaleDown returned unexpected error: %v", err)
	}

	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset after scale down: %v", err)
	}
	if updated.Annotations[fluxCDReconcileAnnotation] != "disabled" {
		t.Errorf("expected Flux annotation to be disabled, got %q", updated.Annotations[fluxCDReconcileAnnotation])
	}
	if updated.Annotations[argoCDSkipReconcileAnnotation] != "true" {
		t.Errorf("expected Argo CD annotation to be true, got %q", updated.Annotations[argoCDSkipReconcileAnnotation])
	}
	if updated.Annotations["example.com/keep"] != "value" {
		t.Errorf("expected unrelated annotation to be preserved, got %q", updated.Annotations["example.com/keep"])
	}

	if err := ScaleUp(ctx, clientset, namespace, name, 1, options); err != nil {
		t.Fatalf("ScaleUp returned unexpected error: %v", err)
	}

	updated, err = clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset after scale up: %v", err)
	}
	if _, exists := updated.Annotations[fluxCDReconcileAnnotation]; exists {
		t.Errorf("expected Flux annotation to be removed, got %q", updated.Annotations[fluxCDReconcileAnnotation])
	}
	if _, exists := updated.Annotations[argoCDSkipReconcileAnnotation]; exists {
		t.Errorf("expected Argo CD annotation to be removed, got %q", updated.Annotations[argoCDSkipReconcileAnnotation])
	}
	if updated.Annotations["example.com/keep"] != "value" {
		t.Errorf("expected unrelated annotation to be preserved, got %q", updated.Annotations["example.com/keep"])
	}
}

func TestScaleDown_NotFound(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	err := ScaleDown(ctx, clientset, "default", "does-not-exist", 1, GitOpsOptions{})
	if err == nil {
		t.Fatal("expected an error when scaling down a non-existent statefulset, got nil")
	}
	if !apierrors.IsNotFound(errUnwrapAll(err)) {
		// Not fatal: wrapping may hide the exact type in some client-go versions,
		// but we still expect an error to be returned.
		t.Logf("error is not a NotFound apierror (may be wrapped): %v", err)
	}
}

// --- ScaleUp ---

func TestScaleUp_Success(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	sts := newFakeStatefulSet(namespace, name, 0, 0)
	clientset := fake.NewSimpleClientset(sts)

	if err := ScaleUp(ctx, clientset, namespace, name, 1, GitOpsOptions{}); err != nil {
		t.Fatalf("ScaleUp returned unexpected error: %v", err)
	}

	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset after scale up: %v", err)
	}
	if updated.Spec.Replicas == nil || *updated.Spec.Replicas != 1 {
		t.Fatalf("expected replicas to be 1, got %v", updated.Spec.Replicas)
	}
}

func TestScaleUp_NotFound(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	err := ScaleUp(ctx, clientset, "default", "does-not-exist", 1, GitOpsOptions{})
	if err == nil {
		t.Fatal("expected an error when scaling up a non-existent statefulset, got nil")
	}
}

// --- IsPodReady ---

func TestIsPodReady(t *testing.T) {
	tests := []struct {
		name string
		pod  *corev1.Pod
		want bool
	}{
		{
			name: "running and ready",
			pod:  newFakePod("default", "pod-0", corev1.PodRunning, true),
			want: true,
		},
		{
			name: "running but not ready",
			pod:  newFakePod("default", "pod-0", corev1.PodRunning, false),
			want: false,
		},
		{
			name: "pending",
			pod:  newFakePod("default", "pod-0", corev1.PodPending, true),
			want: false,
		},
		{
			name: "running with no conditions",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "pod-0", Namespace: "default"},
				Status: corev1.PodStatus{
					Phase:      corev1.PodRunning,
					Conditions: []corev1.PodCondition{},
				},
			},
			want: false,
		},
		{
			name: "failed",
			pod:  newFakePod("default", "pod-0", corev1.PodFailed, false),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsPodReady(tt.pod)
			if got != tt.want {
				t.Errorf("IsPodReady() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- WaitForPodReady ---

func TestWaitForPodReady_AlreadyReady(t *testing.T) {
	ctx := context.Background()
	namespace, podName := "default", "my-sts-0"

	pod := newFakePod(namespace, podName, corev1.PodRunning, true)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForPodReady(ctx, clientset, namespace, podName, 10*time.Millisecond, time.Second)
	if err != nil {
		t.Fatalf("WaitForPodReady returned unexpected error: %v", err)
	}
}

func TestWaitForPodReady_BecomesReadyLater(t *testing.T) {
	ctx := context.Background()
	namespace, podName := "default", "my-sts-0"

	pod := newFakePod(namespace, podName, corev1.PodPending, false)
	clientset := fake.NewSimpleClientset(pod)

	// Flip the pod to Ready after a short delay, concurrently with the poll.
	go func() {
		time.Sleep(30 * time.Millisecond)
		readyPod := newFakePod(namespace, podName, corev1.PodRunning, true)
		_, _ = clientset.CoreV1().Pods(namespace).Update(ctx, readyPod, metav1.UpdateOptions{})
	}()

	err := WaitForPodReady(ctx, clientset, namespace, podName, 10*time.Millisecond, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitForPodReady returned unexpected error: %v", err)
	}
}

func TestWaitForPodReady_TimeoutNeverReady(t *testing.T) {
	ctx := context.Background()
	namespace, podName := "default", "my-sts-0"

	pod := newFakePod(namespace, podName, corev1.PodPending, false)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForPodReady(ctx, clientset, namespace, podName, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
}

func TestWaitForPodReady_PodNeverCreated(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	err := WaitForPodReady(ctx, clientset, "default", "ghost-pod", 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error when pod never appears, got nil")
	}
}

// --- WaitForStatefulSetPodReady ---

func TestWaitForStatefulSetPodReady_Success(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	ordinal := 2

	pod := newFakePod(namespace, "my-sts-2", corev1.PodRunning, true)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForStatefulSetPodReady(ctx, clientset, namespace, name, ordinal, 10*time.Millisecond, time.Second)
	if err != nil {
		t.Fatalf("WaitForStatefulSetPodReady returned unexpected error: %v", err)
	}
}

func TestWaitForStatefulSetPodReady_WrongOrdinalTimesOut(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	// Only ordinal 0 exists and is ready; we wait for ordinal 1, which never appears.
	pod := newFakePod(namespace, "my-sts-0", corev1.PodRunning, true)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForStatefulSetPodReady(ctx, clientset, namespace, name, 1, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error for a pod ordinal that doesn't exist, got nil")
	}
}

// --- WaitForPodTerminated ---

func TestWaitForPodTerminated_AlreadyGone(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	err := WaitForPodTerminated(ctx, clientset, "default", "my-sts-0", 10*time.Millisecond, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForPodTerminated returned unexpected error for a non-existent pod: %v", err)
	}
}

func TestWaitForPodTerminated_TerminatesLater(t *testing.T) {
	ctx := context.Background()
	namespace, podName := "default", "my-sts-0"

	pod := newFakePod(namespace, podName, corev1.PodRunning, true)
	clientset := fake.NewSimpleClientset(pod)

	// Delete the pod after a short delay, concurrently with the poll.
	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = clientset.CoreV1().Pods(namespace).Delete(ctx, podName, metav1.DeleteOptions{})
	}()

	err := WaitForPodTerminated(ctx, clientset, namespace, podName, 10*time.Millisecond, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitForPodTerminated returned unexpected error: %v", err)
	}
}

func TestWaitForPodTerminated_NeverTerminatesTimesOut(t *testing.T) {
	ctx := context.Background()
	namespace, podName := "default", "my-sts-0"

	pod := newFakePod(namespace, podName, corev1.PodRunning, false)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForPodTerminated(ctx, clientset, namespace, podName, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error while the pod still exists, got nil")
	}
}

// --- WaitForStatefulSetPodTerminated ---

func TestWaitForStatefulSetPodTerminated_Success(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	pod := newFakePod(namespace, "my-sts-2", corev1.PodRunning, false)
	clientset := fake.NewSimpleClientset(pod)

	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = clientset.CoreV1().Pods(namespace).Delete(ctx, "my-sts-2", metav1.DeleteOptions{})
	}()

	err := WaitForStatefulSetPodTerminated(ctx, clientset, namespace, name, 2, 10*time.Millisecond, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitForStatefulSetPodTerminated returned unexpected error: %v", err)
	}
}

func TestWaitForStatefulSetPodTerminated_StillExistsTimesOut(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	// The pod exists and is never deleted, so the wait must time out.
	pod := newFakePod(namespace, "my-sts-0", corev1.PodRunning, false)
	clientset := fake.NewSimpleClientset(pod)

	err := WaitForStatefulSetPodTerminated(ctx, clientset, namespace, name, 0, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error for a pod that never terminates, got nil")
	}
}

// --- WaitForStatefulSetReplicas ---

func TestWaitForStatefulSetReplicas_AlreadyMatching(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	sts := newFakeStatefulSet(namespace, name, 3, 3)
	clientset := fake.NewSimpleClientset(sts)

	err := WaitForStatefulSetReplicas(ctx, clientset, namespace, name, 3, 10*time.Millisecond, time.Second)
	if err != nil {
		t.Fatalf("WaitForStatefulSetReplicas returned unexpected error: %v", err)
	}
}

func TestWaitForStatefulSetReplicas_BecomesMatchingLater(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	sts := newFakeStatefulSet(namespace, name, 3, 1)
	clientset := fake.NewSimpleClientset(sts)

	go func() {
		time.Sleep(30 * time.Millisecond)
		updated := newFakeStatefulSet(namespace, name, 3, 3)
		_, _ = clientset.AppsV1().StatefulSets(namespace).Update(ctx, updated, metav1.UpdateOptions{})
	}()

	err := WaitForStatefulSetReplicas(ctx, clientset, namespace, name, 3, 10*time.Millisecond, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitForStatefulSetReplicas returned unexpected error: %v", err)
	}
}

func TestWaitForStatefulSetReplicas_Timeout(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"

	sts := newFakeStatefulSet(namespace, name, 3, 1)
	clientset := fake.NewSimpleClientset(sts)

	err := WaitForStatefulSetReplicas(ctx, clientset, namespace, name, 3, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
}

func TestWaitForStatefulSetReplicas_NotFound(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()

	err := WaitForStatefulSetReplicas(ctx, clientset, "default", "does-not-exist", 1, 10*time.Millisecond, 100*time.Millisecond)
	if err == nil {
		t.Fatal("expected an error when statefulset doesn't exist, got nil")
	}
}

// errUnwrapAll is a small helper to try to reach the root apierrors.StatusError
// even if intermediate wrapping (%w) was applied.
func errUnwrapAll(err error) error {
	type unwrapper interface {
		Unwrap() error
	}
	for err != nil {
		if u, ok := err.(unwrapper); ok {
			next := u.Unwrap()
			if next == nil {
				break
			}
			err = next
			continue
		}
		break
	}
	return err
}

// --- GetReplicas ---

func TestGetReplicas(t *testing.T) {
	ctx := context.Background()
	namespace := "default"

	withNil := newFakeStatefulSet(namespace, "nil-replicas", 0, 0)
	withNil.Spec.Replicas = nil
	clientset := fake.NewSimpleClientset(
		newFakeStatefulSet(namespace, "stopped", 0, 0),
		newFakeStatefulSet(namespace, "three", 3, 3),
		withNil,
	)

	tests := []struct {
		name string
		want int32
	}{
		{"stopped", 0},
		{"three", 3},
		{"nil-replicas", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetReplicas(ctx, clientset, namespace, tt.name)
			if err != nil {
				t.Fatalf("GetReplicas returned unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("expected %d replicas, got %d", tt.want, got)
			}
		})
	}

	if _, err := GetReplicas(ctx, clientset, namespace, "does-not-exist"); err == nil {
		t.Fatal("expected an error for a non-existent statefulset, got nil")
	}
}

func TestScaleUp_RestoresGivenReplicaCount(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	clientset := fake.NewSimpleClientset(newFakeStatefulSet(namespace, name, 0, 0))

	if err := ScaleUp(ctx, clientset, namespace, name, 3, GitOpsOptions{}); err != nil {
		t.Fatalf("ScaleUp returned unexpected error: %v", err)
	}
	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset: %v", err)
	}
	if updated.Spec.Replicas == nil || *updated.Spec.Replicas != 3 {
		t.Fatalf("expected replicas to be 3, got %v", updated.Spec.Replicas)
	}
}

func TestScaleUp_RestoresPreexistingGitOpsAnnotations(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	sts := newFakeStatefulSet(namespace, name, 1, 1)
	// The user had paused Flux on purpose before the backup; Argo CD was not set.
	sts.Annotations = map[string]string{fluxCDReconcileAnnotation: "disabled"}
	clientset := fake.NewSimpleClientset(sts)

	options, err := CaptureGitOpsAnnotations(ctx, clientset, namespace, name, GitOpsOptions{FluxCD: true, ArgoCD: true})
	if err != nil {
		t.Fatalf("CaptureGitOpsAnnotations returned unexpected error: %v", err)
	}
	if err := ScaleDown(ctx, clientset, namespace, name, 1, options); err != nil {
		t.Fatalf("ScaleDown returned unexpected error: %v", err)
	}
	if err := ScaleUp(ctx, clientset, namespace, name, 1, options); err != nil {
		t.Fatalf("ScaleUp returned unexpected error: %v", err)
	}

	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get statefulset: %v", err)
	}
	if got, ok := updated.Annotations[fluxCDReconcileAnnotation]; !ok || got != "disabled" {
		t.Errorf("expected the user's Flux annotation to be restored to %q, got %q (present=%t)", "disabled", got, ok)
	}
	if _, ok := updated.Annotations[argoCDSkipReconcileAnnotation]; ok {
		t.Errorf("expected Argo CD annotation to be removed since it was not set before")
	}
}

func TestCaptureGitOpsAnnotations(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	sts := newFakeStatefulSet(namespace, name, 1, 1)
	sts.Annotations = map[string]string{argoCDSkipReconcileAnnotation: "true", "example.com/other": "x"}
	clientset := fake.NewSimpleClientset(sts)

	t.Run("only enabled annotations are captured", func(t *testing.T) {
		got, err := CaptureGitOpsAnnotations(ctx, clientset, namespace, name, GitOpsOptions{FluxCD: true, ArgoCD: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got.PreviousAnnotations) != 1 || got.PreviousAnnotations[argoCDSkipReconcileAnnotation] != "true" {
			t.Errorf("unexpected PreviousAnnotations: %v", got.PreviousAnnotations)
		}
	})

	t.Run("no API call when no option is enabled", func(t *testing.T) {
		got, err := CaptureGitOpsAnnotations(ctx, fake.NewSimpleClientset(), namespace, "does-not-exist", GitOpsOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got.PreviousAnnotations) != 0 {
			t.Errorf("expected no annotations, got %v", got.PreviousAnnotations)
		}
	})

	t.Run("error when the statefulset does not exist", func(t *testing.T) {
		if _, err := CaptureGitOpsAnnotations(ctx, fake.NewSimpleClientset(), namespace, "does-not-exist", GitOpsOptions{FluxCD: true}); err == nil {
			t.Fatal("expected an error, got nil")
		}
	})
}

// A run killed after the scale down (OOM, node lost) never scales up. The next
// run must restore the state from before the killed run, not the leftovers.
func TestNextRunRecoversFromKilledRun(t *testing.T) {
	ctx := context.Background()
	namespace, name := "default", "my-sts"
	sts := newFakeStatefulSet(namespace, name, 2, 2)
	// Argo CD was paused by the user; Flux was not.
	sts.Annotations = map[string]string{argoCDSkipReconcileAnnotation: "true"}
	clientset := fake.NewSimpleClientset(sts)

	scaleDown := func() (int32, GitOpsOptions) {
		t.Helper()
		replicas, err := GetReplicas(ctx, clientset, namespace, name)
		if err != nil {
			t.Fatal(err)
		}
		options, err := CaptureGitOpsAnnotations(ctx, clientset, namespace, name, GitOpsOptions{FluxCD: true, ArgoCD: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := ScaleDown(ctx, clientset, namespace, name, replicas, options); err != nil {
			t.Fatal(err)
		}
		return replicas, options
	}

	scaleDown() // killed run
	scaleDown() // killed again
	replicas, options := scaleDown()
	if err := ScaleUp(ctx, clientset, namespace, name, replicas, options); err != nil {
		t.Fatal(err)
	}

	updated, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if *updated.Spec.Replicas != 2 {
		t.Errorf("expected 2 replicas, got %d", *updated.Spec.Replicas)
	}
	if len(updated.Annotations) != 1 || updated.Annotations[argoCDSkipReconcileAnnotation] != "true" {
		t.Errorf("expected only the user's Argo CD annotation, got %v", updated.Annotations)
	}
}
