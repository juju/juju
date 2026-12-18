// Copyright 2013, 2014 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/juju/ansiterm"
	"github.com/juju/clock"
	"github.com/juju/collections/transform"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/loggo/v3"
	"github.com/juju/loggo/v3/loggocolor"
	"github.com/juju/names/v6"
	"github.com/juju/retry"
	"github.com/mattn/go-isatty"

	"github.com/juju/juju/api"
	debuglog "github.com/juju/juju/api/client/client"
	"github.com/juju/juju/api/client/highavailability"
	"github.com/juju/juju/api/common"
	"github.com/juju/juju/api/jujuclient"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/modelcmd"
	corelogger "github.com/juju/juju/core/logger"
)

// defaultLineCount is the default number of lines to
// display, from the end of the consolidated log.
const defaultLineCount = 10

var usageDebugLogSummary = `
Displays log records for a model.`[1:]

var usageDebugLogDetails = `

With no options, this command shows up to ten recent log records for the current model.
If standard output is connected to a terminal (TTY), it then follows new records.
Otherwise, for example when you pipe the output, it exits after the initial output.
Use ` + "`--tail`" + ` or ` + "`--no-tail`" + ` to choose explicitly.

If a new stream prints a notice that logs are being forwarded to Loki, read
the records in Loki. Without ` + "`--retry`" + `, the command exits after the notice.

Text output shows the source, timestamp, severity, module, and message. Use
` + "`--location`" + ` to include the filename and line number. Labels appear when present.

Use machine IDs such as ` + "`1`" + ` or unit names such as ` + "`mysql/0`" + ` with
` + "`--include`" + ` and ` + "`--exclude`" + `. An application name matches its units.
To use ` + "`*`" + ` in a source tag, quote the pattern, for example
` + "`--include 'unit-mysql-*'`" + `.

A logging module is a name Juju gives a logger to identify the part of Juju
that produced a record. Dots separate levels in the name: for example,
` + "`--include-module juju.worker`" + ` matches ` + "`juju.worker`" + ` and
` + "`juju.worker.uniter`" + `. Repeat an include option to match alternatives of the
same kind. A record must satisfy each kind of include filter and must not match
an entity or module exclusion.
Supply label pairs as ` + "`key=value`" + ` with ` + "`--include-labels`" + `.
If you repeat a key, the last given value wins. To discard records by label,
omit ` + "`--exclude-labels`" + ` and filter the ` + "`--format json`" + ` output.

` + "`--lines N`" + ` starts with up to N recent matching records and then follows.
` + "`--limit N`" + ` prints up to N recent matching records and then exits. Use at most
10,000 for a recent count. An explicit zero reads from the beginning of the
active log file, keeping the chosen follow or exit behavior.

` + "`--replay`" + ` starts from the beginning of the active log file. Pair it with
` + "`--limit N`" + ` to read up to N matches from the beginning, or with
` + "`--no-tail`" + ` to exit after replay.

These pairs cannot be used together:

* ` + "`--tail`" + ` and ` + "`--no-tail`" + `
* ` + "`--tail`" + ` and ` + "`--limit`" + `
* ` + "`--no-tail`" + ` and ` + "`--lines`" + ` (or ` + "`-n`" + `)
* ` + "`--limit`" + ` and ` + "`--lines`" + ` (or ` + "`-n`" + `)
* ` + "`--replay`" + ` and ` + "`--lines`" + ` (or ` + "`-n`" + `)
* ` + "`--no-tail`" + ` and ` + "`--retry`" + `

` + "`--retry`" + ` reopens a closed stream. Leave it off for a one-shot read.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/log/
`

