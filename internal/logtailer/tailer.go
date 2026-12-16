// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package logtailer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/juju/errors"
	"github.com/vallerion/rscanner"
	"gopkg.in/tomb.v2"

	corelogger "github.com/juju/juju/core/logger"
	internallogger "github.com/juju/juju/internal/logger"
)

var logger = internallogger.GetLogger("logger.tailer")

// LogTailer allows for retrieval of Juju's logs.
// It first returns any matching already recorded logs and
// then waits for additional matching logs as they appear.
type LogTailer interface {
	// Logs returns the channel through which the LogTailer returns Juju logs.
	// It will be closed when the tailer stops.
	Logs() <-chan corelogger.LogRecord

	// Dying returns a channel which will be closed as the LogTailer stops.
	Dying() <-chan struct{}

	// Kill implements worker.Kill.
	Kill()

	// Wait implements worker.Wait.
	Wait() error
}

// LogTailerParams specifies the filtering a LogTailer should
// apply to log records in order to decide which to return.
type LogTailerParams struct {
	StartTime     time.Time
	MinLevel      corelogger.Level
	InitialLines  int
	Firehose      bool
	NoTail        bool
	IncludeEntity []string
	ExcludeEntity []string
	IncludeModule []string
	ExcludeModule []string
	IncludeLabels map[string]string
	ExcludeLabels map[string]string
	FromTheStart  bool
}

// maxInitialLines limits the number of documents we will load into memory
// so that we can iterate them in the correct order.
var maxInitialLines = 10000

// NewLogTailer returns a LogTailer which returns lines from a
// log file and filters according to the parameters given.
func NewLogTailer(
	modelUUID string,
	logFile string, params LogTailerParams,
) (LogTailer, error) {
	t := &logTailer{
		modelUUID:       modelUUID,
		params:          params,
		logCh:           make(chan corelogger.LogRecord),
		maxInitialLines: maxInitialLines,
		logFile:         logFile,
	}
	t.tomb.Go(func() error {
		defer close(t.logCh)
		err := t.loop()
		return errors.Cause(err)
	})
	return t, nil
}

type logTailer struct {
	tomb            tomb.Tomb
	modelUUID       string
	params          LogTailerParams
	logCh           chan corelogger.LogRecord
	lastTime        time.Time
	maxInitialLines int

	logFile string
}

// Logs implements the LogTailer interface.
func (t *logTailer) Logs() <-chan corelogger.LogRecord {
	return t.logCh
}

// Dying implements the LogTailer interface.
func (t *logTailer) Dying() <-chan struct{} {
	return t.tomb.Dying()
}

// Kill implements worker.Kill.
func (t *logTailer) Kill() {
	t.tomb.Kill(nil)
}

// Wait implements worker.Wait.
func (t *logTailer) Wait() error {
	return t.tomb.Wait()
}

func (t *logTailer) loop() error {
	var offset int64
	if t.params.InitialLines > 0 && !t.params.FromTheStart {
		var err error
		offset, err = t.processInitialLines()
		if err != nil {
			return err
		}
	}
	return t.tailFile(offset)
}

