package main

import (
	"log/slog"
	// "os"

	// "github.com/VohraAK/hashsync/internal/logger"
	// "github.com/VohraAK/hashsync/internal/merkle"
	"path/filepath"
	"log"
	"github.com/fsnotify/fsnotify"
)

func main() {
// 
// 	logger.Init()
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

// // Create new watcher.
    watcher, err := fsnotify.NewWatcher()
    if err != nil {
        log.Fatal(err)
    }
    defer watcher.Close()

    // Start listening for events.
    go func() {
        for {
            select {
	            case event, ok := <-watcher.Events:
	                if !ok {
	                    return
	                }
	                log.Println("event:", event)
	                if event.Has(fsnotify.Write) {
	                    log.Println("modified file:", event.Name)
	                }
	            case err, ok := <-watcher.Errors:
	                if !ok {
	                    return
	                }
	                log.Println("error:", err)
            }
        }
    }()

    // Add a path.
    fpath := "./test-dir"
    fpathAbs, err := filepath.Abs(fpath)
    if err != nil {
  		slog.Error("error in getting abs",
 			slog.String("error", err.Error()),
  		)
    }
    
    err = watcher.Add(fpathAbs)
    if err != nil {
        log.Fatal(err)
    }

    // Block main goroutine forever.
    <-make(chan struct{})
}
