package main

import (
	"log/slog"
	"time"

	"path/filepath"

	"github.com/VohraAK/hashsync/internal/logger"
	// "github.com/VohraAK/hashsync/internal/merkle"
	"github.com/VohraAK/hashsync/internal/watcher"
	
)

func main() {
	//
		logger.Init()
	//
	// 	fpath := "./test-dir"
	//
	// 	file, err := os.Open(fpath)
	//
	// 	if err != nil {
	// 		slog.Error("could not read file",
	// 			slog.String("error", err.Error()),
	// 		)
	// 	}
	//
	// 	defer file.Close()
	//
	// 	root, err := merkle.BuildTree(fpath)
	// 	if err != nil {
	// 		slog.Error("error in building tree",
	// 			slog.String("error", err.Error()),
	// 		)
	// 		return
	// 	}
	//
	// 	root.Dump()
	fpath := "./test-dir"
	fpathAbs, err := filepath.Abs(fpath)
	if err != nil {
		slog.Error("error in getting abs",
			slog.String("error", err.Error()),
		)
	}
	w, err := watcher.New(fpathAbs, time.Millisecond * 2000)
	if err != nil {
		slog.Error("could not create watcher",
			slog.String("path", fpathAbs),
				slog.String("error", err.Error()),
		)
		return
	}

	paths := w.Events()

	for path := range paths {
		slog.Debug("event path",
			slog.String("path", path),
		)
	}
}