const usageDebugLogExamples = `

Read from the beginning of the active log file, then follow new records:

    juju debug-log --replay --tail

Begin with the last 500 lines, using grep as a text filter:

    juju debug-log -n 500 | grep amd64

Begin with the last 30 log messages:

    juju debug-log -n 30

Begin with the last 20 log messages for the 'lxd-pilot' model:

    juju debug-log -m lxd-pilot -n 20

Begin with the last 1000 lines and exclude messages from machine 3:

    juju debug-log -n 1000 --exclude machine-3

Replay messages from unit mysql/0 or machine 1, then exit:

    juju debug-log --replay --include unit-mysql-0 --include machine-1 --no-tail

Replay messages at WARNING or higher, then exit:

    juju debug-log --replay --level WARNING --no-tail

Replay messages at WARNING or higher, then follow new matching messages:

    juju debug-log --replay --level WARNING --tail

Show messages with the exact label ` + "`logger-tags=cmr`" + `:

    juju debug-log --include-labels logger-tags=cmr

Progressively exclude more content from the entire log:

    juju debug-log --replay --exclude-module juju.state.apiserver
    juju debug-log --replay --exclude-module juju.state
    juju debug-log --replay --exclude-module juju

Start with up to 2000 messages from ` + "`juju.cmd`" + ` or ` + "`juju.worker`" + ` and follow:

    juju debug-log --lines 2000 \
        --include-module juju.cmd \
        --include-module juju.worker

Start with up to 100 messages excluding machine 0, then follow:

    juju debug-log --exclude machine-0 --lines 100

Include only messages from the ` + "`mysql/0`" + ` unit; show a maximum of 50 lines; and then
exit:

    juju debug-log --include mysql/0 --limit 50

Show all messages from the ` + "`apache/2`" + ` unit or machine 1 and then exit:

    juju debug-log --replay --include apache/2 --include machine-1 --no-tail

Show all ` + "`juju.worker.uniter`" + ` logging module messages that are also unit
` + "`wordpress/0`" + ` messages, and then show any new log messages which match the
filter and append:

    juju debug-log --replay --tail \
        --include-module juju.worker.uniter \
        --include wordpress/0

Show all messages from the ` + "`juju.worker.uniter`" + ` module, except those sent from
` + "`machine-3`" + ` or ` + "`machine-4`" + `, and then stop:

    juju debug-log --replay --no-tail \
        --include-module juju.worker.uniter \
        --exclude machine-3 \
        --exclude machine-4
`

func (c *debugLogCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "debug-log",
		Purpose:  usageDebugLogSummary,
		Doc:      usageDebugLogDetails,
		Examples: usageDebugLogExamples,
		SeeAlso: []string{
			"status",
			"ssh",
		},
	})
}

func newDebugLogCommand(store jujuclient.ClientStore) cmd.Command {
	return newDebugLogCommandTZ(store, time.Local)
}

func newDebugLogCommandTZ(store jujuclient.ClientStore, tz *time.Location) cmd.Command {
	cmd := &debugLogCommand{tz: tz}
	cmd.SetClientStore(store)
	return modelcmd.Wrap(cmd)
}

type debugLogCommand struct {
	modelcmd.ModelCommandBase

	tw  *ansiterm.Writer
	out cmd.Output

	level  string
	params common.DebugLogParams

	utc      bool
	location bool
	date     bool
	ms       bool

	tail        bool
	noTail      bool
	color       bool
	backLogFlag *intValue
	limitFlag   *intValue

	retry      bool
	retryDelay time.Duration

	format string
	tz     *time.Location

	includeLabels []string
	excludeLabels []string
}

