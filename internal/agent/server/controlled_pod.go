package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/csaupgrade"
	"k8s.io/client-go/util/retry"
)

const podCreateManager = "paprika-pod-create"

// PodApplyPending reports a controlled Pod whose first submission was
// interrupted after the create but before Paprika established apply ownership.
func PodApplyPending(pod metav1.Object) bool {
	return slices.ContainsFunc(pod.GetManagedFields(), func(entry metav1.ManagedFieldsEntry) bool {
		return entry.Manager == podCreateManager && entry.Operation == metav1.ManagedFieldsOperationUpdate && entry.Subresource == ""
	})
}

func applyManifest(ctx context.Context, ri dynamic.ResourceInterface, obj *unstructured.Unstructured) error {
	if obj.GroupVersionKind() == corev1.SchemeGroupVersion.WithKind("Pod") {
		if owner := metav1.GetControllerOfNoCopy(obj); owner != nil {
			return applyControlledPod(ctx, ri, obj, owner)
		}
	}
	_, err := ri.Apply(ctx, obj.GetName(), obj, metav1.ApplyOptions{FieldManager: "paprika", Force: true})
	if err != nil {
		return fmt.Errorf("server-side apply: %w", err)
	}
	return nil
}

// Create on absence. On replay, bind the write to the identity and ownership
// observed in Kubernetes, including when a concurrent submission won creation.
func applyControlledPod(ctx context.Context, pods dynamic.ResourceInterface, desired *unstructured.Unstructured, owner *metav1.OwnerReference) error {
	if owner.UID == "" {
		return errors.New("controller owner reference requires a UID")
	}
	name := desired.GetName()
	uid := desired.GetUID()
	version := desired.GetResourceVersion()
	retryable := func(err error) bool { return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) }
	err := retry.OnError(retry.DefaultBackoff, retryable, func() error {
		live, err := pods.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) && uid == "" && version == "" {
			createCtx, span := otel.Tracer("paprika.agent").Start(ctx, "k8s.pod.create", trace.WithSpanKind(trace.SpanKindClient))
			live, err = pods.Create(createCtx, desired, metav1.CreateOptions{FieldManager: podCreateManager})
			endPodSpan(span, err)
		}
		if err != nil {
			return fmt.Errorf("get or create: %w", err)
		}
		if err = checkControlledPod(live, owner, uid, version); err != nil {
			return err
		}
		uid = live.GetUID()
		live, err = upgradePodFieldManager(ctx, pods, live)
		if err != nil {
			return err
		}
		patch := desired.DeepCopy()
		patch.SetUID(uid)
		patch.SetResourceVersion(live.GetResourceVersion())
		applyCtx, span := otel.Tracer("paprika.agent").Start(ctx, "k8s.pod.apply", trace.WithSpanKind(trace.SpanKindClient))
		_, err = pods.Apply(applyCtx, name, patch, metav1.ApplyOptions{FieldManager: "paprika", Force: true})
		endPodSpan(span, err)
		return podOperationError("patch", err)
	})
	return podOperationError("reconcile controlled pod", err)
}

// A POST records field ownership as Update. Migrate just our create manager
// so an omitted field (such as a scheduling gate) is removed on later apply.
// The client-go patch includes the resource version of the verified live Pod.
func upgradePodFieldManager(ctx context.Context, pods dynamic.ResourceInterface, live *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	patch, err := csaupgrade.UpgradeManagedFieldsPatch(live, sets.New(podCreateManager), "paprika")
	if err != nil {
		return nil, fmt.Errorf("prepare field ownership migration: %w", err)
	}
	if patch == nil {
		return live, nil
	}
	obj, err := pods.Patch(ctx, live.GetName(), types.JSONPatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return nil, fmt.Errorf("migrate create field ownership: %w", err)
	}
	return obj, nil
}

// endPodSpan ends a Kubernetes client span, marking it failed when the call returned an error.
func endPodSpan(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, "")
	}
	span.End()
}

func podOperationError(op string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func checkControlledPod(live *unstructured.Unstructured, owner *metav1.OwnerReference, uid types.UID, version string) error {
	if uid != "" && uid != live.GetUID() {
		return errors.New("pod UID changed")
	}
	if version != "" && version != live.GetResourceVersion() {
		return errors.New("pod resource version changed")
	}
	if !live.GetDeletionTimestamp().IsZero() {
		return errors.New("pod is terminating")
	}
	actual := metav1.GetControllerOfNoCopy(live)
	if !sameController(actual, owner) || live.GetLabels()[managedByLabelKey] != managedByLabelValue {
		return fmt.Errorf("existing pod is not managed by Paprika for %s/%s", owner.Kind, owner.Name)
	}
	return nil
}

func sameController(actual, desired *metav1.OwnerReference) bool {
	if actual == nil || actual.UID != desired.UID || actual.Name != desired.Name {
		return false
	}
	actualKind := schema.FromAPIVersionAndKind(actual.APIVersion, actual.Kind)
	desiredKind := schema.FromAPIVersionAndKind(desired.APIVersion, desired.Kind)
	return actualKind.GroupKind() == desiredKind.GroupKind()
}
