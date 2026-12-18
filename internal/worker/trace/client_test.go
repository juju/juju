// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package trace

import (
	"context"
	"testing"
	"time"

	gomock "github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/juju/juju/core/logger"
	coretrace "github.com/juju/juju/core/trace"
)

type clientSuite struct {
	baseSuite

	bsp *MockSpanProcessor
}

func TestClientSuite(t *testing.T) {
	tc.Run(t, &clientSuite{})
}

func (s *clientSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)
	s.bsp = NewMockSpanProcessor(ctrl)
	return ctrl
}

// --- tailSamplingProcessor.OnEnd ---

func (s *clientSuite) TestOnEndExportsErrorSpans(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: time.Second,
	}

	// A span with an error status must always be exported, regardless of
	// duration.
	span := tracetest.SpanStub{
		Status:    sdktrace.Status{Code: codes.Error, Description: "boom"},
		StartTime: time.Now(),
		EndTime:   time.Now().Add(time.Millisecond),
	}.Snapshot()

	s.bsp.EXPECT().OnEnd(gomock.Any())

	proc.OnEnd(span)
}

func (s *clientSuite) TestOnEndExportsLongSpans(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: 100 * time.Millisecond,
	}

	start := time.Now()
	end := start.Add(200 * time.Millisecond)

	span := tracetest.SpanStub{
		Status:    sdktrace.Status{Code: codes.Ok},
		StartTime: start,
		EndTime:   end,
	}.Snapshot()

	s.bsp.EXPECT().OnEnd(gomock.Any())

	proc.OnEnd(span)
}

func (s *clientSuite) TestOnEndDropsShortSpans(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: time.Second,
	}

	start := time.Now()
	end := start.Add(10 * time.Millisecond)

	span := tracetest.SpanStub{
		Status:    sdktrace.Status{Code: codes.Ok},
		StartTime: start,
		EndTime:   end,
	}.Snapshot()

	// bsp.OnEnd must NOT be called for short, non-error spans.
	proc.OnEnd(span)
}

func (s *clientSuite) TestOnEndExportsServiceBoundarySpans(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: time.Second,
	}
	for _, kind := range []trace.SpanKind{
		trace.SpanKindClient, trace.SpanKindServer,
		trace.SpanKindProducer, trace.SpanKindConsumer,
	} {
		start := time.Now()
		span := tracetest.SpanStub{
			SpanKind:  kind,
			StartTime: start,
			EndTime:   start.Add(time.Microsecond),
		}.Snapshot()
		s.bsp.EXPECT().OnEnd(span)
		proc.OnEnd(span)
	}
}

// --- tailSamplingProcessor.Shutdown / ForceFlush ---

func (s *clientSuite) TestShutdownDelegates(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: time.Second,
	}

	ctx := context.Background()
	s.bsp.EXPECT().Shutdown(ctx).Return(nil)

	c.Check(proc.Shutdown(ctx), tc.ErrorIsNil)
}

func (s *clientSuite) TestForceFlushDelegates(c *tc.C) {
	defer s.setupMocks(c).Finish()

	proc := &tailSamplingProcessor{
		bsp:       s.bsp,
		logger:    s.logger,
		threshold: time.Second,
	}

	ctx := context.Background()
	s.bsp.EXPECT().ForceFlush(ctx).Return(nil)

	c.Check(proc.ForceFlush(ctx), tc.ErrorIsNil)
}

// --- tailSamplingProcessor integration test ---