func (c *debugLogCommand) SetFlags(f *gnuflag.FlagSet) {
	c.ModelCommandBase.SetFlags(f)
	f.Var(cmd.NewAppendStringsValue(&c.params.IncludeEntity), "i", "Only show log messages for these entities")
	f.Var(cmd.NewAppendStringsValue(&c.params.IncludeEntity), "include", "Only show log messages for these entities")
	f.Var(cmd.NewAppendStringsValue(&c.params.ExcludeEntity), "x", "Do not show log messages for these entities")
	f.Var(cmd.NewAppendStringsValue(&c.params.ExcludeEntity), "exclude", "Do not show log messages for these entities")
	f.Var(cmd.NewAppendStringsValue(&c.params.IncludeModule), "include-module", "Only show log messages for these logging modules")
	f.Var(cmd.NewAppendStringsValue(&c.params.ExcludeModule), "exclude-module", "Do not show log messages for these logging modules")
	f.Var(cmd.NewAppendStringsValue(&c.includeLabels), "include-labels", "Show messages matching these label key=value pairs")
	f.Var(cmd.NewAppendStringsValue(&c.excludeLabels), "exclude-labels", "Label exclusion selector (use an output filter instead)")

	f.StringVar(&c.level, "l", "", "Log level to show, one of [TRACE, DEBUG, INFO, WARNING, ERROR]")
	f.StringVar(&c.level, "level", "", "")

	c.backLogFlag = newIntValue(&c.params.Backlog)
	f.Var(c.backLogFlag, "n", "Show this many of the most recent lines and continue to append new ones")
	f.Var(c.backLogFlag, "lines", "")

	f.BoolVar(&c.params.Firehose, "firehose", false, "Show logs from all models")

	c.limitFlag = newIntValue(&c.params.Limit)
	f.Var(c.limitFlag, "limit", "Show this many of the most recent logs and then exit")

	f.BoolVar(&c.params.Replay, "replay", false, "Start at the beginning of the active log file")

	f.BoolVar(&c.noTail, "no-tail", false, "Show existing log messages and then exit")
	f.BoolVar(&c.tail, "tail", false, "Show existing log messages and continue to append new ones")
	f.BoolVar(&c.color, "color", false, "Force use of ANSI color codes")

	f.BoolVar(&c.utc, "utc", false, "Show times in UTC")
	f.BoolVar(&c.location, "location", false, "Show filename and line numbers")
	f.BoolVar(&c.date, "date", false, "Show dates as well as times")
	f.BoolVar(&c.ms, "ms", false, "Show times to millisecond precision")

	f.BoolVar(&c.retry, "retry", false, "Reopen a closed log stream")
	f.DurationVar(&c.retryDelay, "retry-delay", 1*time.Second, "Delay before reopening a closed log stream")

	c.out.AddFlags(f, "text", map[string]cmd.Formatter{
		"json": cmd.FormatJson,
		"text": c.writeText,
	})
}

func (c *debugLogCommand) Init(args []string) error {
	if c.level != "" {
		level, ok := loggo.ParseLevel(c.level)
		if !ok || level < loggo.TRACE || level > loggo.ERROR {
			return errors.Errorf("level value %q is not one of %q, %q, %q, %q, %q",
				c.level, loggo.TRACE, loggo.DEBUG, loggo.INFO, loggo.WARNING, loggo.ERROR)
		}
		c.params.Level = level
	}
	if c.tail && c.noTail {
		return errors.NotValidf("setting --tail and --no-tail")
	}
	if c.noTail && c.retry {
		return errors.NotValidf("setting --no-tail and --retry")
	}
	if c.noTail && c.backLogFlag.IsSet() {
		return errors.NotValidf("setting --no-tail and --lines")
	}
	if c.tail && c.limitFlag.IsSet() {
		return errors.NotValidf("setting --tail and --limit")
	}
	if c.limitFlag.IsSet() && c.backLogFlag.IsSet() {
		return errors.NotValidf("setting --limit and --lines")
	}
	if c.params.Replay && c.backLogFlag.IsSet() {
		return errors.NotValidf("setting --replay and --lines")
	}
	if c.retryDelay < 0 {
		return errors.NotValidf("negative retry delay")
	}
	if c.limitFlag.IsSet() {
		c.noTail = true
	}
	if c.backLogFlag.IsSet() {
		c.tail = true
	}
	if !c.backLogFlag.IsSet() && !c.limitFlag.IsSet() && !c.params.Replay {
		*c.backLogFlag.value = defaultLineCount
	}
	if c.utc {
		c.tz = time.UTC
	}
	if c.date {
		c.format = "2006-01-02 15:04:05"
	} else {
		c.format = "15:04:05"
	}
	if c.ms {
		c.format = c.format + ".000"
	}
	c.params.IncludeEntity = transform.Slice(c.params.IncludeEntity, c.parseEntity)
	c.params.ExcludeEntity = transform.Slice(c.params.ExcludeEntity, c.parseEntity)

	for _, label := range c.includeLabels {
		parts := strings.Split(label, "=")
		if len(parts) < 2 {
			return fmt.Errorf("include label key value %q %w", label, errors.NotValid)
		}
		if c.params.IncludeLabels == nil {
			c.params.IncludeLabels = make(map[string]string)
		}
		c.params.IncludeLabels[parts[0]] = parts[1]
	}
	for _, label := range c.excludeLabels {
		parts := strings.Split(label, "=")
		if len(parts) < 2 {
			return fmt.Errorf("exclude label key value %q %w", label, errors.NotValid)
		}
		if c.params.ExcludeLabels == nil {
			c.params.ExcludeLabels = make(map[string]string)
		}
		c.params.ExcludeLabels[parts[0]] = parts[1]
	}

	return cmd.CheckEmpty(args)
}

