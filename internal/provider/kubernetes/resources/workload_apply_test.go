// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package resources_test

import (
	"context"

	jc "github.com/juju/testing/checkers"
	gc "gopkg.in/check.v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/pointer"

	"github.com/juju/juju/internal/provider/kubernetes/resources"
)

type workloadSpecOpts struct {
	annotations          map[string]string
	containers           []corev1.Container
	replicas             *int32
	revisionHistoryLimit *int32
	minReadySeconds      int32
}

type workloadSpecState struct {
	obj                  metav1.Object
	containers           []corev1.Container
	replicas             *int32
	revisionHistoryLimit *int32
	minReadySeconds      int32
}

type workloadTestAdapter struct {
	resourcePlural       string
	name                 string
	namespace            string
	hasReplicas          bool
	syncsMinReadySeconds bool
	newResource          func(client kubernetes.Interface, opts workloadSpecOpts) resources.Resource
	get                  func(ctx context.Context, client kubernetes.Interface) (workloadSpecState, error)
}

func assertWorkloadApplyBehaviors(c *gc.C, adapter workloadTestAdapter) {
	httpProbe := func(path string) *corev1.Probe {
		return &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: path,
					Port: intstr.FromInt(38812),
				},
			},
		}
	}
	execProbe := func(level string) *corev1.Probe {
		return &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				Exec: &corev1.ExecAction{
					Command: []string{"/charm/bin/pebble", "health", "--level", level},
				},
			},
		}
	}

	cases := []struct {
		name string
		run  func(c *gc.C, client *fake.Clientset)
	}{
		{
			name: "replace HTTPGet probes with Exec",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				initialContainers := []corev1.Container{{
					Name:           "charm",
					LivenessProbe:  httpProbe("/v1/health?level=alive"),
					ReadinessProbe: httpProbe("/v1/health?level=ready"),
					StartupProbe:   httpProbe("/v1/health?level=alive"),
				}}
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					containers: initialContainers,
				}).Apply(ctx), jc.ErrorIsNil)

				updatedContainers := []corev1.Container{{
					Name:           "charm",
					LivenessProbe:  execProbe("alive"),
					ReadinessProbe: execProbe("ready"),
					StartupProbe:   execProbe("alive"),
				}}
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					containers: updatedContainers,
				}).Apply(ctx), jc.ErrorIsNil)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Assert(got.containers, gc.HasLen, 1)
				ctr := got.containers[0]
				c.Check(ctr.LivenessProbe.HTTPGet, gc.IsNil)
				c.Check(ctr.LivenessProbe.Exec, gc.NotNil)
				c.Check(ctr.ReadinessProbe.HTTPGet, gc.IsNil)
				c.Check(ctr.ReadinessProbe.Exec, gc.NotNil)
				c.Check(ctr.StartupProbe.HTTPGet, gc.IsNil)
				c.Check(ctr.StartupProbe.Exec, gc.NotNil)
			},
		},
		{
			name: "recreate via Create when deleted between Get and Patch",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "old"},
				}).Apply(ctx), jc.ErrorIsNil)

				deleted := false
				client.PrependReactor("patch", adapter.resourcePlural, func(action k8stesting.Action) (bool, runtime.Object, error) {
					if !deleted {
						deleted = true
						_ = client.Tracker().Delete(
							appsv1.SchemeGroupVersion.WithResource(adapter.resourcePlural),
							adapter.namespace,
							adapter.name,
						)
					}
					return false, nil, nil
				})

				applier := resources.NewApplier()
				applier.Apply(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "new"},
				}))
				c.Assert(applier.Run(ctx, false), jc.ErrorIsNil)
				c.Check(deleted, jc.IsTrue)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Check(got.obj.GetAnnotations(), gc.DeepEquals, map[string]string{"a": "new"})
			},
		},
		{
			name: "propagate Create error after Patch NotFound",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				res := adapter.newResource(client, workloadSpecOpts{})
				c.Assert(res.Apply(ctx), jc.ErrorIsNil)

				client.PrependReactor("patch", adapter.resourcePlural, func(action k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, k8serrors.NewNotFound(appsv1.Resource(adapter.resourcePlural), adapter.name)
				})

				// Since the object still exists in the tracker, Create fails
				// with AlreadyExists.
				err := res.Apply(ctx)
				c.Assert(err, jc.Satisfies, k8serrors.IsAlreadyExists)
			},
		},
		{
			name: "preserve existing Replicas when desired Replicas is nil",
			run: func(c *gc.C, client *fake.Clientset) {
				if !adapter.hasReplicas {
					return
				}
				ctx := context.TODO()
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "old"},
					replicas:    pointer.Int32(3),
				}).Apply(ctx), jc.ErrorIsNil)
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "new"},
				}).Apply(ctx), jc.ErrorIsNil)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Assert(got.replicas, gc.NotNil)
				c.Check(*got.replicas, gc.Equals, int32(3))
			},
		},
		{
			name: "do not overwrite out-of-scope Spec fields on update",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations:          map[string]string{"a": "old"},
					revisionHistoryLimit: pointer.Int32(2),
					minReadySeconds:      10,
				}).Apply(ctx), jc.ErrorIsNil)

				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations:          map[string]string{"a": "new"},
					revisionHistoryLimit: pointer.Int32(5),
					minReadySeconds:      99,
				}).Apply(ctx), jc.ErrorIsNil)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Check(got.obj.GetAnnotations(), gc.DeepEquals, map[string]string{"a": "new"})
				c.Assert(got.revisionHistoryLimit, gc.NotNil)
				c.Check(*got.revisionHistoryLimit, gc.Equals, int32(2))

				expectedMinReady := int32(10)
				if adapter.syncsMinReadySeconds {
					expectedMinReady = 99
				}
				c.Check(got.minReadySeconds, gc.Equals, expectedMinReady)
			},
		},
	}

	for _, tc := range cases {
		c.Logf("%s: %s", adapter.resourcePlural, tc.name)
		tc.run(c, fake.NewSimpleClientset())
	}
}
