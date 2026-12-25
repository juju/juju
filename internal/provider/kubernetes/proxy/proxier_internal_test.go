// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package proxy

import (
	"net/url"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/retry"
	"github.com/juju/tc"
)

type proxierInternalSuite struct{}

func TestProxierInternalSuite(t *testing.T) {
	tc.Run(t, &proxierInternalSuite{})
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorNil(c *tc.C) {
	c.Check(isTransientProxyStartError(nil), tc.IsFalse)
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorLeaderChanged(c *tc.C) {
	err := errors.New("connecting k8s proxy: " + etcdserverLeaderChanged)
	c.Check(isTransientProxyStartError(err), tc.IsTrue)
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorLeaderChangedWrapped(c *tc.C) {
	err := errors.Annotate(errors.New(etcdserverLeaderChanged), "forwarding port")
	c.Check(isTransientProxyStartError(err), tc.IsTrue)
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorOther(c *tc.C) {
	err := errors.New("dial tcp 127.0.0.1:1234: connect: connection refused")
	c.Check(isTransientProxyStartError(err), tc.IsFalse)
}

func (s *proxierInternalSuite) TestUnwrapRetryErrorAttemptsExceeded(c *tc.C) {
	// retry.Call wraps the last attempt's error once Attempts is hit, so
	// classification must see the real *url.Error, not the wrapper, or the
	// proxy-connect-error classification in Start is silently skipped
	// whenever a transient error persists through every attempt.
	lastErr := &url.Error{Op: "dial", URL: "https://127.0.0.1", Err: errors.New(etcdserverLeaderChanged)}
	callErr := retry.Call(retry.CallArgs{
		Func:         func() error { return lastErr },
		IsFatalError: func(error) bool { return false },
		Attempts:     1,
		Delay:        time.Millisecond,
		Clock:        clock.WallClock,
	})
	c.Assert(retry.IsAttemptsExceeded(callErr), tc.IsTrue)

	c.Check(errors.Cause(unwrapRetryError(callErr)), tc.Equals, lastErr)
}

func (s *proxierInternalSuite) TestUnwrapRetryErrorFatal(c *tc.C) {
	// A fatal error is returned directly by retry.Call, with no wrapper to
	// unwrap.
	fatalErr := &url.Error{Op: "dial", URL: "https://127.0.0.1", Err: errors.New("connection refused")}
	callErr := retry.Call(retry.CallArgs{
		Func:         func() error { return fatalErr },
		IsFatalError: func(error) bool { return true },
		Attempts:     3,
		Delay:        time.Millisecond,
		Clock:        clock.WallClock,
	})
	c.Assert(retry.IsAttemptsExceeded(callErr), tc.IsFalse)

	c.Check(errors.Cause(unwrapRetryError(callErr)), tc.Equals, fatalErr)
}