func (t *logTailer) processInitialLines() (int64, error) {
	if t.params.InitialLines > t.maxInitialLines {
		return -1, errors.Errorf("too many lines requested (%d) maximum is %d",
			t.params.InitialLines, maxInitialLines)
	}

	f, err := os.Open(t.logFile)
	if err != nil {
		return -1, errors.Annotatef(err, "opening file %q", t.logFile)
	}
	defer func() {
		_ = f.Close()
	}()

	seekTo, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return -1, errors.Trace(err)
	}
	fs, err := f.Stat()
	if err != nil {
		return -1, errors.Trace(err)
	}
	scanner := rscanner.NewScanner(f, fs.Size())

	queue := make([]corelogger.LogRecord, t.params.InitialLines)
	cur := t.params.InitialLines

	var failures int
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) == 0 {
			continue
		}
		rec, err := logLineToRecord(t.modelUUID, line)
		if err != nil {
			if failures == 0 {
				logger.Warningf(context.Background(), "log deserialization failed, %v", err)
			}
			failures++
			continue
		}

		if failures > 1 {
			logger.Debugf(context.Background(), "total of %d log serialisation errors", failures)
		}
		failures = 0

		if !t.includeRecord(rec) {
			continue
		}
		select {
		case <-t.tomb.Dying():
			return -1, tomb.ErrDying
		default:
		}
		cur--
		queue[cur] = rec
		if cur == 0 {
			break
		}
	}
	if failures > 1 {
		logger.Debugf(context.Background(), "total of %d log serialisation errors", failures)
	}
	if err := scanner.Err(); err != nil {
		return -1, errors.Trace(err)
	}

	// We loaded the queue in reverse order, truncate it to just the actual
	// contents, and then return them in the correct order.
	queue = queue[cur:]
	for _, rec := range queue {
		select {
		case <-t.tomb.Dying():
			return -1, tomb.ErrDying
		case t.logCh <- rec:
			t.lastTime = rec.Time
		}
	}
	return seekTo, nil
}

func (t *logTailer) tailFile(offset int64) error {
	follow := !t.params.NoTail
	var changed <-chan struct{}
	if follow {
		// Watch before opening, so no write after the open is missed.
		fw, err := watchFile(t.logFile)
		if err != nil {
			return errors.Trace(err)
		}
		defer fw.Close()
		changed = fw.changed
	}

	f, err := t.openFile(changed)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
	}()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return errors.Trace(err)
	}

	// If we get a deserialisation error, write out the first failure,
	// but don't write out any additional errors until we either hit
	// a good value, or end the method.
	var failures int
	r := bufio.NewReader(f)
	var partial []byte
	for {
		if err := t.readLines(r, &partial, &failures); err != nil {
			return err
		}
		if !follow {
			return t.processLine(partial, &failures)
		}

		next, truncated, err := t.checkReplaced(f)
		if err != nil {
			return err
		}
		if next != nil {
			// Lines can land in the old file until the rename and its last
			// partial line will never complete, so drain it before switching.
			if err := t.readLines(r, &partial, &failures); err != nil {
				_ = next.Close()
				return err
			}
			if err := t.processLine(partial, &failures); err != nil {
				_ = next.Close()
				return err
			}
			partial = partial[:0]
			_ = f.Close()
			f = next
			r.Reset(f)
			continue
		}
		if truncated {
			partial = partial[:0]
			r.Reset(f)
			continue
		}

		select {
		case <-t.tomb.Dying():
			return tomb.ErrDying
		case <-changed:
		}
	}
}

// openFile waits for a missing file when following, as hpcloud/tail's ReOpen
// did, since a stream can start between a rotation's rename and create.
func (t *logTailer) openFile(changed <-chan struct{}) (*os.File, error) {
	for {
		f, err := os.Open(t.logFile)
		if err == nil {
			return f, nil
		}
		if changed == nil || !os.IsNotExist(err) {
			return nil, errors.Annotatef(err, "opening file %q", t.logFile)
		}
		select {
		case <-t.tomb.Dying():
			return nil, tomb.ErrDying
		case <-changed:
		}
	}
}

// readLines leaves an unterminated last line in partial.
func (t *logTailer) readLines(r *bufio.Reader, partial *[]byte, failures *int) error {
	for {
		b, err := r.ReadBytes('\n')
		*partial = append(*partial, b...)
		if err == io.EOF {
			return nil
		} else if err != nil {
			return errors.Trace(err)
		}
		if err := t.processLine(*partial, failures); err != nil {
			return err
		}
		*partial = (*partial)[:0]
	}
}

