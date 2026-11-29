// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package introspection_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/flightrecorder"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/worker/introspection"
	"github.com/juju/juju/juju/sockets"
)

type suite struct {
	testhelpers.IsolationSuite
}

func TestSuite(t *testing.T) {
	tc.Run(t, &suite{})
}

func (s *suite) TestConfigValidation(c *tc.C) {
	socketName := path.Join(c.MkDir(), "introspection-test.socket")
	_, err := introspection.NewWorker(introspection.Config{})
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	_, err = introspection.NewWorker(introspection.Config{
		SocketName: socketName,
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	_, err = introspection.NewWorker(introspection.Config{
		SocketName:         socketName,
		PrometheusGatherer: newPrometheusGatherer(),
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	w, err := introspection.NewWorker(introspection.Config{
		SocketName:         socketName,
		PrometheusGatherer: newPrometheusGatherer(),
		FlightRecorder:     flightRecorder{},
	})
	c.Assert(err, tc.ErrorIsNil)

	defer workertest.CleanKill(c, w)
}

func (s *suite) TestStartStop(c *tc.C) {
	if runtime.GOOS != "linux" {
		c.Skip("introspection worker not supported on non-linux")
	}

	socketName := path.Join(c.MkDir(), "introspection-test.socket")
	w, err := introspection.NewWorker(introspection.Config{
		SocketName:         socketName,
		PrometheusGatherer: prometheus.NewRegistry(),
		FlightRecorder:     flightRecorder{},
	})
	c.Assert(err, tc.ErrorIsNil)
	_ = workertest.CheckKill(c, w)
}

type introspectionSuite struct {
	testhelpers.IsolationSuite

	name           string
	worker         worker.Worker
	depEngine      introspection.DependencyEngine
	gatherer       prometheus.Gatherer
	flightRecorder flightrecorder.FlightRecorder
}

func TestIntrospectionSuite(t *testing.T) {
	tc.Run(t, &introspectionSuite{})
}

func (s *introspectionSuite) SetUpTest(c *tc.C) {
	if runtime.GOOS != "linux" {
		c.Skip("introspection worker not supported on non-linux")
	}
	s.IsolationSuite.SetUpTest(c)
	s.depEngine = nil
	s.worker = nil
	s.gatherer = newPrometheusGatherer()
	s.flightRecorder = flightRecorder{}
	s.startWorker(c)
}

func (s *introspectionSuite) startWorker(c *tc.C) {
	s.name = path.Join(c.MkDir(), fmt.Sprintf("introspection-test-%d.socket", os.Getpid()))
	w, err := introspection.NewWorker(introspection.Config{
		SocketName:         s.name,
		DepEngine:          s.depEngine,
		PrometheusGatherer: s.gatherer,
		FlightRecorder:     s.flightRecorder,
	})
	c.Assert(err, tc.ErrorIsNil)
	s.worker = w
	s.AddCleanup(func(c *tc.C) {
		workertest.CleanKill(c, w)
	})
}

func (s *introspectionSuite) call(c *tc.C, path string) *http.Response {
	client := unixSocketHTTPClient(s.name)
	c.Assert(strings.HasPrefix(path, "/"), tc.IsTrue)
	targetURL, err := url.Parse("http://unix.socket" + path)
	c.Assert(err, tc.ErrorIsNil)

	resp, err := client.Get(targetURL.String())
	c.Assert(err, tc.ErrorIsNil)
	return resp
}

func (s *introspectionSuite) body(c *tc.C, r *http.Response) string {
	response, err := io.ReadAll(r.Body)
	c.Assert(err, tc.ErrorIsNil)
	return string(response)
}

func (s *introspectionSuite) assertBody(c *tc.C, response *http.Response, value string) {
	body := s.body(c, response)
	c.Assert(body, tc.Equals, value+"\n")
}

func (s *introspectionSuite) assertContains(c *tc.C, value, expected string) {
	c.Assert(strings.Contains(value, expected), tc.IsTrue,
		tc.Commentf("missing %q in %v", expected, value))
}

func (s *introspectionSuite) assertBodyContains(c *tc.C, response *http.Response, value string) {
	body := s.body(c, response)
	s.assertContains(c, body, value)
}

func (s *introspectionSuite) TestCmdLine(c *tc.C) {
	response := s.call(c, "/debug/pprof/cmdline")
	defer response.Body.Close()
	s.assertBodyContains(c, response, "/introspection.test")
}

func (s *introspectionSuite) TestGoroutineProfile(c *tc.C) {
	response := s.call(c, "/debug/pprof/goroutine?debug=1")
	defer response.Body.Close()
	body := s.body(c, response)
	c.Check(body, tc.Matches, `(?s)^goroutine profile: total \d+.*`)
}

func (s *introspectionSuite) TestTrace(c *tc.C) {
	response := s.call(c, "/debug/pprof/trace?seconds=1")
	defer response.Body.Close()
	c.Assert(response.Header.Get("Content-Type"), tc.Equals, "application/octet-stream")
}

func (s *introspectionSuite) TestMissingDepEngineReporter(c *tc.C) {
	response := s.call(c, "/depengine")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusNotFound)
	s.assertBody(c, response, "missing dependency engine reporter")
}

func (s *introspectionSuite) TestMissingMachineLock(c *tc.C) {
	response := s.call(c, "/machinelock")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusNotFound)
	s.assertBody(c, response, "missing machine lock reporter")
}

func (s *introspectionSuite) TestEngineReporter(c *tc.C) {
	// We need to make sure the existing worker is shut down
	// so we can connect to the socket.
	workertest.CleanKill(c, s.worker)
	s.depEngine = &depEngine{
		values: map[string]any{
			"working": true,
		},
	}
	s.startWorker(c)
	response := s.call(c, "/depengine")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusOK)
	// TODO: perhaps make the output of the dependency engine YAML parseable.
	// This could be done by having the first line start with a '#'.
	s.assertBody(c, response, `
Dependency Engine Report

working: true`[1:])
}

func (s *introspectionSuite) TestEngineReporterContextDeadline(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	ctxCh := make(chan context.Context, 1)
	s.depEngine = &depEngine{
		values: map[string]any{
			"working": true,
		},
		reportCtxCh: ctxCh,
	}
	s.startWorker(c)
	response := s.call(c, "/depengine")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusOK)

	var reportedCtx context.Context
	select {
	case reportedCtx = <-ctxCh:
	case <-c.Context().Done():
		c.Fatal("timed out waiting for Report to receive context")
	}

	deadline, ok := reportedCtx.Deadline()
	c.Assert(ok, tc.IsTrue)
	c.Check(time.Until(deadline) > 0, tc.IsTrue)
	c.Check(time.Until(deadline) <= introspection.ReportTimeout, tc.IsTrue)
}

