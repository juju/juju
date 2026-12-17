// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package trace

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.20.0"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/credentials"

	"github.com/juju/juju/core/logger"
	coretrace "github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/version"
)

// This file solely exists so that we do not tie ourselves to OTEL directly
// into Juju. This allows us to swap out the tracing implementation in the
// future if we need to. I've retooled a codebase from Jaeger to opentracing
// and this lesson was learned the hard way.

// Client manages connections to the collector, handles the
// transformation of data into wire format, and the transmission of that
// data to the collector.
type Client interface {
	// Start should establish connection(s) to endpoint(s). It is
	// called just once by the exporter, so the implementation
	// does not need to worry about idempotence and locking.
	Start(ctx context.Context) error

	// Stop should close the connections. The function is called
	// only once by the exporter, so the implementation does not
	// need to worry about idempotence, but it may be called
	// concurrently with UploadTraces, so proper
	// locking is required. The function serves as a
	// synchronization point - after the function returns, the
	// process of closing connections is assumed to be finished.
	Stop(ctx context.Context) error
}

// ClientSpan is directly equivalent to the opentelemetry Span interface, minus
// the embedded interface.
type ClientSpan interface {
	// End completes the Span. The Span is considered complete and ready to be
	// delivered through the rest of the telemetry pipeline after this method
	// is called. Therefore, updates to the Span are not allowed after this
	// method has been called.
	End(options ...trace.SpanEndOption)

	// AddEvent adds an event with the provided name and options.
	AddEvent(name string, options ...trace.EventOption)

	// IsRecording returns the recording state of the Span. It will return
	// true if the Span is active and events can be recorded.
	IsRecording() bool

	// RecordError will record err as an exception span event for this span. An
	// additional call to SetStatus is required if the Status of the Span should
	// be set to Error, as this method does not change the Span status. If this
	// span is not being recorded or err is nil then this method does nothing.
	RecordError(err error, options ...trace.EventOption)

	// SpanContext returns the SpanContext of the Span. The returned SpanContext
	// is usable even after the End method has been called for the Span.
	SpanContext() trace.SpanContext

	// SetStatus sets the status of the Span in the form of a code and a
	// description, provided the status hasn't already been set to a higher
	// value before (OK > Error > Unset). The description is only included in a
	// status when the code is for an error.
	SetStatus(code codes.Code, description string)

	// SetName sets the Span name.
	SetName(name string)

	// SetAttributes sets kv as attributes of the Span. If a key from kv
	// already exists for an attribute of the Span it will be overwritten with
	// the value contained in kv.
	SetAttributes(kv ...attribute.KeyValue)

	// TracerProvider returns a TracerProvider that can be used to generate
	// additional Spans on the same telemetry pipeline as the current Span.
	TracerProvider() trace.TracerProvider
}

// Tracer is the creator of Spans.
type ClientTracer interface {
	// Start creates a span and a context.Context containing the newly-created span.
	//
	// If the context.Context provided in `ctx` contains a Span then the newly-created
	// Span will be a child of that span, otherwise it will be a root span. This behavior
	// can be overridden by providing `WithNewRoot()` as a SpanOption, causing the
	// newly-created Span to be a root span even if `ctx` contains a Span.
	//
	// When creating a Span it is recommended to provide all known span attributes using
	// the `WithAttributes()` SpanOption as samplers will only have access to the
	// attributes provided when a Span is created.
	//
	// Any Span that is created MUST also be ended. This is the responsibility of the user.
	// Implementations of this API may leak memory or other resources if Spans are not ended.
	Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, ClientSpan)
}

// ClientTracerProvider is the interface for a tracer provider.
type ClientTracerProvider interface {
	ForceFlush(ctx context.Context) error
	Shutdown(ctx context.Context) error
}

