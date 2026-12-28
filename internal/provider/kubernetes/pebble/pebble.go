// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package pebble

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Probe constants
const (
	alivePath = "/v1/health?level=alive"
	readyPath = "/v1/health?level=ready"

	// HealthLevelAlive and HealthLevelReady are the levels passed to the
	// pebble health command for exec probes.
	HealthLevelAlive = "alive"
	HealthLevelReady = "ready"
)

// HealthHandler returns an exec probe handler that queries the Pebble daemon
// over its unix socket via the pebble CLI. This avoids binding a shared TCP
// port for health checks, which can collide between containers in a pod.
//
// The pebbleBinary argument must be the path to the pebble binary inside the
// container (e.g. "/charm/bin/pebble").
func HealthHandler(pebbleBinary, level string) corev1.ProbeHandler {
	return corev1.ProbeHandler{
		Exec: &corev1.ExecAction{
			Command: []string{pebbleBinary, "health", "--level", level},
		},
	}
}

// StartupHandler returns an HTTP probe handler that queries the Pebble
// daemon's health endpoint over the network.
func StartupHandler(port string) corev1.ProbeHandler {
	return corev1.ProbeHandler{
		HTTPGet: &corev1.HTTPGetAction{
			Path: alivePath,
			Port: intstr.Parse(port),
		},
	}
}

func LivenessHandler(port string) corev1.ProbeHandler {
	return corev1.ProbeHandler{
		HTTPGet: &corev1.HTTPGetAction{
			Path: alivePath,
			Port: intstr.Parse(port),
		},
	}
}

func ReadinessHandler(port string) corev1.ProbeHandler {
	return corev1.ProbeHandler{
		HTTPGet: &corev1.HTTPGetAction{
			Path: readyPath,
			Port: intstr.Parse(port),
		},
	}
}

// Reserved Pebble health check ports for each container.
// All ports from 38813 onwards are reserved for workload containers
// Additional ports should be allocated backwards
// e.g. 38812, 38811, 38810, ...
const (
	// for api-server container (jujud)
	ApiServerHealthCheckPort = "38811"

	// for charm container (containeragent)
	CharmHealthCheckPort = "38812"

	// Arbitrary, but PEBBLE -> P38813 -> Port 38813
	// workload containers start at this value and increment
	// see WorkloadHealthCheckPort function below
	workloadHealthCheckPortStart = 38813
)

// WorkloadHealthCheckPort returns the HTTP port to use for Pebble
// health checks on workload container i, where i = 0, 1, 2, ...
func WorkloadHealthCheckPort(i int) string {
	return fmt.Sprint(workloadHealthCheckPortStart + i)
}
