package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"path/filepath"

	"github.com/VohraAK/hashsync/internal/engine"
	"github.com/VohraAK/hashsync/internal/logger"
	"github.com/VohraAK/hashsync/internal/merkle"
	"github.com/VohraAK/hashsync/internal/watcher"
)

func main() {
	logger.Init()

	fpath := "./test-dir"
	fpathAbs, err := filepath.Abs(fpath)
	if err != nil {
		slog.Error("error in getting abs",
			slog.String("error", err.Error()),
		)
		return
	}

	t, err := merkle.BuildTree(fpathAbs)
	if err != nil {
		slog.Error("could not create tree",
			slog.String("path", fpathAbs),
			slog.String("error", err.Error()),
		)
		return
	}

	w, err := watcher.New(fpathAbs, time.Millisecond*300)
	if err != nil {
		slog.Error("could not create watcher",
			slog.String("path", fpathAbs),
			slog.String("error", err.Error()),
		)
		return
	}
	defer w.Close()

	sigChan := make(chan os.Signal, 1)

	// relay interrupts to the chan
	signal.Notify(sigChan, syscall.SIGTERM, syscall.SIGINT)

	go engine.Run(t, w)

	// block main goroutine until signal rcvd
	// main will return, closing watcher
	sig := <-sigChan
	slog.Debug("received end signal",
		slog.String("signal", sig.String()),
	)
}