func (s *clientSuite) TestTailSamplingProcessorIntegration(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Use an in-memory exporter to capture exported spans. Wrap it in
	// the tailSamplingProcessor so we can verify the drop/export logic
	// with real spans.
	exporter := tracetest.NewInMemoryExporter()
	bsp := sdktrace.NewBatchSpanProcessor(exporter,
		sdktrace.WithMaxExportBatchSize(1),
		sdktrace.WithMaxQueueSize(10),
	)

	threshold := 100 * time.Millisecond
	proc := &tailSamplingProcessor{
		bsp:       bsp,
		logger:    s.logger,
		threshold: threshold,
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(proc),
	)
	defer func() { _ = tp.Shutdown(context.Background()) }()

	tr := tp.Tracer("test")

	// 1. A short, non-error span should be dropped.
	_, span1 := tr.Start(context.Background(), "short-span")
	span1.End()
	c.Assert(tp.ForceFlush(context.Background()), tc.ErrorIsNil)
	c.Check(len(exporter.GetSpans()), tc.Equals, 0,
		tc.Commentf("short non-error span should have been dropped"))

	// 2. An error span should be exported regardless of duration.
	_, span2 := tr.Start(context.Background(), "error-span")
	span2.SetStatus(codes.Error, "boom")
	span2.End()
	c.Assert(tp.ForceFlush(context.Background()), tc.ErrorIsNil)
	spans := exporter.GetSpans()
	c.Assert(len(spans), tc.Equals, 1)
	c.Check(spans[0].Name, tc.Equals, "error-span")
	exporter.Reset()

	// 3. A long, non-error span should be exported.
	_, span3 := tr.Start(context.Background(), "long-span")
	time.Sleep(threshold + 50*time.Millisecond)
	span3.End()
	c.Assert(tp.ForceFlush(context.Background()), tc.ErrorIsNil)
	spans = exporter.GetSpans()
	c.Assert(len(spans), tc.Equals, 1)
	c.Check(spans[0].Name, tc.Equals, "long-span")
}

// --- newResource ---

func (s *clientSuite) TestNewResource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	res := newResource(coretrace.Namespace("agent", "controller").WithTagAndKind(
		names.NewMachineTag("0"), coretrace.KindController))
	c.Assert(res, tc.NotNil)

	attrs := make(map[string]string, res.Len())
	for iter := res.Iter(); iter.Next(); {
		kv := iter.Attribute()
		attrs[string(kv.Key)] = kv.Value.AsString()
	}
	c.Check(attrs["service.name"], tc.Equals, "juju-controller")
	c.Check(attrs["service.instance.id"], tc.Equals, "controller:machine-0")
	c.Check(attrs["service.version"], tc.Not(tc.Equals), "")
}

func (s *clientSuite) TestUnitResourceIdentity(c *tc.C) {
	for _, test := range []struct {
		worker, model, unit string
	}{
		{"uniter", "model-1", "mysql/0"},
		{"uniter", "model-1", "mysql/1"},
		{"uniter", "model-2", "mysql/0"},
		{"agentconfigupdater", "model-1", "mysql/0"},
	} {
		ns := coretrace.Namespace(test.worker, test.model).WithTagAndKind(
			names.NewUnitTag(test.unit), coretrace.KindUnit)
		res := newResource(ns)
		attrs := make(map[string]string, res.Len())
		for iter := res.Iter(); iter.Next(); {
			kv := iter.Attribute()
			attrs[string(kv.Key)] = kv.Value.AsString()
		}
		c.Check(attrs["service.name"], tc.Equals, "juju-unit")
		c.Check(attrs["service.instance.id"], tc.Equals, test.model+":"+ns.Tag.String())
		c.Check(attrs["juju.model.uuid"], tc.Equals, test.model)
		c.Check(attrs["juju.application.name"], tc.Equals, "mysql")
		c.Check(attrs["juju.unit.name"], tc.Equals, test.unit)
		c.Check(attrs["juju.agent.tag"], tc.Equals, ns.Tag.String())
	}
}

func (s *clientSuite) TestResourceWithoutTag(c *tc.C) {
	res := newResource(coretrace.Namespace("client", "model").WithTagAndKind(
		nil, coretrace.KindClient))
	value, ok := res.Set().Value("service.instance.id")
	c.Assert(ok, tc.IsTrue)
	c.Check(value.AsString(), tc.Equals, "model")
}

