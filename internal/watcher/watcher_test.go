package watcher

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// debounce delay used by every test.
	testDelay = 50 * time.Millisecond

	// upper bound for "something must happen" waits. Only reached on failure.
	eventTimeout = 3 * time.Second

	// quietWindow: proving an event does NOT arrive can only be done by
	// waiting. Several multiples of testDelay so a late timer would have fired.
	quietWindow = 6 * testDelay

	// settleAfterClose: a timer armed by run() racing with Close() fires within
	// testDelay of Close. Wait longer than that before judging what arrived.
	settleAfterClose = 4 * testDelay

	// closeTimeout: Close() must return well inside this.
	closeTimeout = 2 * time.Second

	// pollInterval: granularity for polling white-box state (timers map,
	// goroutine count). No channel exists to wait on for those.
	pollInterval = 2 * time.Millisecond

	// burstSize: attribute-only touches fired back to back in test A.
	burstSize = 50

	// loadFiles: files hammered in test B. More than one so that, if Close()
	// failed to Stop pending timers, several paths would be pending and more
	// than the single tolerated in-flight path would leak out afterwards.
	loadFiles = 16

	// minTouchesBeforeClose: Close() is called after this many touches.
	minTouchesBeforeClose = 200

	// goroutineTolerance: slack for runtime/test-harness goroutines.
	goroutineTolerance = 1
)

// makeFiles creates n files in dir, before any watcher exists.
func makeFiles(t *testing.T, dir string, n int) []string {
	t.Helper()
	files := make([]string, n)
	for i := range files {
		files[i] = filepath.Join(dir, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(files[i], []byte("x"), 0o644); err != nil {
			t.Fatalf("create file: %v", err)
		}
	}
	return files
}

// touch changes only the file's timestamps (CHMOD event on kqueue).
// Chtimes is used instead of an append on purpose: on macOS an append yields
// WRITE and then a trailing CHMOD about 1s later, which would arrive after the
// debounce window and show up as a spurious second emission. Chtimes yields
// CHMOD only, so one burst is one quiet-period and one emission.
func touch(path string, i int) error {
	ts := time.Unix(1_700_000_000, 0).Add(time.Duration(i) * time.Second)
	return os.Chtimes(path, ts, ts)
}

// startDrain forwards Events() into a buffered channel. stop ends the
// goroutine (out is never closed by the Watcher) and waits for it to exit.
func startDrain(w *Watcher) (<-chan string, func()) {
	got := make(chan string, 1024)
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case p := <-w.Events():
				select {
				case got <- p:
				default: // buffer full: drop, test only cares about counts near zero
				}
			case <-quit:
				return
			}
		}
	}()
	return got, sync.OnceFunc(func() { close(quit); wg.Wait() })
}

// waitFor polls cond until true or timeout.
func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(pollInterval)
	}
	return true
}

// Test A: a burst of events on one path is debounced into one emission.
func TestDebounceCoalescesBurst(t *testing.T) {
	dir := t.TempDir()
	files := makeFiles(t, dir, 1)

	w, err := New(dir, testDelay)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	got, stop := startDrain(w)
	t.Cleanup(stop)

	for i := range burstSize {
		if err := touch(files[0], i); err != nil {
			t.Fatalf("touch: %v", err)
		}
	}

	var emitted []string
	select {
	case p := <-got:
		emitted = append(emitted, p)
	case <-time.After(eventTimeout):
		t.Fatalf("no event within %v after burst", eventTimeout)
	}

	// Anything further is a failed coalesce (or a stray trailing event).
	quiet := time.After(quietWindow)
collect:
	for {
		select {
		case p := <-got:
			emitted = append(emitted, p)
		case <-quiet:
			break collect
		}
	}

	if len(emitted) != 1 {
		t.Fatalf("burst of %d touches emitted %d times, want 1: %v", burstSize, len(emitted), emitted)
	}
	if emitted[0] != files[0] {
		t.Errorf("emitted %q, want %q", emitted[0], files[0])
	}
}

// Test B: Close() while events are streaming in.
func TestCloseUnderLoad(t *testing.T) {
	dir := t.TempDir()
	files := makeFiles(t, dir, loadFiles)

	goroutinesBefore := runtime.NumGoroutine()

	w, err := New(dir, testDelay)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Close twice panics, so everything funnels through one Once.
	var closeOnce sync.Once
	var closeErr error
	closeW := func() error {
		closeOnce.Do(func() { closeErr = w.Close() })
		return closeErr
	}
	t.Cleanup(func() { _ = closeW() })

	got, stopDrain := startDrain(w)
	t.Cleanup(stopDrain)

	// Toucher: tight loop until told to stop.
	stopTouch := make(chan struct{})
	ready := make(chan struct{})
	var touches atomic.Int64
	var touchWG sync.WaitGroup
	touchWG.Add(1)
	go func() {
		defer touchWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stopTouch:
				return
			default:
			}
			if err := touch(files[i%len(files)], i); err != nil {
				t.Errorf("touch: %v", err)
				return
			}
			if touches.Add(1) == minTouchesBeforeClose {
				close(ready)
			}
		}
	}()
	stopToucher := sync.OnceFunc(func() { close(stopTouch); touchWG.Wait() })
	t.Cleanup(stopToucher)

	select {
	case <-ready:
	case <-time.After(eventTimeout):
		t.Fatalf("toucher never reached %d touches", minTouchesBeforeClose)
	}

	// Precondition: every path has a pending debounce timer, so Close really
	// happens with live timers and a busy run() loop.
	if !waitFor(eventTimeout, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.timers) == len(files)
	}) {
		w.mu.Lock()
		n := len(w.timers)
		w.mu.Unlock()
		t.Fatalf("pending timers never reached %d (have %d)", len(files), n)
	}

	// Discard anything emitted before Close (a stalled toucher could allow it).
	for drained := false; !drained; {
		select {
		case <-got:
		default:
			drained = true
		}
	}

	// Close mid-burst, with a timeout and panic capture.
	type closeResult struct {
		err      error
		panicked any
	}
	res := make(chan closeResult, 1)
	go func() {
		var r closeResult
		defer func() {
			if p := recover(); p != nil {
				r.panicked = p
			}
			res <- r
		}()
		r.err = closeW()
	}()
	select {
	case r := <-res:
		if r.panicked != nil {
			t.Fatalf("Close panicked: %v", r.panicked)
		}
		if r.err != nil {
			t.Errorf("Close returned error: %v", r.err)
		}
	case <-time.After(closeTimeout):
		t.Fatalf("Close did not return within %v", closeTimeout)
	}

	// Close must leave the mutex free (not still held).
	locked := make(chan struct{})
	go func() {
		w.mu.Lock()
		close(locked)
		w.mu.Unlock()
	}()
	select {
	case <-locked:
	case <-time.After(closeTimeout):
		t.Fatalf("mutex still held %v after Close returned", closeTimeout)
	}

	// Settle: at most one path may be in flight after Close; collect it.
	var inflight []string
	settle := time.After(settleAfterClose)