// NewClient returns a new tracing client. When both a gRPC and HTTP
// endpoint are provided, the gRPC exporter is preferred as it is more
// efficient and has better support for streaming. When only an HTTP
// endpoint is provided, the OTLP HTTP exporter is used. At least one
// endpoint must be non-empty.
func NewClient(
	ctx context.Context,
	namespace coretrace.TaggedTracerNamespace,
	httpEndpoint, grpcEndpoint, caCertificate string, insecureSkipVerify bool,
	sampleRatio float64, tailSamplingThreshold time.Duration,
	logger logger.Logger,
) (Client, ClientTracerProvider, ClientTracer, error) {
	client, err := newOTLPClient(httpEndpoint, grpcEndpoint, caCertificate, insecureSkipVerify)
	if err != nil {
		return nil, nil, nil, errors.Trace(err)
	}
	exporter, err := otlptrace.New(ctx, client)
	if err != nil {
		return nil, nil, nil, errors.Trace(err)
	}

	bsp := sdktrace.NewBatchSpanProcessor(exporter,
		sdktrace.WithMaxExportBatchSize(512),
		sdktrace.WithMaxQueueSize(2048),
	)

	tp := newTracerProvider(namespace, sampleRatio, &tailSamplingProcessor{
		bsp:       bsp,
		logger:    logger,
		threshold: tailSamplingThreshold,
	})
	return client, tp, clientTracerShim{tracer: tp.Tracer(namespace.String())}, nil
}

func newTracerProvider(namespace coretrace.TaggedTracerNamespace, sampleRatio float64, processor sdktrace.SpanProcessor) *sdktrace.TracerProvider {
	return sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(sampleRatio))),
		sdktrace.WithSpanProcessor(processor),
		sdktrace.WithResource(newResource(namespace)),
	)
}

// newOTLPClient creates an OTLP trace client using the protocol that matches
// the endpoint. Endpoints with an http:// or https:// scheme use the HTTP
// exporter; everything else (host:port, grpc://, etc.) uses the gRPC
// exporter.
func newOTLPClient(httpEndpoint, grpcEndpoint, caCertificate string, insecureSkipVerify bool) (otlptrace.Client, error) {
	// We always prefer grpc endpoint if both are provided, as it is more
	// efficient and has better support for streaming.
	switch {
	case grpcEndpoint != "":
		return newGRPCClient(grpcEndpoint, caCertificate, insecureSkipVerify)
	case httpEndpoint != "":
		return newHTTPClient(httpEndpoint, caCertificate, insecureSkipVerify)
	default:
		return nil, errors.NotValidf("no valid endpoint provided")
	}
}

// newHTTPClient creates an OTLP HTTP trace client.
func newHTTPClient(endpoint, caCertificate string, insecureSkipVerify bool) (otlptrace.Client, error) {
	var options []otlptracehttp.Option
	if isHTTPEndpoint(endpoint) {
		options = append(options, otlptracehttp.WithEndpointURL(endpoint))
	} else {
		options = append(options, otlptracehttp.WithEndpoint(endpoint))
	}

	if caCertificate != "" {
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM([]byte(caCertificate)) {
			return nil, errors.New("failed to append trace CA cert to pool")
		}
		options = append(options, otlptracehttp.WithTLSClientConfig(&tls.Config{
			RootCAs:            caCertPool,
			InsecureSkipVerify: insecureSkipVerify,
		}))
	}
	return otlptracehttp.NewClient(options...), nil
}

// newGRPCClient creates an OTLP gRPC trace client.
func newGRPCClient(endpoint, caCertificate string, insecureSkipVerify bool) (otlptrace.Client, error) {
	options := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithCompressor("gzip"),
	}
	if caCertificate != "" {
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM([]byte(caCertificate)) {
			return nil, errors.New("failed to append trace CA cert to pool")
		}
		options = append(options, otlptracegrpc.WithTLSCredentials(
			credentials.NewTLS(&tls.Config{
				RootCAs:            caCertPool,
				InsecureSkipVerify: insecureSkipVerify,
			}),
		))
	}
	return otlptracegrpc.NewClient(options...), nil
}

// isHTTPEndpoint reports whether the endpoint uses an HTTP or HTTPS scheme.
func isHTTPEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// clientTracerShim exists to mask out the embedded interface within the
// trace.Span
type clientTracerShim struct {
	tracer trace.Tracer
}

