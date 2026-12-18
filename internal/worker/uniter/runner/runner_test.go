// Copyright 2012-2014 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package runner_test

import (
	"bytes"
	stdcontext "context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/loggo/v3"
	"github.com/juju/tc"
	"github.com/juju/utils/v4/exec"

	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	coretrace "github.com/juju/juju/core/trace"
	"github.com/juju/juju/domain/deployment/charm/hooks"
	internallogger "github.com/juju/juju/internal/logger"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/common/charmrunner"
	"github.com/juju/juju/internal/worker/uniter/hook"
	"github.com/juju/juju/internal/worker/uniter/runner"
	"github.com/juju/juju/internal/worker/uniter/runner/context"
	"github.com/juju/juju/internal/worker/uniter/runner/jujuc"
	runnertesting "github.com/juju/juju/internal/worker/uniter/runner/testing"
	"github.com/juju/juju/juju/sockets"
)

type RunCommandSuite struct {
	ContextSuite
}

func TestRunCommandSuite(t *stdtesting.T) {
	tc.Run(t, &RunCommandSuite{})
}

func (s *RunCommandSuite) TestRunCommandsEnvStdOutAndErrAndRC(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	s.setupFactory(c, ctrl)

	ctx, err := s.contextFactory.HookContext(c.Context(), hook.Info{Kind: hooks.ConfigChanged})
	c.Assert(err, tc.ErrorIsNil)
	paths := runnertesting.NewRealPaths(c)
	r := runner.NewRunner(ctx, paths)

	// Ensure the current process env is passed through to the command.
	s.PatchEnvironment("KUBERNETES_PORT", "443")

	commands := `
echo $JUJU_CHARM_DIR
echo $FOO
echo this is standard err >&2
exit 42
`
	result, err := r.RunCommands(c.Context(), commands)
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(result.Code, tc.Equals, 42)
	c.Assert(strings.ReplaceAll(string(result.Stdout), "\n", ""), tc.Equals, paths.GetCharmDir())
	c.Assert(strings.TrimRight(string(result.Stderr), "\n"), tc.Equals, "this is standard err")
	c.Assert(ctx.GetProcess(), tc.NotNil)
}

type RunHookSuite struct {
	ContextSuite
}

func TestRunHookSuite(t *stdtesting.T) {
	tc.Run(t, &RunHookSuite{})
}

// LineBufferSize matches the constant used when creating
// the bufio line reader.
const lineBufferSize = 4096

var runHookTests = []struct {
	summary  string
	relid    int
	spec     hookSpec
	err      string
	hookType runner.HookHandlerType
}{
	{
		summary:  "missing hook is not an error",
		relid:    -1,
		hookType: runner.InvalidHookHandler,
	}, {
		summary: "report error indicated by hook's exit status",
		relid:   -1,
		spec: hookSpec{
			perm: 0700,
			code: 99,
		},
		err:      "exit status 99",
		hookType: runner.ExplicitHookHandler,
	}, {
		summary: "report error with invalid script",
		relid:   -1,
		spec: hookSpec{
			perm:           0700,
			code:           2,
			missingShebang: true,
		},
		err:      "fork/exec.*: exec format error",
		hookType: runner.ExplicitHookHandler,
	}, {
		summary: "report error with missing charm",
		relid:   -1,
		spec: hookSpec{
			charmMissing: true,
			perm:         0700,
		},
		err:      "charm missing from disk",
		hookType: runner.InvalidHookHandler,
	}, {
		summary: "output logging",
		relid:   -1,
		spec: hookSpec{
			perm:   0700,
			stdout: "stdout",
			stderr: "stderr",
		},
		hookType: runner.ExplicitHookHandler,
	}, {
		summary: "output logging with background process",
		relid:   -1,
		spec: hookSpec{
			perm:       0700,
			stdout:     "stdout",
			background: "not printed",
		},
		hookType: runner.ExplicitHookHandler,
	}, {
		summary: "long line split",
		relid:   -1,
		spec: hookSpec{
			perm:   0700,
			stdout: strings.Repeat("a", lineBufferSize+10),
		},
		hookType: runner.ExplicitHookHandler,
	},
}

type RestrictedWriter struct {
	Module string // what Module should be included in the log buffer
	Buffer bytes.Buffer
}