func (c *debugLogCommand) parseEntity(entity string) string {
	tag, err := names.ParseTag(entity)
	switch {
	case strings.Contains(entity, "*"):
		return entity
	case err == nil && (tag.Kind() == names.ApplicationTagKind || tag.Kind() == names.MachineTagKind || tag.Kind() == names.UnitTagKind):
		return tag.String()
	case names.IsValidMachine(entity):
		return names.NewMachineTag(entity).String()
	case names.IsValidUnit(entity):
		return names.NewUnitTag(entity).String()
	case names.IsValidApplication(entity):
		// If the user asks for --include nova-compute, we should give all
		// nova-compute units for IAAS models.
		return names.UnitTagKind + "-" + entity + "-*"
	default:
		logger.Warningf(context.TODO(), "%q was not recognised as a valid application, machine or unit name", entity)
		return entity
	}
}

// DebugLogAPI provides access to the client facade.
type DebugLogAPI interface {
	// WatchDebugLog streams debug log messages according to the specified
	// parameters.
	WatchDebugLog(ctx context.Context, params common.DebugLogParams) (<-chan common.LogMessage, error)
	// Close closes the API client.
	Close() error
}

var getDebugLogClient = func(ctx context.Context, c *debugLogCommand) (DebugLogAPI, error) {
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return debuglog.NewClient(root, logger), nil
}

var getDebugLogClientForAddresses = func(ctx context.Context, c *debugLogCommand, addresses []string) (DebugLogAPI, error) {
	root, err := c.NewAPIRootWithDialOpts(ctx, &api.DialOpts{
		DialTimeout: 5 * time.Second,
		Timeout:     30 * time.Second,
	}, addresses...)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return debuglog.NewClient(root, logger), nil
}

// ControllerDetailsAPI provides access to the high availability facade.
type ControllerDetailsAPI interface {
	// ControllerDetails returns details about all controllers known to the
	// client.
	ControllerDetails(ctx context.Context) (map[string]highavailability.ControllerDetails, error)

	// BestAPIVersion returns the best API version supported by the server.
	BestAPIVersion() int

	// Close closes the API client.
	Close() error
}

var getControllerDetailsClient = func(ctx context.Context, c *debugLogCommand) (ControllerDetailsAPI, error) {
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return highavailability.NewClient(root), nil
}

func isTerminal(f any) bool {
	file, ok := f.(*os.File)
	if !ok {
		return false
	}
	return isatty.IsTerminal(file.Fd())
}

type logFunc func([]corelogger.LogRecord) error

func (f logFunc) Log(r []corelogger.LogRecord) error {
	return f(r)
}

type warningLogger interface {
	Warningf(format string, args ...any)
}

