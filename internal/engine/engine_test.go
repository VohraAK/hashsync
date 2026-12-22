package engine

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VohraAK/hashsync/internal/merkle"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// setup builds a small folder and its tree. Use the returned root string for
// every path, since macOS TempDir sits under a symlink and the code does not
// resolve symlinks.
//
//	a.txt
//	sub/b.txt
//	sub/deep/c.txt
//	emptydir/
func setup(t *testing.T) (string, *merkle.Tree) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dir")
	write(t, filepath.Join(root, "a.txt"), "aaa")
	write(t, filepath.Join(root, "sub", "b.txt"), "bbb")
	write(t, filepath.Join(root, "sub", "deep", "c.txt"), "ccc")
	if err := os.MkdirAll(filepath.Join(root, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	tree, err := merkle.BuildTree(root)
	if err != nil {
		t.Fatalf("BuildTree: %v", err)
	}
	return root, tree
}

// captureLogs sends slog output into a buffer until the test ends.
// Call it AFTER setup, so BuildTree's logs stay out.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func logged(buf *bytes.Buffer, level string) bool {
	return strings.Contains(buf.String(), "level="+level)
}

func assertHas(t *testing.T, tree *merkle.Tree, path string, want bool) {
	t.Helper()
	got, _ := tree.Has(path)
	if got != want {
		t.Fatalf("Has(%q) = %v, want %v", path, got, want)
	}
}

func assertMatchesDisk(t *testing.T, tree *merkle.Tree, root string) {
	t.Helper()
	fresh, err := merkle.BuildTree(root)
	if err != nil {
		t.Fatalf("fresh BuildTree: %v", err)
	}
	if got, want := tree.RootHash(), fresh.RootHash(); got != want {
		t.Fatalf("tree root hash %s != fresh build %s", got, want)
	}
}

func assertUnchanged(t *testing.T, tree *merkle.Tree, before string) {
	t.Helper()
	if got := tree.RootHash(); got != before {
		t.Fatalf("tree changed: root hash %s, want %s", got, before)
	}
}

// ---------------------------------------------------------------------------
// the table: one test per row
// ---------------------------------------------------------------------------

// exists on disk, absent from tree -> Insert
func TestHandleNewFile(t *testing.T) {
	root, tree := setup(t)
	p := filepath.Join(root, "new.txt")
	write(t, p, "fresh")

	handle(tree, p)

	assertHas(t, tree, p, true)
	assertMatchesDisk(t, tree, root)
}

func TestHandleNewFolderWithContents(t *testing.T) {
	root, tree := setup(t)
	dir := filepath.Join(root, "newdir")
	inner := filepath.Join(dir, "inner", "f.txt")
	write(t, inner, "x")

	handle(tree, dir)

	assertHas(t, tree, dir, true)
	assertHas(t, tree, inner, true) // the folder's Insert picks up its contents
	assertMatchesDisk(t, tree, root)
}

// file on disk, present in tree -> Update
func TestHandleModifiedFile(t *testing.T) {
	root, tree := setup(t)
	before := tree.RootHash()
	p := filepath.Join(root, "a.txt")
	write(t, p, "changed contents")

	handle(tree, p)

	if tree.RootHash() == before {
		t.Fatalf("root hash did not change after a file edit")
	}
	assertMatchesDisk(t, tree, root)
}

// a job for a file that did not change (e.g. a trailing Chmod) is harmless
func TestHandleUnchangedFile(t *testing.T) {
	root, tree := setup(t)
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, filepath.Join(root, "a.txt"))

	assertUnchanged(t, tree, before)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// folder on disk, present in tree -> nothing
func TestHandleFolderPresent(t *testing.T) {
	root, tree := setup(t)
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, filepath.Join(root, "sub"))
	handle(tree, root) // the root itself

	assertUnchanged(t, tree, before)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// gone from disk, present in tree -> Delete
func TestHandleDeletedFile(t *testing.T) {
	root, tree := setup(t)
	p := filepath.Join(root, "a.txt")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}

	handle(tree, p)

	assertHas(t, tree, p, false)
	assertMatchesDisk(t, tree, root)
}

