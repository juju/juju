// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package resources_test

import (
	"context"
	"encoding/json"
	"errors"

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
	"k8s.io/utils/ptr"

	"github.com/juju/juju/internal/provider/kubernetes/resources"
)

type workloadSpecOpts struct {
	labels               map[string]string
	annotations          map[string]string
	templateLabels       map[string]string
	templateAnnotations  map[string]string
	containers           []corev1.Container
	replicas             *int32
	revisionHistoryLimit *int32
	minReadySeconds      int32
}

type workloadSpecState struct {
	obj                  metav1.Object
	templateLabels       map[string]string
	templateAnnotations  map[string]string
	containers           []corev1.Container
	replicas             *int32
	revisionHistoryLimit *int32
	minReadySeconds      int32
}

type workloadTestAdapter struct {
	resourcePlural                    string
	name                              string
	namespace                         string
	hasReplicas                       bool
	onlySyncsStatefulSetMutableFields bool
	newResource                       func(client kubernetes.Interface, opts workloadSpecOpts) resources.Resource
	get                               func(ctx context.Context, client kubernetes.Interface) (workloadSpecState, error)
	mutateLive                        func(ctx context.Context, client kubernetes.Interface, fn func(obj metav1.Object, tpl *corev1.PodTemplateSpec)) error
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

				// Rolling back from Exec to HTTPGet must also clear Exec.
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					containers: initialContainers,
				}).Apply(ctx), jc.ErrorIsNil)

				got, err = adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Assert(got.containers, gc.HasLen, 1)
				ctr = got.containers[0]
				c.Check(ctr.LivenessProbe.Exec, gc.IsNil)
				c.Check(ctr.LivenessProbe.HTTPGet, gc.NotNil)
				c.Check(ctr.ReadinessProbe.Exec, gc.IsNil)
				c.Check(ctr.ReadinessProbe.HTTPGet, gc.NotNil)
				c.Check(ctr.StartupProbe.Exec, gc.IsNil)
				c.Check(ctr.StartupProbe.HTTPGet, gc.NotNil)
			},
		},
		{
			name: "preserve third-party labels, annotations, and sidecar container",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					labels:              map[string]string{"juju-app": "demo"},
					annotations:         map[string]string{"juju-ann": "v1"},
					templateLabels:      map[string]string{"juju-app": "demo"},
					templateAnnotations: map[string]string{"juju-tpl-ann": "v1"},
					containers: []corev1.Container{{
						Name:           "charm",
						Args:           []string{"run", "--http", ":38812", "--verbose"},
						LivenessProbe:  httpProbe("/v1/health?level=alive"),
						ReadinessProbe: httpProbe("/v1/health?level=ready"),
						StartupProbe:   httpProbe("/v1/health?level=alive"),
					}},
				}).Apply(ctx), jc.ErrorIsNil)

				// Simulate external mutations on the live workload object
				// (e.g. webhook-injected sidecar, kubectl rollout restart,
				// operator-added labels/annotations).
				err := adapter.mutateLive(ctx, client, func(obj metav1.Object, tpl *corev1.PodTemplateSpec) {
					labels := obj.GetLabels()
					if labels == nil {
						labels = map[string]string{}
					}
					labels["external-label"] = "keep"
					obj.SetLabels(labels)

					anns := obj.GetAnnotations()
					if anns == nil {
						anns = map[string]string{}
					}
					anns["external-ann"] = "keep"
					obj.SetAnnotations(anns)

					if tpl.Labels == nil {
						tpl.Labels = map[string]string{}
					}
					tpl.Labels["external-tpl-label"] = "keep"
					if tpl.Annotations == nil {
						tpl.Annotations = map[string]string{}
					}
					tpl.Annotations["kubectl.kubernetes.io/restartedAt"] = "2026-01-01T00:00:00Z"

					tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{
						Name:  "injected-sidecar",
						Image: "proxy:latest",
					})
				})
				c.Assert(err, jc.ErrorIsNil)

				// Apply a Juju update switching probes from HTTPGet to Exec
				// and removing --http from container args.
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					labels:              map[string]string{"juju-app": "demo"},
					annotations:         map[string]string{"juju-ann": "v2"},
					templateLabels:      map[string]string{"juju-app": "demo"},
					templateAnnotations: map[string]string{"juju-tpl-ann": "v2"},
					containers: []corev1.Container{{
						Name:           "charm",
						Args:           []string{"run", "--verbose"},
						LivenessProbe:  execProbe("alive"),
						ReadinessProbe: execProbe("ready"),
						StartupProbe:   execProbe("alive"),
					}},
				}).Apply(ctx), jc.ErrorIsNil)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)

				// Juju-managed fields updated while external metadata survived.
				c.Check(got.obj.GetLabels()["juju-app"], gc.Equals, "demo")
				c.Check(got.obj.GetLabels()["external-label"], gc.Equals, "keep")
				c.Check(got.obj.GetAnnotations()["juju-ann"], gc.Equals, "v2")
				c.Check(got.obj.GetAnnotations()["external-ann"], gc.Equals, "keep")
				c.Check(got.templateLabels["juju-app"], gc.Equals, "demo")
				c.Check(got.templateLabels["external-tpl-label"], gc.Equals, "keep")
				c.Check(got.templateAnnotations["juju-tpl-ann"], gc.Equals, "v2")
				c.Check(got.templateAnnotations["kubectl.kubernetes.io/restartedAt"], gc.Equals, "2026-01-01T00:00:00Z")

				// Both the updated Juju container and the injected sidecar
				// must be present.
				byName := make(map[string]corev1.Container, len(got.containers))
				for _, ctr := range got.containers {
					byName[ctr.Name] = ctr
				}
				c.Assert(byName, gc.HasLen, 2)

				charm, ok := byName["charm"]
				c.Assert(ok, jc.IsTrue)
				c.Check(charm.Args, gc.DeepEquals, []string{"run", "--verbose"})
				c.Check(charm.LivenessProbe.HTTPGet, gc.IsNil)
				c.Check(charm.LivenessProbe.Exec, gc.NotNil)
				c.Check(charm.ReadinessProbe.HTTPGet, gc.IsNil)
				c.Check(charm.ReadinessProbe.Exec, gc.NotNil)
				c.Check(charm.StartupProbe.HTTPGet, gc.IsNil)
				c.Check(charm.StartupProbe.Exec, gc.NotNil)

				sidecar, ok := byName["injected-sidecar"]
				c.Assert(ok, jc.IsTrue)
				c.Check(sidecar.Image, gc.Equals, "proxy:latest")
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
					replicas:    ptr.To(int32(3)),
				}).Apply(ctx), jc.ErrorIsNil)
				// Capture the patch bytes to verify "replicas" is omitted
				// when desired.Spec.Replicas is nil (avoiding clobbering
				// concurrent scale changes or claiming replicas ownership).
				var patchBytes []byte
				client.PrependReactor("patch", adapter.resourcePlural, func(action k8stesting.Action) (bool, runtime.Object, error) {
					patchBytes = action.(k8stesting.PatchAction).GetPatch()
					return false, nil, nil
				})

				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "new"},
				}).Apply(ctx), jc.ErrorIsNil)

				c.Assert(patchBytes, gc.Not(gc.HasLen), 0)
				var patchDoc map[string]any
				c.Assert(json.Unmarshal(patchBytes, &patchDoc), jc.ErrorIsNil)
				if spec, ok := patchDoc["spec"].(map[string]any); ok {
					_, hasReplicas := spec["replicas"]
					c.Check(hasReplicas, jc.IsFalse)
				}

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Assert(got.replicas, gc.NotNil)
				c.Check(*got.replicas, gc.Equals, int32(3))
			},
		},
		{
			name: "preserve omitted optional Spec fields and respect mutable update scope",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations:          map[string]string{"a": "old"},
					revisionHistoryLimit: ptr.To(int32(2)),
					minReadySeconds:      10,
				}).Apply(ctx), jc.ErrorIsNil)

				// Omitting optional Spec fields preserves existing values.
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations: map[string]string{"a": "mid"},
				}).Apply(ctx), jc.ErrorIsNil)

				got, err := adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Check(got.obj.GetAnnotations(), gc.DeepEquals, map[string]string{"a": "mid"})
				c.Assert(got.revisionHistoryLimit, gc.NotNil)
				c.Check(*got.revisionHistoryLimit, gc.Equals, int32(2))
				c.Check(got.minReadySeconds, gc.Equals, int32(10))

				// Explicitly setting Spec fields updates mutable fields while
				// StatefulSet keeps immutable RevisionHistoryLimit untouched.
				c.Assert(adapter.newResource(client, workloadSpecOpts{
					annotations:          map[string]string{"a": "new"},
					revisionHistoryLimit: ptr.To(int32(5)),
					minReadySeconds:      99,
				}).Apply(ctx), jc.ErrorIsNil)

				got, err = adapter.get(ctx, client)
				c.Assert(err, jc.ErrorIsNil)
				c.Check(got.obj.GetAnnotations(), gc.DeepEquals, map[string]string{"a": "new"})
				c.Assert(got.revisionHistoryLimit, gc.NotNil)
				expectedRevLimit := int32(5)
				if adapter.onlySyncsStatefulSetMutableFields {
					expectedRevLimit = 2
				}
				c.Check(*got.revisionHistoryLimit, gc.Equals, expectedRevLimit)
				c.Check(got.minReadySeconds, gc.Equals, int32(99))
			},
		},
		{
			name: "preserve underlying 409 details on conflict",
			run: func(c *gc.C, client *fake.Clientset) {
				ctx := context.TODO()
				res := adapter.newResource(client, workloadSpecOpts{})
				c.Assert(res.Apply(ctx), jc.ErrorIsNil)

				client.PrependReactor("patch", adapter.resourcePlural, func(action k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, k8serrors.NewConflict(
						appsv1.Resource(adapter.resourcePlural),
						adapter.name,
						errors.New("stale resourceVersion 42"),
					)
				})

				err := res.Apply(ctx)
				c.Assert(err, gc.ErrorMatches, `.*stale resourceVersion 42.*resource version conflict`)
			},
		},
	}

	for _, tc := range cases {
		c.Logf("%s: %s", adapter.resourcePlural, tc.name)
		tc.run(c, fake.NewSimpleClientset())
	}
}
