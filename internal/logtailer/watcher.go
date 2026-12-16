// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package logtailer

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/juju/errors"
)

// dirWatchers shares one fsnotify watcher per directory across all tailers.
var dirWatchers = struct {
	mu       sync.Mutex
	watchers map[string]*dirWatcher
}{watchers: make(map[string]*dirWatcher)}

type dirWatcher struct {
	dir     string
	watcher *fsnotify.Watcher
	// subs is guarded by dirWatchers.mu.
	subs map[*fileWatch]struct{}
}

// fileWatch signals are coalesced, so re-read the file rather than count them.
type fileWatch struct {
	dw      *dirWatcher
	name    string
	changed chan struct{}
}

func watchFile(path string) (*fileWatch, error) {
	dir, name := filepath.Dir(path), filepath.Base(path)

	dirWatchers.mu.Lock()
	defer dirWatchers.mu.Unlock()

	dw, ok := dirWatchers.watchers[dir]
	if !ok {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			return nil, errors.Trace(err)
		}
		if err := w.Add(dir); err != nil {
			_ = w.Close()
			return nil, errors.Annotatef(err, "watching %q", dir)
		}
		dw = &dirWatcher{dir: dir, watcher: w, subs: make(map[*fileWatch]struct{})}
		dirWatchers.watchers[dir] = dw
		go dw.loop()
	}
	fw := &fileWatch{dw: dw, name: name, changed: make(chan struct{}, 1)}
	dw.subs[fw] = struct{}{}
	return fw, nil
}

func (fw *fileWatch) Close() {
	dirWatchers.mu.Lock()
	defer dirWatchers.mu.Unlock()

	delete(fw.dw.subs, fw)
	if len(fw.dw.subs) == 0 && dirWatchers.watchers[fw.dw.dir] == fw.dw {
		delete(dirWatchers.watchers, fw.dw.dir)
		_ = fw.dw.watcher.Close()
	}
}

func (fw *fileWatch) notify() {
	select {
	case fw.changed <- struct{}{}:
	default:
	}
}

func (dw *dirWatcher) loop() {
	for {
		select {
		case ev, ok := <-dw.watcher.Events:
			if !ok {
				return
			}
			dw.notify(filepath.Base(ev.Name))
		case err, ok := <-dw.watcher.Errors:
			if !ok {
				return
			}
			// Errors such as a queue overflow can drop events, so wake every tailer.
			logger.Warningf(context.Background(), "watching %q: %v", dw.dir, err)
			dw.notify("")
		}
	}
}

func (dw *dirWatcher) notify(name string) {
	dirWatchers.mu.Lock()
	defer dirWatchers.mu.Unlock()

	for fw := range dw.subs {
		if name == "" || fw.name == name {
			fw.notify()
		}
	}
}