func (s *introspectionSuite) TestEngineReporterTimeout(c *tc.C) {
	// We need to make sure the existing worker is shut down
	// so we can connect to the socket.
	workertest.CleanKill(c, s.worker)
	blocking := make(chan struct{})
	defer close(blocking)
	s.depEngine = &depEngine{block: blocking}
	s.startWorker(c)

	response := s.call(c, "/depengine?timeout=10ms")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusServiceUnavailable)
	s.assertBodyContains(c, response, "dependency engine report abandoned after 10ms")
}

func (s *introspectionSuite) TestEngineReporterTimeoutOverride(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	s.depEngine = &depEngine{
		values: map[string]any{
			"working": true,
		},
	}
	s.startWorker(c)

	response := s.call(c, "/depengine?timeout=1m")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusOK)
	s.assertBody(c, response, `
Dependency Engine Report

working: true`[1:])
}

func (s *introspectionSuite) TestEngineReporterInvalidTimeout(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	s.depEngine = &depEngine{}
	s.startWorker(c)

	for _, value := range []string{"soon", "0", "-5m", "5m1s", "1h"} {
		response := s.call(c, "/depengine?timeout="+value)
		c.Assert(response.StatusCode, tc.Equals, http.StatusBadRequest)
		s.assertBodyContains(c, response, fmt.Sprintf("invalid timeout %q", value))
		response.Body.Close()
	}
}

func (s *introspectionSuite) TestEngineReporterOneReportAtATime(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	blocking := make(chan struct{})
	reporting := make(chan struct{}, 1)
	s.depEngine = &depEngine{block: blocking, reporting: reporting}
	s.startWorker(c)

	// The first request is abandoned, but a worker ignoring the context leaves
	// its goroutine parked inside Report. Asking again while that is the case
	// must not start another one.
	first := s.call(c, "/depengine?timeout=10ms")
	defer first.Body.Close()
	c.Assert(first.StatusCode, tc.Equals, http.StatusServiceUnavailable)
	select {
	case <-reporting:
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out waiting for the report to start")
	}

	second := s.call(c, "/depengine")
	defer second.Body.Close()
	c.Assert(second.StatusCode, tc.Equals, http.StatusServiceUnavailable)
	s.assertBodyContains(c, second, "a report is already in progress")

	// Once the wedged worker returns, reports are accepted again. The slot is
	// given up by the abandoned goroutine, so it isn't free the instant the
	// worker unblocks.
	close(blocking)
	var third *http.Response
	for deadline := time.Now().Add(testhelpers.LongWait); ; {
		third = s.call(c, "/depengine")
		if third.StatusCode == http.StatusOK || time.Now().After(deadline) {
			break
		}
		third.Body.Close()
		time.Sleep(time.Millisecond)
	}
	defer third.Body.Close()
	c.Assert(third.StatusCode, tc.Equals, http.StatusOK)
}

func (s *introspectionSuite) TestPrometheusMetrics(c *tc.C) {
	response := s.call(c, "/metrics")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusOK)
	body := s.body(c, response)
	s.assertContains(c, body, "# HELP tau Tau")
	s.assertContains(c, body, "# TYPE tau counter")
	s.assertContains(c, body, "tau 6.283185")
}

type depEngine struct {
	values      map[string]any
	reportCtxCh chan context.Context
	// block, if set, is waited on before reporting, mimicking a worker with a
	// Report method that doesn't honour the context.
	block chan struct{}
	// reporting, if set, is signalled once Report has been entered.
	reporting chan struct{}
}

func (r *depEngine) Report(ctx context.Context) map[string]any {
	if r.reportCtxCh != nil {
		r.reportCtxCh <- ctx
	}
	if r.reporting != nil {
		select {
		case r.reporting <- struct{}{}:
		default:
		}
	}
	if r.block != nil {
		<-r.block
	}
	return r.values
}

func newPrometheusGatherer() prometheus.Gatherer {
	counter := prometheus.NewCounter(prometheus.CounterOpts{Name: "tau", Help: "Tau."})
	counter.Add(6.283185)
	r := prometheus.NewPedanticRegistry()
	r.MustRegister(counter)
	return r
}

func unixSocketHTTPClient(socketPath string) *http.Client {
	return &http.Client{
		Transport: unixSocketHTTPTransport(socketPath),
		Timeout:   15 * time.Second,
	}
}

func unixSocketHTTPTransport(socketPath string) *http.Transport {
	return &http.Transport{
		Dial: func(proto, addr string) (net.Conn, error) {
			return sockets.Dialer(sockets.Socket{
				Network: "unix",
				Address: socketPath,
			})
		},
	}
}

type flightRecorder struct {
	flightrecorder.FlightRecorder
}
