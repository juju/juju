// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package trace manages OpenTelemetry tracing for Juju agents.
//
// A trace describes an operation as a tree of spans -- named, timed operations
// linked by trace and parent span IDs. Juju workers use namespaced tracers
// through the core tracing API; this package adapts that API to OpenTelemetry,
// manages tracer lifecycles, attaches agent resource identity, applies sampling
// and exports spans over OTLP.
//
// See github.com/juju/juju/core/trace for the tracing API and context helpers,
// github.com/juju/juju/domain/tracing for controller-wide tracing settings,
// and github.com/juju/juju/internal/worker/traceconfigupdater for propagating
// those settings to agents. The sections below describe runtime configuration,
// service identity, sampling and service-graph integration.
//
// # Runtime configuration and tracer lifecycle
//
// [TracerGetter] supplies tracers for worker and namespace combinations. A
// namespace scopes telemetry to a controller or model, while the agent tag and
// kind identify the source of the telemetry. [TrackedTracer] combines the core
// tracing interface with a worker lifecycle.
//
// Runtime configuration controls whether tracing is enabled, the HTTP and gRPC
// collector endpoints, TLS settings, sampling and error stack traces. The trace
// worker watches for configuration changes and reloads its tracer workers.
// Retained tracer handles resolve the current configuration, including changes
// between enabled and disabled tracing. Disabled tracing uses no-op tracers.
// Tracer workers attempt to flush queued spans and close exporters on shutdown.
//
// # Service and instance identity
//
// OpenTelemetry resource attributes distinguish logical services from their
// instances. The service.name attribute is derived from the source kind and
// shared by instances of that service. Examples include juju-unit and
// juju-controller. The service.instance.id attribute combines the namespace
// and agent tag:
//
//	service.name        = juju-unit
//	service.instance.id = <model-uuid>:unit-mysql-0
//
// Another unit in the same model has the same service.name and a distinct
// service.instance.id, such as <model-uuid>:unit-mysql-1. The worker name is
// excluded so workers using the same agent and namespace share instance
// identity.
// When an agent tag is unavailable, the instance ID uses the namespace alone.
//
// Resources also carry service.version and juju.namespace, plus juju.agent.tag
// when a tag is available. Unit resources include juju.model.uuid,
// juju.application.name and juju.unit.name for filtering and correlation.
//
// # Spans and service boundaries
//
// Internal operations use INTERNAL spans by default. Outgoing and incoming
// requests use CLIENT and SERVER spans respectively; messaging boundaries use
// PRODUCER and CONSUMER spans. Span kinds describe service boundaries
// separately from the source kind used to name the service.
//
// Juju's API transport emits CLIENT spans for facade and direct API calls, and
// the API server emits SERVER spans. RPC trace context connects the server span
// to the outgoing client span. Facade operations and other in-process work
// remain INTERNAL spans. The resulting trace can contain:
//
//	juju-unit                         juju-controller
//	INTERNAL operation
//	  CLIENT RPC request -----------> SERVER RPC request
//	                                    INTERNAL service operation
//	                                      INTERNAL database operation
//
// These parent-child relationships let a service-graph processor identify the
// juju-unit -> juju-controller edge while retaining internal spans as trace
// details.
//
// # Sampling and partial traces
//
// Root spans use the configured trace-ID sampling ratio. Child spans honour the
// parent's sampling decision, including parents propagated across RPC
// connections. Sampling determines which spans are recorded before export.
//
// A separate duration filter applies to recorded spans. Sampled spans marking
// service boundaries and spans with an error status bypass this filter. Other
// spans are exported only when their duration reaches the configured threshold.
// Preserving both sides of a request lets fast RPCs contribute service-graph
// edges.
//
// Duration filtering can omit internal parents or root spans, leaving a partial
// trace even when the client/server pair is present. A root span that is still
// running has also not yet been exported. Tempo may display
// "<root span not yet received>" when the root span is absent.
//
// For initial end-to-end verification, use sample_ratio = 1.0 and
// tail_sampling_threshold = "0s" in the workload tracing configuration. Metrics
// generated from sampled traces describe sampled traffic. Measuring all traffic
// requires generating metrics before collector-side sampling or applying an
// appropriate supported sampling correction.
//
// # Tempo and Grafana service graphs
//
// Service graphs require a metrics pipeline in addition to trace storage:
//
//	Juju OTLP spans -> Tempo metrics-generator -> Prometheus or Mimir
//	                                             -> Grafana service graph
//
// Enable Tempo's service-graphs processor to generate request counters and
// latency histograms. Enable span-metrics for the accompanying request, error
// and duration (RED) table. Configure metrics-generator remote write to a
// Prometheus-compatible backend; a standalone Prometheus receiver must accept
// remote-write requests. Grafana Alloy's servicegraph connector can generate
// these metrics instead. All spans of a trace must reach the same servicegraph
// processor instance so it can pair requests reliably.
//
// Link Grafana's Tempo data source to the metrics data source. The following
// provisioning settings link a data source with UID prometheus and also enable
// the separate node graph of spans within an individual trace:
//
//	jsonData:
//	  serviceMap:
//	    datasourceUid: prometheus
//	  nodeGraph:
//	    enabled: true
//
// Grafana's standard service graph groups instances by service.name. A graph
// showing individual units requires a custom Node graph panel, instance
// dimensions in the generated metrics and queries that construct instance-level
// nodes and edges. Standard service-graph node statistics describe incoming
// requests; a client-only node can have an outgoing edge without node
// statistics.
//
// To verify the pipeline, make an RPC request from a traced unit agent. Check
// traces_service_graph_request_total with client="juju-unit" and
// server="juju-controller" in the metrics backend. In Grafana Explore, select
// Tempo and run a Service Graph query. For deployment configuration details,
// see:
//
// https://grafana.com/docs/tempo/latest/metrics-from-traces/service_graphs/
package trace