// checkReplaced opens the rotated-in file, or rewinds f and reports true if it shrank.
func (t *logTailer) checkReplaced(f *os.File) (*os.File, bool, error) {
	pathInfo, err := os.Stat(t.logFile)
	if os.IsNotExist(err) {
		// Renamed but not yet recreated; its creation wakes us again.
		return nil, false, nil
	} else if err != nil {
		return nil, false, errors.Trace(err)
	}
	fileInfo, err := f.Stat()
	if err != nil {
		return nil, false, errors.Trace(err)
	}
	if !os.SameFile(pathInfo, fileInfo) {
		next, err := os.Open(t.logFile)
		if err != nil {
			return nil, false, errors.Annotatef(err, "reopening file %q", t.logFile)
		}
		return next, false, nil
	}
	pos, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, false, errors.Trace(err)
	}
	if fileInfo.Size() >= pos {
		return nil, false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, errors.Trace(err)
	}
	return nil, true, nil
}

func (t *logTailer) processLine(line []byte, failures *int) error {
	line = bytes.TrimRight(line, "\n")
	if len(line) == 0 {
		return nil
	}

	rec, err := logLineToRecord(t.modelUUID, string(line))
	if err != nil {
		if *failures == 0 {
			logger.Warningf(context.Background(), "log deserialization failed, %v", err)
		}
		*failures++
		return nil
	}

	if *failures > 1 {
		logger.Debugf(context.Background(), "total of %d log serialisation errors", *failures)
	}
	*failures = 0

	if !t.includeRecord(rec) {
		return nil
	}
	select {
	case <-t.tomb.Dying():
		return tomb.ErrDying
	case t.logCh <- rec:
	}
	return nil
}

func (t *logTailer) includeRecord(rec corelogger.LogRecord) bool {
	// If it's not firehose we need to check the model UUID.
	if !t.params.Firehose && rec.ModelUUID != t.modelUUID {
		return false
	}
	if rec.Time.Before(t.params.StartTime) {
		return false
	}
	if rec.Level < t.params.MinLevel {
		return false
	}
	if len(t.params.IncludeEntity) > 0 {
		match, err := regexp.MatchString(makeEntityPattern(t.params.IncludeEntity), rec.Entity)
		if !match || err != nil {
			return false
		}
	}
	if len(t.params.ExcludeEntity) > 0 {
		match, err := regexp.MatchString(makeEntityPattern(t.params.ExcludeEntity), rec.Entity)
		if match || err != nil {
			return false
		}
	}
	if len(t.params.IncludeModule) > 0 {
		match, err := regexp.MatchString(makeModulePattern(t.params.IncludeModule), rec.Module)
		if !match || err != nil {
			return false
		}
	}
	if len(t.params.ExcludeModule) > 0 {
		match, err := regexp.MatchString(makeModulePattern(t.params.ExcludeModule), rec.Module)
		if match || err != nil {
			return false
		}
	}
	if len(t.params.IncludeLabels) > 0 {
		anyMatch := false
		for k, v := range t.params.IncludeLabels {
			if val, ok := rec.Labels[k]; ok && v == val {
				anyMatch = true
				break
			}
		}
		if !anyMatch {
			return false
		}
	}
	if len(t.params.ExcludeLabels) > 0 {
		anyMatch := false
		for k, v := range t.params.IncludeLabels {
			if val, ok := rec.Labels[k]; ok && v == val {
				anyMatch = true
				break
			}
		}
		if anyMatch {
			return false
		}
	}
	return true
}

func makeEntityPattern(entities []string) string {
	var patterns []string
	for _, entity := range entities {
		// Convert * wildcard to the regex equivalent. This is safe
		// because * never appears in entity names. Escape any other regex.
		escaped := regexp.QuoteMeta(entity)
		unescapedWildcards := strings.Replace(escaped, regexp.QuoteMeta("*"), ".*", -1)
		patterns = append(patterns, unescapedWildcards)
	}
	return `^(` + strings.Join(patterns, "|") + `)$`
}

func makeModulePattern(modules []string) string {
	var patterns []string
	for _, module := range modules {
		patterns = append(patterns, regexp.QuoteMeta(module))
	}
	return `^(` + strings.Join(patterns, "|") + `)(\..+)?$`
}

func logLineToRecord(modelUUID string, line string) (corelogger.LogRecord, error) {
	var result corelogger.LogRecord
	err := json.Unmarshal([]byte(line), &result)
	return result, err
}