func TestHandleDeletedFolder(t *testing.T) {
	root, tree := setup(t)
	dir := filepath.Join(root, "sub")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	handle(tree, dir)

	assertHas(t, tree, dir, false)
	assertHas(t, tree, filepath.Join(dir, "deep", "c.txt"), false)
	assertMatchesDisk(t, tree, root)
}

// gone from disk, absent from tree -> nothing, and quiet
func TestHandleGoneAndAbsent(t *testing.T) {
	root, tree := setup(t)
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, filepath.Join(root, "ghost.txt"))

	assertUnchanged(t, tree, before)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// children of a deleted folder: gone, and Has errors -> nothing, and quiet
func TestHandleChildrenOfDeletedFolder(t *testing.T) {
	root, tree := setup(t)
	dir := filepath.Join(root, "sub")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	handle(tree, dir) // the folder's own Delete comes first
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, filepath.Join(dir, "b.txt"))
	handle(tree, filepath.Join(dir, "deep", "c.txt"))

	assertUnchanged(t, tree, before)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// ---------------------------------------------------------------------------
// scenarios the engine has to survive
// ---------------------------------------------------------------------------

// A rename is Delete of the old path and Insert of the new one, in either order.
func TestHandleRename(t *testing.T) {
	cases := []struct{ name, from, to string }{
		{"file in root", "a.txt", "renamed.txt"},
		{"file in subfolder", filepath.Join("sub", "b.txt"), filepath.Join("sub", "b2.txt")},
		{"folder", "sub", "sub2"},
		{"file moved to another folder", "a.txt", filepath.Join("emptydir", "a.txt")},
	}
	for _, tc := range cases {
		for _, newFirst := range []bool{false, true} {
			name := tc.name + "/old first"
			if newFirst {
				name = tc.name + "/new first"
			}
			t.Run(name, func(t *testing.T) {
				root, tree := setup(t)
				from, to := filepath.Join(root, tc.from), filepath.Join(root, tc.to)
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}

				if newFirst {
					handle(tree, to)
					handle(tree, from)
				} else {
					handle(tree, from)
					handle(tree, to)
				}

				assertHas(t, tree, from, false)
				assertHas(t, tree, to, true)
				assertMatchesDisk(t, tree, root)
			})
		}
	}
}

// Atomic save: write a temp file, rename it over the original. The original
// path gets a Create while already in the tree, so it must be an Update.
func TestHandleAtomicSave(t *testing.T) {
	root, tree := setup(t)
	orig := filepath.Join(root, "a.txt")
	tmp := orig + ".tmp"
	write(t, tmp, "saved atomically")
	if err := os.Rename(tmp, orig); err != nil {
		t.Fatal(err)
	}
	buf := captureLogs(t)

	handle(tree, orig) // present: Update
	handle(tree, tmp)  // gone and absent: nothing

	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
	assertHas(t, tree, tmp, false)
	assertMatchesDisk(t, tree, root)
}

// Duplicate jobs for one path are harmless.
func TestHandleDuplicateJobs(t *testing.T) {
	root, tree := setup(t)
	p := filepath.Join(root, "new.txt")
	write(t, p, "x")
	buf := captureLogs(t)

	handle(tree, p) // Insert
	handle(tree, p) // now present: Update
	handle(tree, p)

	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
	assertMatchesDisk(t, tree, root)
}

// A file's job reaches the engine before its new folder's job. The file is
// skipped (Has errors, the parent is not in the tree) and the folder's Insert
// picks it up.
// NOTE: pins the current ERROR log level for the Has-error branch. If you
// lower that level, change the assertion.
func TestHandleChildBeforeParent(t *testing.T) {
	root, tree := setup(t)
	dir := filepath.Join(root, "newdir")
	child := filepath.Join(dir, "f.txt")
	write(t, child, "x")
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, child)

	assertUnchanged(t, tree, before)
	assertHas(t, tree, child, false)
	if !logged(buf, "ERROR") {
		t.Fatalf("expected the skipped child to be logged:\n%s", buf)
	}

	handle(tree, dir)

	assertHas(t, tree, child, true)
	assertMatchesDisk(t, tree, root)
}

