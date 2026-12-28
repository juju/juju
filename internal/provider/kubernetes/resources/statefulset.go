// Copyright 2020 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package resources

import (
	"context"
	"time"

	"github.com/juju/errors"
	appsv1 "k8s.io/api/apps/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	v1 "k8s.io/client-go/kubernetes/typed/apps/v1"

	"github.com/juju/juju/core/status"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
)

// StatefulSet extends the k8s statefulSet.
type StatefulSet struct {
	client v1.StatefulSetInterface
	appsv1.StatefulSet
}

// StatefulSetWithOrphanDelete is a wrapper around [StatefulSet] that overrides
// the [StatefulSet.Delete] method to use DeletePropagationOrphan.
type StatefulSetWithOrphanDelete struct {
	*StatefulSet
	interval time.Duration
}

// NewStatefulSet creates a new statefulset resource.
func NewStatefulSet(client v1.StatefulSetInterface, namespace string, name string, in *appsv1.StatefulSet) *StatefulSet {
	if in == nil {
		in = &appsv1.StatefulSet{}
	}
	in.SetName(name)
	in.SetNamespace(namespace)
	return &StatefulSet{client, *in}
}

// NewStatefulSetWithOrphanDelete creates a new [StatefulSetWithOrphanDelete]
// resource.
func NewStatefulSetWithOrphanDelete(ss *StatefulSet) *StatefulSetWithOrphanDelete {
	return &StatefulSetWithOrphanDelete{StatefulSet: ss,
		interval: 1 * time.Second}
}

// Clone returns a copy of the resource.
func (ss *StatefulSet) Clone() Resource {
	clone := *ss
	return &clone
}

// ID returns a comparable ID for the Resource.
func (ss *StatefulSet) ID() ID {
	return ID{"StatefulSet", ss.Name, ss.Namespace}
}

// Apply patches the resource change.
func (ss *StatefulSet) Apply(ctx context.Context) error {
	create := func() error {
		res, err := ss.client.Create(ctx, &ss.StatefulSet, metav1.CreateOptions{
			FieldManager: JujuFieldManager,
		})
		if err != nil {
			return errors.Trace(err)
		}
		ss.StatefulSet = *res
		return nil
	}

	existing, err := ss.client.Get(ctx, ss.Name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return create()
	}
	if err != nil {
		return errors.Trace(err)
	}

	// StatefulSet only allows updates to the following fields under ".Spec":
	// 'replicas', 'template', 'updateStrategy',
	// 'persistentVolumeClaimRetentionPolicy' and 'minReadySeconds'.
	// Sending modified as a one-way strategic merge patch preserves third-party
	// labels, annotations, volumes, and sidecar containers on the live object,
	// while encodeWorkloadPatch nulls unset probe handler fields (e.g. HTTPGet
	// -> Exec).
	modified := existing.DeepCopy()
	modified.SetAnnotations(ss.GetAnnotations())
	modified.Spec.Replicas = ss.Spec.Replicas
	modified.Spec.UpdateStrategy = ss.Spec.UpdateStrategy
	modified.Spec.PersistentVolumeClaimRetentionPolicy = ss.Spec.PersistentVolumeClaimRetentionPolicy
	modified.Spec.MinReadySeconds = ss.Spec.MinReadySeconds
	modified.Spec.Template = ss.Spec.Template

	data, err := encodeWorkloadPatch(modified)
	if err != nil {
		return errors.Trace(err)
	}
	res, err := ss.client.Patch(ctx, ss.Name, types.StrategicMergePatchType, data, metav1.PatchOptions{
		FieldManager: JujuFieldManager,
	})
	if k8serrors.IsNotFound(err) {
		return create()
	}
	if k8serrors.IsConflict(err) {
		return errors.Annotatef(errConflict, "statefulset %q: %v", ss.Name, err)
	}
	if err != nil {
		return errors.Trace(err)
	}
	ss.StatefulSet = *res
	return nil
}

// Get refreshes the resource.
func (ss *StatefulSet) Get(ctx context.Context) error {
	res, err := ss.client.Get(ctx, ss.Name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return errors.NewNotFound(err, "k8s")
	} else if err != nil {
		return errors.Trace(err)
	}
	ss.StatefulSet = *res
	return nil
}

// Delete removes the resource.
func (ss *StatefulSet) Delete(ctx context.Context) error {
	err := ss.client.Delete(ctx, ss.Name, metav1.DeleteOptions{
		PropagationPolicy: k8sconstants.DefaultPropagationPolicy(),
	})
	if k8serrors.IsNotFound(err) {
		return errors.NewNotFound(err, "k8s statefulset for deletion")
	}
	return errors.Trace(err)
}

// ComputeStatus returns a juju status for the resource.
func (ss *StatefulSet) ComputeStatus(ctx context.Context, now time.Time) (string, status.Status, time.Time, error) {
	if ss.DeletionTimestamp != nil {
		return "", status.Terminated, ss.DeletionTimestamp.Time, nil
	}
	if ss.Status.ReadyReplicas == ss.Status.Replicas {
		return "", status.Active, now, nil
	}
	return "", status.Waiting, now, nil
}

// Delete resmoves the resource using an orphan propagation policy.
func (s StatefulSetWithOrphanDelete) Delete(ctx context.Context) error {
	err := s.client.Delete(ctx, s.Name, metav1.DeleteOptions{
		PropagationPolicy: k8sconstants.DeletePropagationOrphan(),
	})
	if k8serrors.IsNotFound(err) {
		return errors.NewNotFound(err, "k8s statefulset for deletion")
	}
	// K8s doesn't delete the sts immediately. Block until it's deleted.
	err = wait.PollUntilContextCancel(ctx, s.interval, true,
		func(ctx context.Context) (done bool, err error) {
			logger.Debugf("waiting until sts %q is deleted", s.Name)
			getErr := s.Get(ctx)
			if errors.Is(getErr, errors.NotFound) {
				return true, nil
			}
			if getErr != nil {
				return false, getErr
			}
			return false, nil
		},
	)

	return errors.Trace(err)
}

// ListStatefulSets returns a list of statefulsets.
func ListStatefulSets(ctx context.Context, client v1.StatefulSetInterface, namespace string, opts metav1.ListOptions) ([]StatefulSet, error) {
	var items []StatefulSet
	for {
		res, err := client.List(ctx, opts)
		if err != nil {
			return nil, errors.Trace(err)
		}
		for _, item := range res.Items {
			items = append(items, *NewStatefulSet(client, namespace, item.Name, &item))
		}
		if res.Continue == "" {
			break
		}
		opts.Continue = res.Continue
	}
	return items, nil
}
