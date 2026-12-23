// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package proxy

import (
	"testing"

	"github.com/juju/errors"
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
	err := errors.New("connecting k8s proxy: etcdserver: leader changed")
	c.Check(isTransientProxyStartError(err), tc.IsTrue)
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorLeaderChangedWrapped(c *tc.C) {
	err := errors.Annotate(errors.New("etcdserver: leader changed"), "forwarding port")
	c.Check(isTransientProxyStartError(err), tc.IsTrue)
}

func (s *proxierInternalSuite) TestIsTransientProxyStartErrorOther(c *tc.C) {
	err := errors.New("dial tcp 127.0.0.1:1234: connect: connection refused")
	c.Check(isTransientProxyStartError(err), tc.IsFalse)
}
