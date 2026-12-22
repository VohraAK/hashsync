package watcher

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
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

func New(rootPath string, delay time.Duration) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("could not create fsnotify watcher: %w", err)
	}

	w := &Watcher{
		fsw:    fsw,
		out:    make(chan string),
		timers: make(map[string]*time.Timer),
		delay:  delay,
		done:   make(chan struct{}),
	}

	// walk root and add every directory
	if err := w.addTree(rootPath); err != nil {
		fsw.Close()
		return nil, fmt.Errorf("could not walk %s: %w", rootPath, err)
	}

	go w.run()

	return w, nil
}

func (w *Watcher) addTree(rootPath string) error {
	return filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == rootPath {
				return err // root erroe, abandon the walk altogether
			}

			slog.Debug("skipping unreadable path",
				slog.String("path", path),
				slog.String("error", err.Error()))

			return nil
		}

		if !d.IsDir() {
			return nil // skip files
		}

		if err := w.fsw.Add(path); err != nil {
			slog.Warn("could not watch directory",
				slog.String("path", path),
				slog.String("error", err.Error()))
		}

		return nil
	})
}

// timerCallback runs after debounce timer expires
// deletes timer, sends path
// callback runs in its own goroutine
func (w *Watcher) timerCallback(path string) {
	w.mu.Lock()
	delete(w.timers, path)
	w.mu.Unlock()

	select {
	case <-w.done:
		return

	case w.out <- path:
		slog.Debug("debounce",
			slog.String("path", path))
	}
}

// run selects over Events, Errors and done
func (w *Watcher) run() {
	for {
		select {
		case event, ok := <-w.fsw.Events:
			if !ok {
				return
			}

			// new event
			slog.Debug("fs event",
				slog.String("path", event.Name),
				slog.String("op", event.Op.String()))

			// if new event is create folder, add to watcher
			if event.Op.Has(fsnotify.Create) {
				info, err := os.Stat(event.Name)
				if err != nil {
					slog.Debug("created path gone before stat",
						slog.String("path", event.Name),
						slog.String("error", err.Error()))
				} else if info.IsDir() {
					// watch new folder and its subfolders
					w.addTree(event.Name)
				}
			}

			// update assoc. timer for path
			w.mu.Lock()

			// make one if doesnt exist
			timer, ok := w.timers[event.Name]

			if !ok {
				timer = time.AfterFunc(w.delay, func() {
					w.timerCallback(event.Name)
				})
				w.timers[event.Name] = timer
			} else {
				timer.Reset(w.delay)
			}

			w.mu.Unlock()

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

func (w *Watcher) Events() <-chan string {
	return w.out
}

func (w *Watcher) Done() <-chan struct{} {
	return w.done
}

// close done, clear timers, close fsw watcher
func (w *Watcher) Close() error {
	close(w.done)

	// stop all timers, clear map
	w.mu.Lock()
	for _, timer := range w.timers {
		timer.Stop()
	}
	clear(w.timers)
	w.mu.Unlock()

	return w.fsw.Close()
}