func (r *RestrictedWriter) Write(ctx stdcontext.Context, entry loggo.Entry) error {
	var err error
	if strings.HasPrefix(entry.Module, r.Module) {
		_, err = fmt.Fprintf(&r.Buffer, "%s %s %s\n", entry.Level.String(), entry.Module, entry.Message)
	}
	return err
}

func (s *RunHookSuite) TestRunHook(c *tc.C) {
	writer := &RestrictedWriter{Module: "unit.u/0.something-happened"}
	c.Assert(loggo.RegisterWriter("test", writer), tc.ErrorIsNil)

	for i, t := range runHookTests {
		ctrl := gomock.NewController(c)
		s.setupFactory(c, ctrl)

		writer.Buffer.Reset()
		c.Logf("\ntest %d of %d: %s; perm %v", i, len(runHookTests)+1, t.summary, t.spec.perm)
		ctx, err := s.contextFactory.HookContext(c.Context(), hook.Info{Kind: hooks.ConfigChanged})
		c.Assert(err, tc.ErrorIsNil)

		paths := runnertesting.NewRealPaths(c)
		rnr := runner.NewRunner(ctx, paths)
		var hookExists bool
		if t.spec.perm != 0 {
			spec := t.spec
			spec.dir = "hooks"
			spec.name = hookName
			c.Logf("makeCharm %#v", spec)
			makeCharm(c, spec, paths.GetCharmDir())
			hookExists = true
		} else if !t.spec.charmMissing {
			makeCharmMetadata(c, paths.GetCharmDir())
		}
		t0 := time.Now()
		hookType, err := rnr.RunHook(c.Context(), "something-happened")
		if t.err == "" && hookExists {
			c.Assert(err, tc.ErrorIsNil)
		} else if !hookExists {
			c.Assert(charmrunner.IsMissingHookError(err), tc.IsTrue)
		} else {
			c.Assert(err, tc.ErrorMatches, t.err)
		}
		if t.spec.background != "" && time.Now().Sub(t0) > 5*time.Second {
			c.Errorf("background process holding up hook execution")
		}
		c.Assert(hookType, tc.Equals, t.hookType)
		if t.spec.stdout != "" {
			if len(t.spec.stdout) < lineBufferSize {
				c.Check(writer.Buffer.String(), tc.Contains,
					fmt.Sprintf("DEBUG unit.u/0.something-happened %s\n", t.spec.stdout))
			} else {
				// Lines longer than lineBufferSize get split into multiple log messages
				c.Check(writer.Buffer.String(), tc.Contains,
					fmt.Sprintf("DEBUG unit.u/0.something-happened %s\n", t.spec.stdout[:lineBufferSize]))
				c.Check(writer.Buffer.String(), tc.Contains,
					fmt.Sprintf("DEBUG unit.u/0.something-happened %s\n", t.spec.stdout[lineBufferSize:]))
			}
		}
		if t.spec.stderr != "" {
			c.Check(writer.Buffer.String(), tc.Contains,
				fmt.Sprintf("WARNING unit.u/0.something-happened %s\n", t.spec.stderr))
		}
		ctrl.Finish()
	}
}

func (s *RunHookSuite) TestRunHookLogsUnterminatedOutput(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	s.setupFactory(c, ctrl)

	writer := &RestrictedWriter{Module: "unit.u/0.something-happened"}
	c.Assert(loggo.RegisterWriter("test", writer), tc.ErrorIsNil)

	ctx, err := s.contextFactory.HookContext(c.Context(), hook.Info{Kind: hooks.ConfigChanged})
	c.Assert(err, tc.ErrorIsNil)
	paths := runnertesting.NewRealPaths(c)
	makeCharm(c, hookSpec{
		dir:  "hooks",
		name: hookName,
		perm: 0700,
	}, paths.GetCharmDir())
	// Without a trailing newline, the loggers need EOF to emit the output.
	err = os.WriteFile(filepath.Join(paths.GetCharmDir(), "hooks", hookName),
		[]byte("#!/bin/bash\nprintf stdout\nprintf stderr >&2\n"), 0700)
	c.Assert(err, tc.ErrorIsNil)

	hookType, err := runner.NewRunner(ctx, paths).RunHook(c.Context(), hookName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hookType, tc.Equals, runner.ExplicitHookHandler)
	c.Check(writer.Buffer.String(), tc.Contains,
		"DEBUG unit.u/0.something-happened stdout\n")
	c.Check(writer.Buffer.String(), tc.Contains,
		"WARNING unit.u/0.something-happened stderr\n")
}