func (s *clientSuite) TestSamplerHonoursParent(c *tc.C) {
	traceID, err := trace.TraceIDFromHex("80f198ee56343ba864fe8b2a57d3eff7")
	c.Assert(err, tc.ErrorIsNil)
	spanID, err := trace.SpanIDFromHex("ff00000000000000")
	c.Assert(err, tc.ErrorIsNil)
	for _, test := range []struct {
		name     string
		ratio    float64
		parent   bool
		remote   bool
		sampled  bool
		expected bool
	}{
		{name: "sample root", ratio: 1, expected: true},
		{name: "drop root"},
		{name: "sample local parent", parent: true, sampled: true, expected: true},
		{name: "sample remote parent", parent: true, remote: true, sampled: true, expected: true},
		{name: "drop local parent", ratio: 1, parent: true},
		{name: "drop remote parent", ratio: 1, parent: true, remote: true},
	} {
		c.Logf("%s", test.name)
		ctx := c.Context()
		if test.parent {
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID:    traceID,
				SpanID:     spanID,
				TraceFlags: trace.TraceFlags(0).WithSampled(test.sampled),
				Remote:     test.remote,
			})
			ctx = trace.ContextWithSpanContext(ctx, parent)
		}
		exporter := tracetest.NewInMemoryExporter()
		tp := newTracerProvider(coretrace.TaggedTracerNamespace{}, test.ratio,
			sdktrace.NewSimpleSpanProcessor(exporter))
		_, span := tp.Tracer("test").Start(ctx, "request")
		c.Check(span.SpanContext().IsSampled(), tc.Equals, test.expected)
		span.End()
		c.Assert(tp.Shutdown(c.Context()), tc.ErrorIsNil)
	}
}

func (s *clientSuite) TestSpanKindsReachExporter(c *tc.C) {
	defer s.setupMocks(c).Finish()

	exporter := tracetest.NewInMemoryExporter()
	ns := coretrace.Namespace("uniter", "model").WithTagAndKind(
		names.NewUnitTag("mysql/0"), coretrace.KindUnit)
	tr := s.newSDKTracer(c, ns, 1, sdktrace.NewSimpleSpanProcessor(exporter))
	defer workertest.CleanKill(c, tr)

	for _, test := range []struct {
		kind     coretrace.SpanKind
		expected trace.SpanKind
	}{
		{coretrace.SpanKindInternal, trace.SpanKindInternal},
		{coretrace.SpanKindClient, trace.SpanKindClient},
		{coretrace.SpanKindServer, trace.SpanKindServer},
		{coretrace.SpanKindProducer, trace.SpanKindProducer},
		{coretrace.SpanKindConsumer, trace.SpanKindConsumer},
		{coretrace.SpanKind(-1), trace.SpanKindInternal},
	} {
		_, span := tr.Start(c.Context(), "request", coretrace.WithSpanKind(test.kind),
			coretrace.WithAttributes(coretrace.StringAttr("rpc.service", "Uniter")))
		span.End()
		spans := exporter.GetSpans()
		c.Assert(spans, tc.HasLen, 1)
		c.Check(spans[0].SpanKind, tc.Equals, test.expected)
		c.Check(spans[0].Attributes[0].Value.AsString(), tc.Equals, "Uniter")
		exporter.Reset()
	}
	_, span := tr.Start(c.Context(), "internal")
	span.End()
	c.Check(exporter.GetSpans()[0].SpanKind, tc.Equals, trace.SpanKindInternal)
}

