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
	// The query is sent as given, so malformed ones reach the server intact.
	urlPath, rawQuery, _ := strings.Cut(path, "?")
	resp, err := client.Do(&http.Request{
		Method: http.MethodGet,
		URL: &url.URL{
			Scheme:   "http",
			Host:     "unix.socket",
			Path:     urlPath,
			RawQuery: rawQuery,
		},
		Header: http.Header{},
	})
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
	ctxCh := make(chan context.Context, 1)
	s.depEngine = &depEngine{
		values: map[string]any{
			"working": true,
		},
		reportCtxCh: ctxCh,
	}
	s.startWorker(c)

	response := s.call(c, "/depengine?timeout=5s")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusOK)

	// A non-blocking report succeeds whether or not the override is honoured,
	// so check the deadline Report was given.
	reportedCtx := <-ctxCh
	deadline, ok := reportedCtx.Deadline()
	c.Assert(ok, tc.IsTrue)
	c.Check(time.Until(deadline) <= 5*time.Second, tc.IsTrue)
}

func (s *introspectionSuite) TestEngineReporterInvalidTimeout(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	s.depEngine = &depEngine{}
	s.startWorker(c)

	for _, test := range []struct {
		query string
		want  string
	}{
		{query: "timeout=soon", want: `invalid timeout "soon": time: invalid duration`},
		{query: "timeout=", want: `invalid timeout "": time: invalid duration`},
		{query: "timeout=0", want: `invalid timeout "0": must be positive`},
		{query: "timeout=-5m", want: `invalid timeout "-5m": must be positive`},
		{query: "timeout=1m1s", want: `invalid timeout "1m1s": must not exceed 1m0s`},
		{query: "timeout=1h", want: `invalid timeout "1h": must not exceed 1m0s`},
		{query: "timeout=1s&timeout=2s", want: "invalid timeout: given 2 times, want one"},
		{query: "timeout=%zz", want: `invalid query "timeout=%zz"`},
		{query: "timeout=10ms;x=1", want: `invalid query "timeout=10ms;x=1"`},
	} {
		c.Logf("query %q", test.query)
		func() {
			response := s.call(c, "/depengine?"+test.query)
			defer response.Body.Close()
			c.Check(response.StatusCode, tc.Equals, http.StatusBadRequest)
			s.assertBodyContains(c, response, test.want)
		}()
	}
}

func (s *introspectionSuite) TestEngineReporterPanic(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	s.depEngine = &depEngine{panicWith: "boom"}
	s.startWorker(c)

	// Report runs off the handler goroutine, where net/http no longer
	// recovers panics; an unrecovered one would crash the test binary.
	response := s.call(c, "/depengine")
	defer response.Body.Close()
	c.Assert(response.StatusCode, tc.Equals, http.StatusInternalServerError)
	s.assertBodyContains(c, response, "dependency engine report panicked: boom")
	workertest.CheckAlive(c, s.worker)
}

func (s *introspectionSuite) TestKillCancelsInFlightReport(c *tc.C) {
	workertest.CleanKill(c, s.worker)
	ctxCh := make(chan context.Context, 1)
	blocking := make(chan struct{})
	defer close(blocking)
	s.depEngine = &depEngine{reportCtxCh: ctxCh, block: blocking}
	s.startWorker(c)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// The request may end in a 503 or a dropped connection; either way it
		// must not outlive the worker. The client has no timeout of its own,
		// so only the worker can end the request early.
		client := &http.Client{Transport: unixSocketHTTPTransport(s.name)}
		resp, err := client.Get("http://unix.socket/depengine")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	reportedCtx := <-ctxCh

	workertest.CleanKill(c, s.worker)

	// Without the request being tied to the worker, this would only end when
	// ReportTimeout expires, with DeadlineExceeded.
	<-reportedCtx.Done()
	c.Check(reportedCtx.Err(), tc.ErrorIs, context.Canceled)
	<-done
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
	// panicWith, if set, is panicked with from Report.
	panicWith any
}

func (r *depEngine) Report(ctx context.Context) map[string]any {
	if r.reportCtxCh != nil {
		r.reportCtxCh <- ctx
	}
	if r.panicWith != nil {
		panic(r.panicWith)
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