settle:
	for {
		select {
		case p := <-got:
			inflight = append(inflight, p)
		case <-settle:
			break settle
		}
	}
	if len(inflight) > 1 {
		t.Errorf("%d paths emitted after Close, want at most 1 in flight: %v", len(inflight), inflight)
	}

	// Silence: the toucher is still running, nothing more may arrive.
	select {
	case p := <-got:
		t.Errorf("event %q arrived after Close had settled", p)
	case <-time.After(quietWindow):
	}

	// Goroutine leak check.
	stopToucher()
	stopDrain()
	if !waitFor(eventTimeout, func() bool {
		return runtime.NumGoroutine() <= goroutinesBefore+goroutineTolerance
	}) {
		buf := make([]byte, 1<<16)
		buf = buf[:runtime.Stack(buf, true)]
		t.Errorf("goroutine leak: %d before New, %d after Close (tolerance %d)\n%s",
			goroutinesBefore, runtime.NumGoroutine(), goroutineTolerance, buf)
	}
}

// Test C: missing root is an error, not a watcher.
func TestNewMissingRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	w, err := New(missing, testDelay)
	if err == nil {
		_ = w.Close()
		t.Fatal("New on missing root: err = nil, want error")
	}
	if w != nil {
		t.Errorf("New on missing root returned non-nil watcher %v", w)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want it to wrap fs.ErrNotExist", err)
	}
}

// startWatcher builds a watcher on dir, wires a drain, and registers cleanup.
func startWatcher(t *testing.T, dir string) <-chan string {
	t.Helper()
	w, err := New(dir, testDelay)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	got, stop := startDrain(w)
	t.Cleanup(stop)
	return got
}

// waitForPath reads emissions until want arrives. Other paths are ignored:
// a new folder also emits its parent and chmod noise.
func waitForPath(t *testing.T, got <-chan string, want string) {
	t.Helper()
	timeout := time.After(eventTimeout)
	for {
		select {
		case p := <-got:
			if p == want {
				return
			}
		case <-timeout:
			t.Fatalf("no event for %q within %v", want, eventTimeout)
		}
	}
}

// Test D: a file created in an already-watched folder is emitted (baseline).
func TestFileInWatchedFolder(t *testing.T) {
	dir := t.TempDir()
	got := startWatcher(t, dir)

	f := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatalf("create file: %v", err)
	}
	waitForPath(t, got, f)
}

// Test E: a folder created after New gets a watch, so a file inside it is emitted.
func TestNewFolderIsWatched(t *testing.T) {
	dir := t.TempDir()
	got := startWatcher(t, dir)

	sub := filepath.Join(dir, "a")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// the folder's own event proves the loop has handled the Create,
	// so the watch on it is in place
	waitForPath(t, got, sub)

	f := filepath.Join(sub, "f.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatalf("create file: %v", err)
	}
	waitForPath(t, got, f)
}

// Test F: a whole folder tree appearing at once (moved in) gets watches on
// every subfolder, not just the top folder.
func TestMovedInTreeSubfoldersAreWatched(t *testing.T) {
	dir := t.TempDir()
	staging := t.TempDir() // same filesystem, so Rename works

	deep := filepath.Join(staging, "moved", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	got := startWatcher(t, dir)

	dst := filepath.Join(dir, "moved")
	if err := os.Rename(filepath.Join(staging, "moved"), dst); err != nil {
		t.Fatalf("rename: %v", err)
	}
	waitForPath(t, got, dst)

	f := filepath.Join(dst, "b", "c", "f.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatalf("create file: %v", err)
	}
	waitForPath(t, got, f)
}

// Test G: paths that vanish before the loop can stat them must not kill the
// loop or panic. A panic in the loop goroutine crashes the test binary.
func TestCreateThenRemoveDoesNotKillLoop(t *testing.T) {
	dir := t.TempDir()
	got := startWatcher(t, dir)

	for i := range 200 {
		f := filepath.Join(dir, fmt.Sprintf("tmp%03d", i))
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatalf("create: %v", err)
		}
		if err := os.Remove(f); err != nil {
			t.Fatalf("remove: %v", err)
		}
	}

	// loop must still be alive: a fresh file after the churn is emitted
	sentinel := filepath.Join(dir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("x"), 0o644); err != nil {
		t.Fatalf("create sentinel: %v", err)
	}
	waitForPath(t, got, sentinel)
}