func (s *clientSuite) TestServiceGraphRequestPair(c *tc.C) {
	defer s.setupMocks(c).Finish()

	exporter := tracetest.NewInMemoryExporter()
	processor := func() sdktrace.SpanProcessor {
		return &tailSamplingProcessor{
			bsp:       sdktrace.NewSimpleSpanProcessor(exporter),
			logger:    s.logger,
			threshold: time.Hour,
		}
	}
	client := s.newSDKTracer(c, coretrace.Namespace("uniter", "model").WithTagAndKind(
		names.NewUnitTag("mysql/0"), coretrace.KindUnit), 1, processor())
	defer workertest.CleanKill(c, client)
	// A zero root sampling ratio must still honour the sampled client parent.
	server := s.newSDKTracer(c, coretrace.Namespace("apiserver", "model").WithTagAndKind(
		names.NewMachineTag("0"), coretrace.KindController), 0, processor())
	defer workertest.CleanKill(c, server)

	ctx, clientSpan := client.Start(c.Context(), "Uniter.Request",
		coretrace.WithSpanKind(coretrace.SpanKindClient))
	_, internal := client.Start(ctx, "internal")
	internal.End()
	scope := clientSpan.Scope()
	remoteCtx := coretrace.WithTraceScope(c.Context(), scope.TraceID(), scope.SpanID(), scope.TraceFlags())
	_, serverSpan := server.Start(remoteCtx, "Uniter.Request",
		coretrace.WithSpanKind(coretrace.SpanKindServer))
	serverSpan.End()
	clientSpan.End()

	spans := exporter.GetSpans()
	c.Assert(spans, tc.HasLen, 2)
	c.Check(spans[0].SpanKind, tc.Equals, trace.SpanKindServer)
	c.Check(spans[1].SpanKind, tc.Equals, trace.SpanKindClient)
	c.Check(spans[0].SpanContext.TraceID(), tc.Equals, spans[1].SpanContext.TraceID())
	c.Check(spans[0].Parent.SpanID(), tc.Equals, spans[1].SpanContext.SpanID())
	c.Check(spans[0].Parent.IsRemote(), tc.IsTrue)
	for i, name := range []string{"juju-controller", "juju-unit"} {
		value, ok := spans[i].Resource.Set().Value("service.name")
		c.Assert(ok, tc.IsTrue)
		c.Check(value.AsString(), tc.Equals, name)
	}
}

func (s *clientSuite) newSDKTracer(c *tc.C, namespace coretrace.TaggedTracerNamespace, ratio float64, processor sdktrace.SpanProcessor) TrackedTracer {
	tp := newTracerProvider(namespace, ratio, processor)
	s.client.EXPECT().Stop(gomock.Any()).Return(nil)
	newClient := func(context.Context, coretrace.TaggedTracerNamespace, string, string, string, bool, float64, time.Duration, logger.Logger) (Client, ClientTracerProvider, ClientTracer, error) {
		return s.client, tp, clientTracerShim{tracer: tp.Tracer(namespace.String())}, nil
	}
	tr, err := NewTracerWorker(c.Context(), namespace, "", "localhost:4317", "", false, false,
		ratio, time.Hour, s.logger, newClient)
	c.Assert(err, tc.ErrorIsNil)
	return tr
}

// --- newOTLPClient protocol selection ---

func (s *clientSuite) TestNewOTLPClientPrefersGRPC(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// When both endpoints are provided, the gRPC client is used. We
	// can't assert the concrete type, but we verify no error and a
	// non-nil client.
	client, err := newOTLPClient("http://otel.example.com", "otel.example.com:4317", "", true)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(client, tc.NotNil)
}

func (s *clientSuite) TestNewOTLPClientHTTPOnly(c *tc.C) {
	defer s.setupMocks(c).Finish()

	client, err := newOTLPClient("http://otel.example.com", "", "", true)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(client, tc.NotNil)
}

func (s *clientSuite) TestNewOTLPClientGRPCOnly(c *tc.C) {
	defer s.setupMocks(c).Finish()

	client, err := newOTLPClient("", "otel.example.com:4317", "", true)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(client, tc.NotNil)
}

func (s *clientSuite) TestNewOTLPClientNoEndpoint(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := newOTLPClient("", "", "", true)
	c.Assert(err, tc.ErrorMatches, "no valid endpoint provided .*")
}