func (s *RunHookSuite) TestRunHookDispatchingHookHandler(c *tc.C) {
	ctx, err := s.contextFactory.HookContext(c.Context(), hook.Info{Kind: hooks.ConfigChanged})
	c.Assert(err, tc.ErrorIsNil)

	paths := runnertesting.NewRealPaths(c)
	rnr := runner.NewRunner(ctx, paths)
	spec := hookSpec{
		name: "dispatch",
		perm: 0700,
	}
	c.Logf("makeCharm %#v", spec)
	makeCharm(c, spec, paths.GetCharmDir())

	hookType, err := rnr.RunHook(c.Context(), "something-happened")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(hookType, tc.Equals, runner.DispatchingHookHandler)
}

type MockContext struct {
	context.Context
	id              string
	actionData      *context.ActionData
	actionDataErr   error
	actionParams    map[string]any
	actionParamsErr error
	actionResults   map[string]any
	expectPid       int
	flushBadge      string
	flushFailure    error
	flushResult     error
	modelType       model.ModelType
}

func (ctx *MockContext) GetLoggerByName(module string) logger.Logger {
	return internallogger.GetLogger(module)
}

func (ctx *MockContext) Id() string {
	return ctx.id
}

func (ctx *MockContext) GetLogger(module string) loggo.Logger {
	return loggo.GetLogger(module)
}

func (ctx *MockContext) UnitName() string {
	return "some-unit/999"
}

func (ctx *MockContext) HookVars(
	_ stdcontext.Context,
	paths context.Paths,
	envVars context.Environmenter,
) ([]string, error) {
	path := envVars.Getenv("PATH")
	newPath := fmt.Sprintf("PATH=pathypathpath;%s", path)
	return []string{"VAR=value", newPath}, nil
}

func (ctx *MockContext) ActionData() (*context.ActionData, error) {
	if ctx.actionData == nil {
		return nil, errors.New("blam")
	}
	return ctx.actionData, ctx.actionDataErr
}

func (ctx *MockContext) SetProcess(process context.HookProcess) {
	ctx.expectPid = process.Pid()
}

func (ctx *MockContext) Prepare(stdcontext.Context) error {
	return nil
}

func (ctx *MockContext) Flush(_ stdcontext.Context, badge string, failure error) error {
	ctx.flushBadge = badge
	ctx.flushFailure = failure
	return ctx.flushResult
}

func (ctx *MockContext) ActionParams() (map[string]any, error) {
	return ctx.actionParams, ctx.actionParamsErr
}

func (ctx *MockContext) UpdateActionResults(keys []string, value any) error {
	for _, key := range keys {
		ctx.actionResults[key] = value
	}
	return nil
}

func (ctx *MockContext) ModelType() model.ModelType {
	if ctx.modelType == "" {
		return model.IAAS
	}
	return ctx.modelType
}

type RunMockContextSuite struct {
	testhelpers.IsolationSuite
	paths runnertesting.RealPaths
}

func TestRunMockContextSuite(t *stdtesting.T) {
	tc.Run(t, &RunMockContextSuite{})
}

func (s *RunMockContextSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)
	s.paths = runnertesting.NewRealPaths(c)
}

func (s *RunMockContextSuite) assertRecordedPid(c *tc.C, expectPid int) {
	path := filepath.Join(s.paths.GetCharmDir(), "pid")
	content, err := os.ReadFile(path)
	c.Assert(err, tc.ErrorIsNil)
	expectContent := fmt.Sprintf("%d", expectPid)
	c.Assert(strings.TrimRight(string(content), "\r\n"), tc.Equals, expectContent)
}