// ---------------------------------------------------------------------------
// error paths: "can't tell" and refusals. The tree must never change.
// ---------------------------------------------------------------------------

// Stat fails with something other than "not exist" -> warn, skip, tree untouched.
func TestHandleStatPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	root, tree := setup(t)
	locked := filepath.Join(root, "locked")
	f := filepath.Join(locked, "f.txt")
	write(t, f, "x")
	if _, err := tree.Insert(locked); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) }) // so TempDir can be cleaned
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, f)

	assertUnchanged(t, tree, before)
	assertHas(t, tree, f, true) // not deleted, even though Stat failed
	if !logged(buf, "WARN") {
		t.Fatalf("expected a warn for the can't-tell case:\n%s", buf)
	}
}

// ENOTDIR is deliberately not treated as gone (decision 2026-12-22): warn and skip.
// If this fails with the node deleted, ENOTDIR matched fs.ErrNotExist.
func TestHandleStatNotADirectory(t *testing.T) {
	root, tree := setup(t)
	if err := os.RemoveAll(filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "sub"), "now a file")
	child := filepath.Join(root, "sub", "b.txt") // Stat -> ENOTDIR
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, child)

	assertUnchanged(t, tree, before)
	assertHas(t, tree, child, true)
	if !logged(buf, "WARN") {
		t.Fatalf("expected a warn:\n%s", buf)
	}
}

// file replaced by a folder of the same name -> tree follows disk
func TestHandleFileReplacedByFolder(t *testing.T) {
	root, tree := setup(t)
	p := filepath.Join(root, "a.txt")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(p, "in.txt")
	write(t, inner, "x")
	buf := captureLogs(t)

	handle(tree, p)

	assertHas(t, tree, inner, true)
	assertMatchesDisk(t, tree, root)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// folder replaced by a file of the same name -> tree follows disk
func TestHandleFolderReplacedByFile(t *testing.T) {
	root, tree := setup(t)
	p := filepath.Join(root, "sub")
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	write(t, p, "now a file")
	buf := captureLogs(t)

	handle(tree, p)

	assertHas(t, tree, p, true)
	assertHas(t, tree, filepath.Join(p, "b.txt"), false)
	assertMatchesDisk(t, tree, root)
	if logged(buf, "ERROR") || logged(buf, "WARN") {
		t.Fatalf("unexpected warn/error logs:\n%s", buf)
	}
}

// The root cannot be deleted. If it vanishes, Delete refuses and the engine
// logs it and carries on.
func TestHandleRootGone(t *testing.T) {
	root, tree := setup(t)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, root)

	assertUnchanged(t, tree, before)
	if !logged(buf, "ERROR") {
		t.Fatalf("expected the refused Delete to be logged:\n%s", buf)
	}
}

// The root is swapped for a file. Delete refuses the root, so the engine logs
// it and leaves the tree as it was.
func TestHandleRootReplacedByFile(t *testing.T) {
        root, tree := setup(t)
        if err := os.RemoveAll(root); err != nil {
                t.Fatal(err)
        }
        write(t, root, "now a file")
        before := tree.RootHash()
        buf := captureLogs(t)

        handle(tree, root)

        assertUnchanged(t, tree, before)
        assertHas(t, tree, root, true)
        assertHas(t, tree, filepath.Join(root, "a.txt"), true)
        if !logged(buf, "ERROR") || !strings.Contains(buf.String(), "cannot delete root") {
                t.Fatalf("expected the refused Delete to be logged:\n%s", buf)
        }
}

// A path outside the root: Has errors, Stat succeeds -> logged, tree untouched.
func TestHandlePathOutsideRoot(t *testing.T) {
	root, tree := setup(t)
	outside := filepath.Join(filepath.Dir(root), "elsewhere.txt")
	write(t, outside, "x")
	before := tree.RootHash()
	buf := captureLogs(t)

	handle(tree, outside)

	assertUnchanged(t, tree, before)
	if !logged(buf, "ERROR") {
		t.Fatalf("expected the outside path to be logged:\n%s", buf)
	}
}
