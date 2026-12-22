package engine

import (
	// "fmt"
	"errors"
	"io/fs"
	"log/slog"
	"os"

	"github.com/VohraAK/hashsync/internal/merkle"
	"github.com/VohraAK/hashsync/internal/watcher"
)

// match state of tree with the given path
func handle(t *merkle.Tree, path string) {
	// stat path
	info, statErr := os.Stat(path)

	if statErr != nil {
		// check nature of statErr
		// if path does not exist, check tree if delete is needed
		if errors.Is(statErr, fs.ErrNotExist) {
			found, hasErr := t.Has(path)

			if hasErr != nil {
				slog.Debug("path absent from tree",
					slog.String("path", path),
					slog.String("error", hasErr.Error()),
				)
			}

			if found {
				// found in tree but not on disk -> delete
				_, err := t.Delete(path)
				if err != nil {
					slog.Error("could not delete path in tree!",
						slog.String("path", path),
						slog.String("error", err.Error()),
					)
				} else {
					slog.Info("deleted",
						slog.String("path", path),
					)
				}
			}
			return

		} else {
			// can't tell, ignore and return
			slog.Warn("cannot decide action",
				slog.String("path", path),
			)
			return
		}
	}

	// no stat error -> path exists on disk
	// check tree
	found, hasErr := t.Has(path)

	// hasErr only set when found is false
	if found {
		wasDir, typeErr := t.IsDir(path)
		if typeErr != nil {
			slog.Error("tree path error",
				slog.String("path", path),
				slog.String("error", typeErr.Error()),
			)
			return
		}

		// file and folder swapped under the same name -> replace the node
		if wasDir != info.IsDir() {
			if _, deleteErr := t.Delete(path); deleteErr != nil {
				slog.Error("could not delete path in tree!",
					slog.String("path", path),
					slog.String("error", deleteErr.Error()),
				)
				return
			}

			if _, insertErr := t.Insert(path); insertErr != nil {
				slog.Error("insert error",
					slog.String("path", path),
					slog.String("error", insertErr.Error()),
				)
				return
			}

			slog.Info("replaced",
				slog.String("path", path),
			)
			return
		}

		// update if not folder
		if !info.IsDir() {
			_, updateErr := t.Update(path)
			if updateErr != nil {
				slog.Error("update error",
					slog.String("path", path),
					slog.String("error", updateErr.Error()),
				)
				return
			}

			slog.Info("updated",
				slog.String("path", path),
			)

		} else {
			slog.Debug("skipping folder update",
				slog.String("path", path),
			)
		}
	} else {
		// not found, check err
		if hasErr != nil {
			slog.Error("tree path error",
				slog.String("path", path),
				slog.String("error", hasErr.Error()),
			)
		} else {
			_, insertErr := t.Insert(path)
			if insertErr != nil {
				slog.Error("insert error",
					slog.String("path", path),
					slog.String("error", insertErr.Error()),
				)
				return
			}

			slog.Info("inserted",
				slog.String("path", path),
			)
		}
	}
}

// takes in events from the watcher and matches state on the tree
func Run(t *merkle.Tree, w *watcher.Watcher) {
	if t == nil {
		slog.Error("tree is nil!")
		return
	}
	if w == nil {
		slog.Error("watcher is nil!")
		return
	}

	// handle debounced paths from w.Events()
	for {
		select {
		case path := <-w.Events():
			handle(t, path)
		case <-w.Done():
			return
		}
	}

}
