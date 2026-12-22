// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package apiserver

import (
	"context"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/trace"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc"
)

type requestTraceSuite struct {
	coretesting.BaseSuite
}

func TestRequestTraceSuite(t *testing.T) {
	tc.Run(t, &requestTraceSuite{})
}

func (s *requestTraceSuite) TestStartRequestTraceServerSpan(c *tc.C) {
	for _, req := range []rpc.Request{
		{Type: "Client", Action: "FullStatus"},
		{Type: "Client"},
		{Action: "FullStatus"},
		{},
	} {
		called := false
		tr := requestTraceTracer{start: func(ctx context.Context, name string, opts ...trace.Option) (context.Context, trace.Span) {
			called = true
			if req.Type != "" && req.Action != "" {
				c.Check(name, tc.Equals, "Client.FullStatus")
			} else {
				c.Check(name, tc.Equals, "apiserver.startRequestTrace")
			}
			options := trace.NewTracerOptions()
			for _, opt := range opts {
				opt(options)
			}
			c.Check(options.SpanKind(), tc.Equals, trace.SpanKindServer)
			attrs := make(map[string]string)
			for _, attr := range options.Attributes() {
				attrs[attr.Key()] = attr.Value()
			}
			c.Check(attrs["rpc.system"], tc.Equals, "juju")
			c.Check(attrs["rpc.service"], tc.Equals, req.Type)
			c.Check(attrs["rpc.method"], tc.Equals, req.Action)
			traceID, spanID, flags, ok := trace.ScopeFromContext(ctx)
			c.Check(ok, tc.IsTrue)
			c.Check(traceID, tc.Equals, "incoming-trace")
			c.Check(spanID, tc.Equals, "incoming-span")
			c.Check(flags, tc.Equals, 1)
			return ctx, trace.NoopSpan{}
		}}
		root := &apiRoot{tracer: tr}
		ctx := trace.WithTraceScope(c.Context(), "incoming-trace", "incoming-span", 1)
		_, span := root.StartTrace(ctx, req)
		span.End()
		c.Check(called, tc.IsTrue)
	}
}

type requestTraceTracer struct {
	trace.NoopTracer
	start func(context.Context, string, ...trace.Option) (context.Context, trace.Span)
}

func (t requestTraceTracer) Start(ctx context.Context, name string, opts ...trace.Option) (context.Context, trace.Span) {
	return t.start(ctx, name, opts...)
}
