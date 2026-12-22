// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/api/base"
	coretrace "github.com/juju/juju/core/trace"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc"
)

type apiTraceSuite struct {
	coretesting.BaseSuite
}

func TestAPITraceSuite(t *testing.T) {
	tc.Run(t, &apiTraceSuite{})
}

func (s *apiTraceSuite) TestAPICallServiceBoundary(c *tc.C) {
	for _, facadeCall := range []bool{false, true} {
		for _, callErr := range []error{nil, fmt.Errorf("request failed")} {
			c.Logf("facade call: %t, error: %v", facadeCall, callErr)
			var spans []*rpcTraceSpan
			tr := rpcTraceTracer{start: func(ctx context.Context, name string, opts ...coretrace.Option) (context.Context, coretrace.Span) {
				options := coretrace.NewTracerOptions()
				for _, opt := range opts {
					opt(options)
				}
				c.Check(name, tc.Equals, "Uniter.Request")
				span := &rpcTraceSpan{scope: rpcTraceScope{
					spanID: fmt.Sprintf("%016x", len(spans)+1),
				}, kind: options.SpanKind()}
				spans = append(spans, span)
				return coretrace.WithSpan(ctx, span), span
			}}
			called := false
			conn := &conn{client: rpcTraceConnection{call: func(ctx context.Context, req rpc.Request, args, response any) error {
				called = true
				c.Check(req, tc.DeepEquals, rpc.Request{Type: "Uniter", Version: 1, Action: "Request"})
				traceID, spanID, flags := rpc.TracingFromContext(ctx)
				span := spans[len(spans)-1]
				c.Check(span.kind, tc.Equals, coretrace.SpanKindClient)
				c.Check(traceID, tc.Equals, span.scope.TraceID())
				c.Check(spanID, tc.Equals, span.scope.SpanID())
				c.Check(flags, tc.Equals, 1)
				c.Check(span.ended, tc.IsFalse)
				return callErr
			}}}
			ctx := coretrace.WithTracer(c.Context(), tr)
			// The transport must replace an earlier span's RPC context.
			ctx = rpc.WithTracing(ctx, "old-trace", "old-span", 0)
			var err error
			if facadeCall {
				caller := base.NewFacadeCallerForVersion(conn, "Uniter", 1)
				err = caller.FacadeCall(ctx, "Request", nil, nil)
				c.Assert(spans, tc.HasLen, 2)
				c.Check(spans[0].kind, tc.Equals, coretrace.SpanKindInternal)
			} else {
				err = conn.APICall(ctx, "Uniter", 1, "", "Request", nil, nil)
				c.Assert(spans, tc.HasLen, 1)
			}
			if callErr == nil {
				c.Assert(err, tc.ErrorIsNil)
			} else {
				c.Check(err, tc.ErrorIs, callErr)
			}
			c.Check(called, tc.IsTrue)
			for _, span := range spans {
				c.Check(span.ended, tc.IsTrue)
				c.Check(span.err, tc.Equals, err)
			}
		}
	}
}

func (s *apiTraceSuite) TestAPICallPreservesTraceContextWithoutTracer(c *tc.C) {
	conn := &conn{client: rpcTraceConnection{call: func(ctx context.Context, _ rpc.Request, _, _ any) error {
		traceID, spanID, flags := rpc.TracingFromContext(ctx)
		c.Check(traceID, tc.Equals, "existing-trace")
		c.Check(spanID, tc.Equals, "existing-span")
		c.Check(flags, tc.Equals, 1)
		return nil
	}}}
	ctx := rpc.WithTracing(c.Context(), "existing-trace", "existing-span", 1)
	c.Assert(conn.APICall(ctx, "Uniter", 1, "", "Request", nil, nil), tc.ErrorIsNil)
}

type rpcTraceConnection struct {
	rpcConnection
	call func(context.Context, rpc.Request, any, any) error
}

func (c rpcTraceConnection) Call(ctx context.Context, req rpc.Request, args, response any) error {
	return c.call(ctx, req, args, response)
}

type rpcTraceTracer struct {
	coretrace.NoopTracer
	start func(context.Context, string, ...coretrace.Option) (context.Context, coretrace.Span)
}

func (t rpcTraceTracer) Start(ctx context.Context, name string, opts ...coretrace.Option) (context.Context, coretrace.Span) {
	return t.start(ctx, name, opts...)
}

type rpcTraceSpan struct {
	coretrace.NoopSpan
	scope rpcTraceScope
	kind  coretrace.SpanKind
	err   error
	ended bool
}

func (s *rpcTraceSpan) Scope() coretrace.Scope {
	return s.scope
}

func (s *rpcTraceSpan) RecordError(err error, _ ...coretrace.Attribute) {
	s.err = err
}

func (s *rpcTraceSpan) End(_ ...coretrace.Attribute) {
	s.ended = true
}

type rpcTraceScope struct {
	coretrace.NoopScope
	spanID string
}

func (s rpcTraceScope) TraceID() string {
	return "80f198ee56343ba864fe8b2a57d3eff7"
}

func (s rpcTraceScope) SpanID() string {
	return s.spanID
}

func (s rpcTraceScope) TraceFlags() int {
	return 1
}

func (s rpcTraceScope) IsSampled() bool {
	return true
}