func (c *debugLogCommand) getDebugLogClients(ctx context.Context, warningLogger warningLogger) ([]DebugLogAPI, error) {
	controllerClient, err := getControllerDetailsClient(ctx, c)
	if err != nil {
		return nil, errors.Annotatef(err, "getting controller addresses")
	}
	defer controllerClient.Close()

	// If we're connected to a HA facade that is less that 3, that indicates
	// that the controller details API is not supported, so we fall back to
	// using the address of the connected controller only.
	if controllerClient.BestAPIVersion() < 3 {
		return c.getDebugLogClient(ctx)
	}

	// We're connected to a HA controller that supports the controller details
	// API, so we can get the addresses of all controllers.
	controllers, err := controllerClient.ControllerDetails(ctx)
	if errors.Is(err, errors.NotSupported) {
		return c.getDebugLogClient(ctx)
	} else if err != nil {
		return nil, errors.Annotatef(err, "getting controller details")
	}

	var clients []DebugLogAPI
	for _, details := range controllers {
		client, err := getDebugLogClientForAddresses(ctx, c, details.APIEndpoints)
		if len(controllers) > 1 && errors.Is(err, api.ConnectionFailure) {
			warningLogger.Warningf("cannot connect to debug log client for controller %q at addresses %v: %v", details.ControllerID, details.APIEndpoints, err)
			continue
		} else if err != nil {
			return nil, errors.Annotatef(err, "getting debug log client for controller %q", details.ControllerID)
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func (c *debugLogCommand) getDebugLogClient(ctx context.Context) ([]DebugLogAPI, error) {
	client, err := getDebugLogClient(ctx, c)
	if err != nil {
		return nil, err
	}
	return []DebugLogAPI{client}, nil
}

// Run retrieves the debug log via the API.
func (c *debugLogCommand) Run(ctx *cmd.Context) error {
	if c.tail {
		c.params.NoTail = false
	} else if c.noTail {
		c.params.NoTail = true
	} else {
		// Set the default tail option to true if the caller is
		// using a terminal.
		c.params.NoTail = !isTerminal(ctx.Stdout)
	}

	// Get the controller debug-log clients to connect to.
	clients, err := c.getDebugLogClients(ctx, ctx)
	if err != nil {
		return err
	} else if len(clients) == 0 {
		return errors.New("no controller debug-log clients available; is bootstrap still in progress?")
	}
	defer func() {
		for _, client := range clients {
			_ = client.Close()
		}
	}()

	// The default log buffer size is 1 for a single controller
	// (stream log entries as they arrive).
	bufferSize := 1
	// If we are connecting to multiple controllers, adjust the buffer size so
	// that we have a chance of ordering incoming records by timestamp.
	// Replaying the logs will likely stream many initially so use a larger
	// buffer size to account for controllers having potentially divergent log
	// entry timestamps. This is best effort so it's ok if some log entries are
	// printed out of order. Ideally we'd have a variable flush timeout
	// depending on the rate of incoming messages but the buffered logger
	// doesn't support that.
	if len(clients) > 1 {
		if c.params.Replay || c.params.NoTail {
			bufferSize = 500
		} else {
			bufferSize = 5
		}
	}

	// Buffered log writer will batch log records and flush them either when the
	// buffer is full or after the specified time interval. This also allows to
	// remove duplicates when multiple controllers are streaming logs.
	buf := corelogger.NewBufferedLogWriter(logFunc(func(recs []corelogger.LogRecord) error {
		for _, r := range recs {
			_ = c.out.Write(ctx, &r)
		}
		return nil
	}), bufferSize, time.Second, clock.WallClock)

	pollCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Size of errors channel and wait group needs to match the number of debug
	// log streams.
	var (
		errs = make(chan error, len(clients))
		wg   sync.WaitGroup
	)
	for _, client := range clients {
		wg.Go(func() {
			errs <- c.streamLogs(pollCtx, client, buf)
		})
	}

	// Wait for the streams to exit.
	var pollErr error
loop:
	for {
		select {
		case <-ctx.Done():
			// If the context is done, flush the buffer and exit. We don't need
			// to wait for the streamers to exit and stop.
			_ = buf.Flush()
			return nil

		case pollErr = <-errs:
			// Exit on the first error.
			break loop
		}
	}

	// Cancel the message polling before flushing the buffer.
	cancel()
	wg.Wait()
	_ = buf.Flush()
	return pollErr
}

// streamLogs watches debug logs from the specified controller and logs any results
// into the supplied buffered logger. Any error is reported to the errors channel.
func (c *debugLogCommand) streamLogs(ctx context.Context, client DebugLogAPI, buf *corelogger.BufferedLogWriter) error {
	err := retry.Call(retry.CallArgs{
		Func: func() error {
			messages, err := client.WatchDebugLog(ctx, c.params)
			if err != nil {
				return err
			}

			for {
				msg, ok := <-messages
				if !ok {
					return ErrConnectionClosed
				}
				level, _ := corelogger.ParseLevelFromString(msg.Severity)
				logRecord := corelogger.LogRecord{
					ModelUUID: msg.ModelUUID,
					Time:      msg.Timestamp,
					Entity:    msg.Entity,
					Level:     level,
					Module:    msg.Module,
					Location:  msg.Location,
					Message:   msg.Message,
					Labels:    msg.Labels,
				}
				if err := buf.Log([]corelogger.LogRecord{logRecord}); err != nil {
					return err
				}
			}
		},
		IsFatalError: func(err error) bool {
			if !c.retry {
				return true
			}
			if errors.Is(err, ErrConnectionClosed) {
				return false
			}
			return true
		},
		NotifyFunc: func(err error, attempt int) {
			logger.Debugf(ctx, "retrying to connect to debug log")
		},
		Attempts: -1,
		Clock:    clock.WallClock,
		Delay:    c.retryDelay,
		Stop:     ctx.Done(),
	})

	// Ensure that any sentinel ErrConnectionClosed errors are not shown to the
	// user. As this is a synthetic error that is used to signal that the
	// connection is retried, we don't want to show this to the user.
	if errors.Is(err, ErrConnectionClosed) {
		err = nil
	}

	// Unwrap the retry call error trace for all errors. We don't want to show
	// that to the user as part of the error message.
	return errors.Cause(err)
}

// ErrConnectionClosed is a sentinel error used to signal that the connection
// is closed.
var ErrConnectionClosed = errors.ConstError("connection closed")

// SeverityColor maps log severity levels to ansiterm color contexts.
var SeverityColor = map[corelogger.Level]*ansiterm.Context{
	corelogger.TRACE:   ansiterm.Foreground(ansiterm.Default),
	corelogger.DEBUG:   ansiterm.Foreground(ansiterm.Green),
	corelogger.INFO:    ansiterm.Foreground(ansiterm.BrightBlue),
	corelogger.WARNING: ansiterm.Foreground(ansiterm.Yellow),
	corelogger.ERROR:   ansiterm.Foreground(ansiterm.BrightRed),
	corelogger.CRITICAL: {
		Foreground: ansiterm.White,
		Background: ansiterm.Red,
	},
}

func (c *debugLogCommand) writeText(w io.Writer, v any) error {
	if c.tw == nil {
		c.tw = ansiterm.NewWriter(w)
		if c.color {
			c.tw.SetColorCapable(true)
		}
	}
	r, ok := v.(*corelogger.LogRecord)
	if !ok {
		return fmt.Errorf("expected log message of type %T, got %t", common.LogMessage{}, v)
	}
	ts := r.Time.In(c.tz).Format(c.format)
	if c.params.Firehose {
		fmt.Fprintf(w, "%s: ", r.ModelUUID)
	}
	fmt.Fprintf(w, "%s: %s ", r.Entity, ts)
	SeverityColor[r.Level].Fprint(c.tw, r.Level.String())
	fmt.Fprintf(w, " %s ", r.Module)
	if c.location {
		loggocolor.LocationColor.Fprintf(c.tw, "%s ", r.Location)
	}
	if len(r.Labels) > 0 {
		var labelsOut []string
		for k, v := range r.Labels {
			labelsOut = append(labelsOut, fmt.Sprintf("%s:%s", k, v))
		}
		fmt.Fprintf(w, "%v ", strings.Join(labelsOut, ","))
	}
	fmt.Fprintln(c.tw, r.Message)
	return nil
}

// intValue implements gnuflag.Value for an int value that can be set
// to differentiate user input value from default value.
type intValue struct {
	value *uint
	isSet bool
}

func newIntValue(val *uint) *intValue {
	return &intValue{
		value: val,
	}
}

// Implements gnuflag.Value Set.
func (v *intValue) Set(s string) error {
	val, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid value %q for uint flag", s)
	}
	// Check if val > max value of uint
	if val > uint64(^uint(0)) {
		return fmt.Errorf("value %q exceeds maximum value", s)
	}
	*v.value = uint(val) // Convert to uint
	v.isSet = true
	return nil
}

// Implements gnuflag.Value String.
func (v *intValue) String() string {
	if v == nil || v.value == nil {
		return ""
	}
	return fmt.Sprint(*v.value)
}

// Returns true if the value has been set.
func (v *intValue) IsSet() bool {
	return v.isSet
}
