// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package introspection

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"net/url"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/juju/errors"
	"github.com/juju/worker/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gopkg.in/tomb.v2"
	"gopkg.in/yaml.v2"

	"github.com/juju/juju/core/flightrecorder"
	"github.com/juju/juju/core/machinelock"
	internallogger "github.com/juju/juju/internal/logger"
	introspectionflightrecorder "github.com/juju/juju/internal/worker/introspection/flightrecorder"
	"github.com/juju/juju/juju/sockets"
)

var logger = internallogger.GetLogger("juju.worker.introspection")

// ReportTimeout bounds how long we wait for the dependency engine report.
// It is both the default and the maximum a caller may ask for with
// ?timeout=. A blocking worker report (e.g. a dqlite RPC during HA
// teardown) must never wedge the introspection handler or the engine loop.
const ReportTimeout = 60 * time.Second

// DependencyEngine provides insight into the running dependency engine of the
// agent.
type DependencyEngine interface {
	// Report returns a map describing the state of the receiver. It is expected
	// to be goroutine-safe.
	Report(ctx context.Context) map[string]any
}

// Reporter provides a simple method that the introspection
// worker will output for the entity.
type Reporter interface {
	IntrospectionReport() string
}

// Config describes the arguments required to create the introspection worker.
type Config struct {
	SocketName         string
	DepEngine          DependencyEngine
	MachineLock        machinelock.Lock
	PrometheusGatherer prometheus.Gatherer
	FlightRecorder     flightrecorder.FlightRecorder
}

// Validate checks the config values to assert they are valid to create the worker.
func (c *Config) Validate() error {
	if c.SocketName == "" {
		return errors.NotValidf("empty SocketName")
	}
	if c.PrometheusGatherer == nil {
		return errors.NotValidf("nil PrometheusGatherer")
	}
	if c.FlightRecorder == nil {
		return errors.NotValidf("nil FlightRecorder")
	}
	return nil
}

// socketListener is a worker and constructed with NewWorker.
type socketListener struct {
	tomb tomb.Tomb

	listener    net.Listener
	server      *http.Server
	depEngine   DependencyEngine
	machineLock machinelock.Lock

	prometheusGatherer prometheus.Gatherer
	flightRecorder     flightrecorder.FlightRecorder

	done chan struct{}
}

// NewWorker starts an http server listening on an abstract domain socket
// which will be created with the specified name.
func NewWorker(config Config) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Trace(err)
	}
	if runtime.GOOS != "linux" {
		return nil, errors.NotSupportedf("os %q", runtime.GOOS)
	}

	l, err := sockets.Listen(sockets.Socket{
		Network: "unix",
		Address: config.SocketName,
	})
	if err != nil {
		return nil, errors.Annotate(err, "unable to listen on unix socket")
	}

	logger.Debugf(context.Background(), "introspection worker listening on %q", config.SocketName)

	w := &socketListener{
		listener:           l,
		depEngine:          config.DepEngine,
		machineLock:        config.MachineLock,
		prometheusGatherer: config.PrometheusGatherer,
		flightRecorder:     config.FlightRecorder,
		done:               make(chan struct{}),
	}

	mux := http.NewServeMux()
	w.RegisterHTTPHandlers(mux.Handle)
	w.server = &http.Server{
		Handler: mux,
		// Requests are cancelled when the worker dies, so nothing in
		// flight outlives it.
		BaseContext: func(net.Listener) context.Context {
			return w.tomb.Context(context.Background())
		},
	}

	w.tomb.Go(w.serve)
	w.tomb.Go(w.run)
	return w, nil
}

func (w *socketListener) serve() error {
	ctx, cancel := w.scopedContext()
	defer cancel()

	logger.Debugf(ctx, "stats worker now serving")
	defer logger.Debugf(ctx, "stats worker serving finished")
	defer close(w.done)
	_ = w.server.Serve(w.listener)

	return nil
}

func (w *socketListener) run() error {
	ctx, cancel := w.scopedContext()
	defer cancel()

	defer logger.Debugf(ctx, "stats worker finished")
	<-w.tomb.Dying()
	logger.Debugf(ctx, "stats worker closing listener and connections")
	// Close, unlike closing the listener, also drops active and keep-alive
	// connections.
	_ = w.server.Close()
	// Don't mark the worker as done until the serve goroutine has finished.
	<-w.done
	return nil
}

// Kill implements worker.Worker.
func (w *socketListener) Kill() {
	w.tomb.Kill(nil)
}

// Wait implements worker.Worker.
func (w *socketListener) Wait() error {
	return w.tomb.Wait()
}

func (w *socketListener) scopedContext() (context.Context, context.CancelFunc) {
	return context.WithCancel(w.tomb.Context(context.Background()))
}