func (s *RunMockContextSuite) TestBadContextId(c *tc.C) {
	params := map[string]any{
		"command": "echo 1",
		"timeout": 0,
	}
	ctx := &MockContext{
		id:        "foo-context",
		modelType: model.IAAS,
		actionData: &context.ActionData{
			Params: params,
		},
		actionParams:  params,
		actionResults: map[string]any{},
	}
	start := make(chan struct{})
	done := make(chan struct{})
	result := make(chan error)

	execFunc := func(params runner.ExecParams) (*exec.ExecResponse, error) {
		close(start)
		select {
		case <-done:
		case <-time.After(testing.LongWait):
			c.Fatalf("timed out waiting to complete")
		}
		return &exec.ExecResponse{}, nil
	}
	go func() {
		defer close(done)
		select {
		case <-start:
		case <-time.After(testing.LongWait):
			c.Fatalf("timed out waiting to start")
		}
		socket := s.paths.GetJujucServerSocket()

		client, err := sockets.Dial(socket)
		c.Assert(err, tc.ErrorIsNil)
		defer client.Close()

		req := jujuc.Request{
			ContextId:   "whatever",
			Dir:         c.MkDir(),
			CommandName: "remote",
		}

		var resp exec.ExecResponse
		err = client.Call("Jujuc.Main", req, &resp)

		go func() {
			result <- err
		}()
	}()
	_, err := runner.NewRunner(ctx, s.paths, runner.WithExecutor(execFunc)).RunAction(c.Context(), "juju-run")
	c.Assert(err, tc.ErrorIsNil)

	select {
	case err := <-result:
		c.Assert(err, tc.ErrorMatches, `.*wrong context ID; got "whatever"`)
	case <-time.After(5 * time.Second):
		c.Fatal("timed out waiting for jujuc to finish")
	}
}

func (s *RunMockContextSuite) TestRunHookFlushSuccess(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult: expectErr,
	}
	makeCharm(c, hookSpec{
		dir:  "hooks",
		name: hookName,
		perm: 0700,
	}, s.paths.GetCharmDir())
	_, actualErr := runner.NewRunner(ctx, s.paths).RunHook(c.Context(), "something-happened")
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(ctx.flushBadge, tc.Equals, "something-happened")
	c.Assert(ctx.flushFailure, tc.IsNil)
	s.assertRecordedPid(c, ctx.expectPid)
}

func (s *RunMockContextSuite) TestRunHookFlushFailure(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult: expectErr,
	}
	makeCharm(c, hookSpec{
		dir:  "hooks",
		name: hookName,
		perm: 0700,
		code: 123,
	}, s.paths.GetCharmDir())
	_, actualErr := runner.NewRunner(ctx, s.paths).RunHook(c.Context(), "something-happened")
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(ctx.flushBadge, tc.Equals, "something-happened")
	c.Assert(ctx.flushFailure, tc.ErrorMatches, "exit status 123")
	s.assertRecordedPid(c, ctx.expectPid)
}

func (s *RunHookSuite) TestRunActionDispatchingHookHandler(c *tc.C) {
	ctx := &MockContext{
		actionData:    &context.ActionData{},
		actionResults: map[string]any{},
	}

	paths := runnertesting.NewRealPaths(c)
	rnr := runner.NewRunner(ctx, paths)
	spec := hookSpec{
		name: "dispatch",
		perm: 0700,
	}
	c.Logf("makeCharm %#v", spec)
	makeCharm(c, spec, paths.GetCharmDir())

	hookType, err := rnr.RunAction(c.Context(), "something-happened")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(hookType, tc.Equals, runner.DispatchingHookHandler)
}

func (s *RunMockContextSuite) TestRunActionFlushSuccess(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult:   expectErr,
		actionData:    &context.ActionData{},
		actionResults: map[string]any{},
	}
	makeCharm(c, hookSpec{
		dir:    "actions",
		name:   hookName,
		perm:   0700,
		stdout: "hello",
		stderr: "world",
	}, s.paths.GetCharmDir())
	hookType, actualErr := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), "something-happened")
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(hookType, tc.Equals, runner.ExplicitHookHandler)
	c.Assert(ctx.flushBadge, tc.Equals, "something-happened")
	c.Assert(ctx.flushFailure, tc.IsNil)
	s.assertRecordedPid(c, ctx.expectPid)
	c.Assert(ctx.actionResults, tc.DeepEquals, map[string]any{
		"return-code": 0, "stderr": "world\n", "stdout": "hello\n",
	})
}

func (s *RunMockContextSuite) TestRunActionCapturesUnterminatedOutput(c *tc.C) {
	ctx := &MockContext{
		actionData:    &context.ActionData{},
		actionResults: map[string]any{},
	}
	makeCharm(c, hookSpec{
		dir:  "actions",
		name: hookName,
		perm: 0700,
	}, s.paths.GetCharmDir())
	err := os.WriteFile(filepath.Join(s.paths.GetCharmDir(), "actions", hookName),
		[]byte("#!/bin/bash\nprintf stdout\nprintf stderr >&2\n"), 0700)
	c.Assert(err, tc.ErrorIsNil)

	hookType, err := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), hookName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hookType, tc.Equals, runner.ExplicitHookHandler)
	c.Check(ctx.actionResults, tc.DeepEquals, map[string]any{
		"return-code": 0, "stdout": "stdout\n", "stderr": "stderr\n",
	})
}

