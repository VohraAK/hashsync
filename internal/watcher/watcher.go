package watcher

import (
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Watcher struct {
	fsw    *fsnotify.Watcher
	out    chan string            // debounced paths for engine
	timers map[string]*time.Timer // timers per dirty path
	mu     sync.Mutex
	delay  time.Duration
	done   chan struct{}
}

// New creates a Watcher over rootPath. It watches rootPath and every
// directory below it.
func New(rootPath string, delay time.Duration) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("could not create fsnotify watcher: %w", err)
	}

	// walk root and add every directory
	err = filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == rootPath {
				return err
			}
			slog.Debug("skipping unreadable path",
				slog.String("path", path),
				slog.String("error", err.Error()))
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if err := fsw.Add(path); err != nil {
			slog.Warn("could not watch directory",
				slog.String("path", path),
				slog.String("error", err.Error()))
		}
		return nil
	})
	if err != nil {
		fsw.Close()
		return nil, fmt.Errorf("could not walk %s: %w", rootPath, err)
	}

	w := &Watcher{
		fsw:    fsw,
		out:    make(chan string),
		timers: make(map[string]*time.Timer),
		delay:  delay,
		done:   make(chan struct{}),
	}
	go w.run()
	return w, nil
}

// run selects over Events, Errors and done, logging each event for now.
func (w *Watcher) run() {
	for {
		select {
		case event, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			slog.Debug("fs event",
				slog.String("path", event.Name),
				slog.String("op", event.Op.String()))
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			slog.Error("fs watcher error", slog.String("error", err.Error()))
		case <-w.done:
			return
		}
	}
}

// Close stops the event loop and releases the fsnotify watcher.
func (w *Watcher) Close() error {
	close(w.done)
	return w.fsw.Close()
}