// Start creates a span and a context.Context containing the newly-created span.
//
// If the context.Context provided in `ctx` contains a Span then the newly-created
// Span will be a child of that span, otherwise it will be a root span. This behavior
// can be overridden by providing `WithNewRoot()` as a SpanOption, causing the
// newly-created Span to be a root span even if `ctx` contains a Span.
//
// When creating a Span it is recommended to provide all known span attributes using
// the `WithAttributes()` SpanOption as samplers will only have access to the
// attributes provided when a Span is created.
//
// Any Span that is created MUST also be ended. This is the responsibility of the user.
// Implementations of this API may leak memory or other resources if Spans are not ended.
func (s clientTracerShim) Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, ClientSpan) {
	return s.tracer.Start(ctx, spanName, opts...)
}

func newResource(namespace coretrace.TaggedTracerNamespace) *resource.Resource {
	instanceID := namespace.Namespace
	attrs := []attribute.KeyValue{
		semconv.ServiceName(fmt.Sprintf("juju-%s", namespace.Kind)),
		semconv.ServiceVersion(version.Current.String()),
		attribute.String("juju.namespace", namespace.Namespace),
	}
	if namespace.Tag != nil {
		instanceID += ":" + namespace.Tag.String()
		attrs = append(attrs, attribute.String("juju.agent.tag", namespace.Tag.String()))
	}
	if unit, ok := namespace.Tag.(names.UnitTag); ok {
		application, _, _ := strings.Cut(unit.Id(), "/")
		attrs = append(attrs,
			attribute.String("juju.model.uuid", namespace.Namespace),
			attribute.String("juju.application.name", application),
			attribute.String("juju.unit.name", unit.Id()),
		)
	}
	attrs = append(attrs, semconv.ServiceInstanceID(instanceID))
	return resource.NewWithAttributes(semconv.SchemaURL, attrs...)
}

type tailSamplingProcessor struct {
	bsp sdktrace.SpanProcessor

	logger logger.Logger

	threshold time.Duration
}

// OnStart is called when a span is started. It is called synchronously and
// should not block.
func (p *tailSamplingProcessor) OnStart(parent context.Context, s sdktrace.ReadWriteSpan) {
	p.bsp.OnStart(parent, s)
}

// OnEnd is called when span is finished. It is called synchronously and hence
// should not block.
func (p *tailSamplingProcessor) OnEnd(s sdktrace.ReadOnlySpan) {
	// Service graphs need both sides of a request, including fast requests.
	// Filtering these spans independently can discard one side of an edge.
	switch s.SpanKind() {
	case trace.SpanKindClient, trace.SpanKindServer,
		trace.SpanKindProducer, trace.SpanKindConsumer:
		p.bsp.OnEnd(s)
		return
	}

	// If the span has an error status, we want to export it regardless of the
	// sampling rate.
	if status := s.Status(); status.Code == codes.Error {
		p.bsp.OnEnd(s)
		return
	}

	// Span duration is the time it took for the span to complete.
	spanDuration := s.EndTime().Sub(s.StartTime())
	if spanDuration >= p.threshold {
		p.bsp.OnEnd(s)
		return
	}

	// If the span duration is less than the threshold, we want to drop it.
	// This is to prevent the exporter from being overwhelmed with spans that
	// are not useful for debugging.

	if !p.logger.IsLevelEnabled(logger.TRACE) {
		return
	}

	p.logger.Tracef(context.Background(), "Dropping span %s due to duration %s less than threshold %s", s.SpanContext().SpanID().String(), spanDuration, p.threshold)
}

// Shutdown is called when the SDK shuts down. Any cleanup or release of
// resources held by the processor should be done in this call.
func (p *tailSamplingProcessor) Shutdown(ctx context.Context) error {
	return p.bsp.Shutdown(ctx)
}

// ForceFlush exports all ended spans to the configured Exporter that have not
// yet been exported.  It should only be called when absolutely necessary, such
// as when using a FaaS provider that may suspend the process after an
// invocation, but before the Processor can export the completed spans.
func (p *tailSamplingProcessor) ForceFlush(ctx context.Context) error {
	return p.bsp.ForceFlush(ctx)
}