func (s *RunMockContextSuite) TestRunActionFlushFailure(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult:   expectErr,
		actionData:    &context.ActionData{},
		actionResults: map[string]any{},
	}
	makeCharm(c, hookSpec{
		dir:  "actions",
		name: hookName,
		perm: 0700,
		code: 123,
	}, s.paths.GetCharmDir())
	_, actualErr := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), "something-happened")
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(ctx.flushBadge, tc.Equals, "something-happened")
	c.Assert(ctx.flushFailure, tc.ErrorMatches, "exit status 123")
	s.assertRecordedPid(c, ctx.expectPid)
}

func (s *RunMockContextSuite) TestRunActionDataFailure(c *tc.C) {
	expectErr := errors.New("stork")
	ctx := &MockContext{
		actionData:    &context.ActionData{},
		actionDataErr: expectErr,
	}
	_, actualErr := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), "juju-exec")
	c.Assert(errors.Cause(actualErr), tc.Equals, expectErr)
}

func (s *RunMockContextSuite) TestRunActionSuccessful(c *tc.C) {
	params := map[string]any{
		"command": "echo 1",
		"timeout": 0,
	}
	ctx := &MockContext{
		actionData: &context.ActionData{
			Params: params,
		},
		actionParams:  params,
		actionResults: map[string]any{},
	}
	_, err := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), "juju-exec")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(ctx.flushBadge, tc.Equals, "juju-exec")
	c.Assert(ctx.flushFailure, tc.IsNil)
	c.Assert(ctx.actionResults["return-code"], tc.Equals, 0)
	c.Assert(strings.TrimRight(ctx.actionResults["stdout"].(string), "\r\n"), tc.Equals, "1")
	c.Assert(ctx.actionResults["stderr"], tc.Equals, nil)
}

func (s *RunMockContextSuite) TestRunActionError(c *tc.C) {
	params := map[string]any{
		"command": "echo 1\nexit 3",
		"timeout": 0,
	}
	ctx := &MockContext{
		actionData: &context.ActionData{
			Params: params,
		},
		actionParams:  params,
		actionResults: map[string]any{},
	}
	_, err := runner.NewRunner(ctx, s.paths).RunAction(c.Context(), "juju-exec")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(ctx.flushBadge, tc.Equals, "juju-exec")
	c.Assert(ctx.flushFailure, tc.IsNil)
	c.Assert(ctx.actionResults["return-code"], tc.Equals, 3)
	c.Assert(strings.TrimRight(ctx.actionResults["stdout"].(string), "\r\n"), tc.Equals, "1")
	c.Assert(ctx.actionResults["stderr"], tc.Equals, nil)
}

func (s *RunMockContextSuite) TestRunActionCancelled(c *tc.C) {
	timeout := 1 * time.Nanosecond
	params := map[string]any{
		"command": "sleep 10",
		"timeout": float64(timeout.Nanoseconds()),
	}
	ctx := &MockContext{
		actionData: &context.ActionData{
			Params: params,
		},
		actionParams:  params,
		actionResults: map[string]any{},
	}
	execFunc := func(params runner.ExecParams) (*exec.ExecResponse, error) {
		select {
		case <-params.Cancel:
			return &exec.ExecResponse{}, exec.ErrCancelled
		case <-c.Context().Done():
			c.Fatalf("timed out waiting to cancel")
		}
		return &exec.ExecResponse{}, nil
	}
	_, err := runner.NewRunner(ctx, s.paths,
		runner.WithExecutor(execFunc)).RunAction(c.Context(), "juju-exec")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(ctx.flushBadge, tc.Equals, "juju-exec")
	c.Assert(ctx.flushFailure, tc.Equals, exec.ErrCancelled)
	c.Assert(ctx.actionResults["return-code"], tc.Equals, 0)
	c.Assert(ctx.actionResults["stdout"], tc.Equals, nil)
	c.Assert(ctx.actionResults["stderr"], tc.Equals, nil)
}