// RegisterHTTPHandlers calls the given function with http.Handlers
// that serve agent introspection requests. The function will
// be called with a path; the function may alter the path
// as it sees fit.
func (w *socketListener) RegisterHTTPHandlers(
	handle func(path string, h http.Handler),
) {
	handle("/debug/pprof/", http.HandlerFunc(pprof.Index))
	handle("/debug/pprof/cmdline", http.HandlerFunc(pprof.Cmdline))
	handle("/debug/pprof/profile", http.HandlerFunc(pprof.Profile))
	handle("/debug/pprof/symbol", http.HandlerFunc(pprof.Symbol))
	handle("/debug/pprof/trace", http.HandlerFunc(pprof.Trace))
	handle("/depengine", depengineHandler{reporter: w.depEngine})
	handle("/metrics", promhttp.HandlerFor(w.prometheusGatherer, promhttp.HandlerOpts{}))
	handle("/machinelock", machineLockHandler{lock: w.machineLock})
	// The trailing slash is kept for metrics because we don't want to
	// break the metrics exporting that is using the internal charm. Since
	// we don't know if it is using the exported shell function, or calling
	// the introspection endpoint directly.
	handle("/metrics/", promhttp.HandlerFor(w.prometheusGatherer, promhttp.HandlerOpts{}))

	// TODO(leases) - add metrics
	handle("/leases", notSupportedHandler{name: "Leases"})

	// Flight recorder.
	handle("/flightrecorder/start", introspectionflightrecorder.StartHandler(w.flightRecorder))
	handle("/flightrecorder/stop", introspectionflightrecorder.StopHandler(w.flightRecorder))
	handle("/flightrecorder/capture", introspectionflightrecorder.CaptureHandler(w.flightRecorder))
}

type notSupportedHandler struct {
	name string
}

// ServeHTTP is part of the http.Handler interface.
func (h notSupportedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Error(w, fmt.Sprintf("%q introspection not supported", h.name), http.StatusNotFound)
}

type depengineHandler struct {
	reporter DependencyEngine
}

// ServeHTTP is part of the http.Handler interface.
func (h depengineHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.reporter == nil {
		http.Error(w, "missing dependency engine reporter", http.StatusNotFound)
		return
	}

	timeout, err := parseReportTimeout(r.URL.RawQuery)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	// The deadline only helps a worker that reads the context. Gathering the
	// report on its own goroutine means one that ignores it entirely still
	// can't hold the request open.
	reported := make(chan reportResult, 1)
	go func() {
		// Off the handler goroutine, net/http no longer recovers a panic for
		// us, and an unrecovered one would take down the agent.
		defer func() {
			if p := recover(); p != nil {
				reported <- reportResult{panicked: p, stack: debug.Stack()}
			}
		}()
		reported <- reportResult{report: h.reporter.Report(ctx)}
	}()

	var report map[string]any
	select {
	case result := <-reported:
		if result.panicked != nil {
			logger.Errorf(ctx, "/depengine report panicked: %v\n%s", result.panicked, result.stack)
			http.Error(w, fmt.Sprintf("error: dependency engine report panicked: %v", result.panicked), http.StatusInternalServerError)
			return
		}
		report = result.report
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// The client went away; nothing timed out.
			http.Error(w, fmt.Sprintf("error: %v", ctx.Err()), http.StatusServiceUnavailable)
			return
		}
		logger.Warningf(ctx, "/depengine report abandoned after %s; a worker's Report is not honouring the context", timeout)
		http.Error(w, fmt.Sprintf("error: dependency engine report abandoned after %s", timeout), http.StatusServiceUnavailable)
		return
	}

	bytes, err := yaml.Marshal(report)
	if err != nil {
		http.Error(w, fmt.Sprintf("error: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	fmt.Fprint(w, "Dependency Engine Report\n\n")
	_, _ = w.Write(bytes)
}

// reportResult carries the outcome of the detached Report call back to the
// handler.
type reportResult struct {
	report map[string]any
	// panicked holds the recovered value if Report panicked, with the stack
	// it panicked from.
	panicked any
	stack    []byte
}

// parseReportTimeout returns the timeout requested by the ?timeout= query
// parameter, or ReportTimeout when it is absent. The query is parsed strictly:
// a malformed query, a repeated or empty timeout, or one outside
// (0, ReportTimeout] is an error rather than silently using the default.
func parseReportTimeout(rawQuery string) (time.Duration, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, errors.Errorf("invalid query %q: %v", rawQuery, err)
	}
	values, ok := query["timeout"]
	if !ok {
		return ReportTimeout, nil
	}
	if len(values) != 1 {
		return 0, errors.Errorf("invalid timeout: given %d times, want one", len(values))
	}
	v := values[0]
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, errors.Errorf("invalid timeout %q: %v", v, err)
	}
	if d <= 0 {
		return 0, errors.Errorf("invalid timeout %q: must be positive", v)
	}
	if d > ReportTimeout {
		return 0, errors.Errorf("invalid timeout %q: must not exceed %s", v, ReportTimeout)
	}
	return d, nil
}

type machineLockHandler struct {
	lock machinelock.Lock
}

// ServeHTTP is part of the http.Handler interface.
func (h machineLockHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.lock == nil {
		http.Error(w, "missing machine lock reporter", http.StatusNotFound)
		return
	}
	var args []machinelock.ReportOption
	q := r.URL.Query()
	if v := q.Get("yaml"); v != "" {
		args = append(args, machinelock.ShowDetailsYAML)
	}
	if v := q.Get("history"); v != "" {
		args = append(args, machinelock.ShowHistory)
	}
	if v := q.Get("stack"); v != "" {
		args = append(args, machinelock.ShowStack)
	}

	content, err := h.lock.Report(args...)
	if err != nil {
		http.Error(w, fmt.Sprintf("error: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, content)
}