func (s *RunMockContextSuite) TestRunCommandsFlushSuccess(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult: expectErr,
	}
	_, actualErr := runner.NewRunner(ctx, s.paths).RunCommands(c.Context(), echoPidScript)
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(ctx.flushBadge, tc.Equals, "run commands")
	c.Assert(ctx.flushFailure, tc.IsNil)
	s.assertRecordedPid(c, ctx.expectPid)
}

func (s *RunMockContextSuite) TestRunCommandsFlushFailure(c *tc.C) {
	expectErr := errors.New("pew pew pew")
	ctx := &MockContext{
		flushResult: expectErr,
	}
	_, actualErr := runner.NewRunner(ctx, s.paths).RunCommands(c.Context(), echoPidScript+"; exit 123")
	c.Assert(actualErr, tc.Equals, expectErr)
	c.Assert(ctx.flushBadge, tc.Equals, "run commands")
	c.Assert(ctx.flushFailure, tc.IsNil) // exit code in _ result, as tested elsewhere
	s.assertRecordedPid(c, ctx.expectPid)
}

// recordingTracer records span names and errors for testing.
type recordingTracer struct {
	mu    sync.Mutex
	names []string
	errs  []error
}

func (t *recordingTracer) Start(ctx stdcontext.Context, name string, _ ...coretrace.Option) (stdcontext.Context, coretrace.Span) {
	t.mu.Lock()
	t.names = append(t.names, name)
	t.mu.Unlock()
	return ctx, &recordingSpan{tracer: t}
}

func (t *recordingTracer) Enabled() bool { return true }

func (t *recordingTracer) startedNames() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.names))
	copy(out, t.names)
	return out
}

func (t *recordingTracer) recordedErrors() []error {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]error, len(t.errs))
	copy(out, t.errs)
	return out
}

type recordingSpan struct {
	tracer *recordingTracer
}

func (s *recordingSpan) End(_ ...coretrace.Attribute) {}

func (s *recordingSpan) RecordError(err error, _ ...coretrace.Attribute) {
	s.tracer.mu.Lock()
	s.tracer.errs = append(s.tracer.errs, err)
	s.tracer.mu.Unlock()
}

func (s *recordingSpan) AddEvent(_ string, _ ...coretrace.Attribute) {}

func (s *recordingSpan) Scope() coretrace.Scope { return noopScope{} }

type noopScope struct{}

func (noopScope) TraceID() string { return "" }
func (noopScope) SpanID() string  { return "" }
func (noopScope) TraceFlags() int { return 0 }
func (noopScope) IsSampled() bool { return false }

func (s *RunMockContextSuite) TestRunHookStartsTraceSpan(c *tc.C) {
	tracer := &recordingTracer{}
	tracerCtx := coretrace.WithTracer(c.Context(), tracer)

	makeCharmMetadata(c, s.paths.GetCharmDir())

	ctx := &MockContext{id: "test"}
	rnr := runner.NewRunner(ctx, s.paths)

	rnr.RunHook(tracerCtx, "install")
	c.Assert(charmrunner.IsMissingHookError(ctx.flushFailure), tc.IsTrue)

	c.Assert(tracer.startedNames(), tc.DeepEquals, []string{"charm.install"})
	c.Assert(tracer.recordedErrors(), tc.HasLen, 1)
	c.Assert(tracer.recordedErrors()[0], tc.ErrorMatches, ".*/hooks/install does not exist")
}

func (s *RunMockContextSuite) TestRunHookRecordsSpanError(c *tc.C) {
	tracer := &recordingTracer{}
	tracerCtx := coretrace.WithTracer(c.Context(), tracer)

	makeCharm(c, hookSpec{
		dir:  "hooks",
		name: "failing-hook",
		perm: 0700,
		code: 42,
	}, s.paths.GetCharmDir())

	ctx := &MockContext{id: "test"}
	rnr := runner.NewRunner(ctx, s.paths)

	_, _ = rnr.RunHook(tracerCtx, "failing-hook")
	c.Assert(ctx.flushFailure, tc.ErrorMatches, "exit status 42")

	c.Assert(tracer.startedNames(), tc.DeepEquals, []string{"charm.failing-hook"})
	c.Assert(tracer.recordedErrors(), tc.HasLen, 1)
	c.Assert(tracer.recordedErrors()[0], tc.ErrorMatches, "exit status 42")
}
