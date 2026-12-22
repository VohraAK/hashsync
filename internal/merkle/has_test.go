package merkle

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHas(t *testing.T) {
	sep := string(filepath.Separator)

	cases := []struct {
		name    string
		path    func(root string) string
		want    bool
		wantErr bool
	}{
		// present
		{"root itself", func(r string) string { return r }, true, false},
		{"top-level file", func(r string) string { return filepath.Join(r, "a.txt") }, true, false},
		{"nested file", func(r string) string { return filepath.Join(r, "sub", "deep", "x.bin") }, true, false},
		{"folder", func(r string) string { return filepath.Join(r, "sub") }, true, false},
		{"empty folder", func(r string) string { return filepath.Join(r, "emptydir") }, true, false},
		{"empty file", func(r string) string { return filepath.Join(r, "sub", "n.txt") }, true, false},

		// messy but valid spellings (walk cleans via filepath.Rel)
		{"dot segment", func(r string) string { return r + sep + "." + sep + "a.txt" }, true, false},
		{"dotdot segment", func(r string) string { return filepath.Join(r, "sub") + sep + ".." + sep + "a.txt" }, true, false},
		{"trailing separator", func(r string) string { return filepath.Join(r, "sub") + sep }, true, false},

		// absent, parent exists: false, no error
		{"missing file in root", func(r string) string { return filepath.Join(r, "nope.txt") }, false, false},
		{"missing file in subfolder", func(r string) string { return filepath.Join(r, "sub", "nope.txt") }, false, false},
		{"missing folder in root", func(r string) string { return filepath.Join(r, "nodir") }, false, false},

		// absent, parent missing: error (pins current behaviour of walk)
		{"missing parent folder", func(r string) string { return filepath.Join(r, "nodir", "f.txt") }, false, true},
		{"two levels missing", func(r string) string { return filepath.Join(r, "nodir", "x", "f.txt") }, false, true},

		// path goes through a file
		{"through a file", func(r string) string { return filepath.Join(r, "a.txt", "child") }, false, true},

		// bad paths
		{"outside root", func(r string) string { return filepath.Join(filepath.Dir(r), "elsewhere", "f.txt") }, false, true},
		{"parent of root", func(r string) string { return filepath.Dir(r) }, false, true},
		{"sibling sharing the root prefix", func(r string) string { return filepath.Join(r+"2", "a.txt") }, false, true},
		{"relative path", func(r string) string { return "a.txt" }, false, true},
		{"empty path", func(r string) string { return "" }, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newRoot(t)
			makeFixture(t, root)
			tree := mustBuild(t, root)
			before := takeSnapshot(tree.root)

			got, err := tree.Has(tc.path(root))

			if (err != nil) != tc.wantErr {
				t.Fatalf("Has(%q) error = %v, wantErr %v", tc.path(root), err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("Has(%q) = %v, want %v", tc.path(root), got, tc.want)
			}
			if err != nil && got {
				t.Fatalf("Has returned true together with an error")
			}
			assertUnchanged(t, tree, before) // Has must be read-only
		})
	}
}

func TestHasNilRoot(t *testing.T) {
	tree := &Tree{}
	got, err := tree.Has("/anything")
	if err == nil || got {
		t.Fatalf("Has on a tree with no root = (%v, %v), want (false, error)", got, err)
	}
}

// Has answers from the tree only. It never looks at the disk.
func TestHasIgnoresDisk(t *testing.T) {
	root := newRoot(t)
	makeFixture(t, root)
	tree := mustBuild(t, root)

	gone := filepath.Join(root, "a.txt")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if got, err := tree.Has(gone); err != nil || !got {
		t.Fatalf("file removed from disk but still in tree: Has = (%v, %v), want (true, nil)", got, err)
	}

	added := put(t, root, "new.txt", 10)
	if got, err := tree.Has(added); err != nil || got {
		t.Fatalf("file on disk but not in tree: Has = (%v, %v), want (false, nil)", got, err)
	}
}

// Has follows the primitives: Insert makes it true, Delete makes it false.
func TestHasFollowsInsertAndDelete(t *testing.T) {
	root := newRoot(t)
	makeFixture(t, root)
	tree := mustBuild(t, root)

	p := put(t, root, "sub/added.txt", 123)
	if got, _ := tree.Has(p); got {
		t.Fatalf("Has true before Insert")
	}
	if _, err := tree.Insert(p); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got, err := tree.Has(p); err != nil || !got {
		t.Fatalf("after Insert: Has = (%v, %v), want (true, nil)", got, err)
	}

	if _, err := tree.Delete(p); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got, err := tree.Has(p); err != nil || got {
		t.Fatalf("after Delete: Has = (%v, %v), want (false, nil)", got, err)
	}

	// deleting a folder removes its whole subtree from Has
	sub := filepath.Join(root, "sub")
	if _, err := tree.Delete(sub); err != nil {
		t.Fatalf("Delete folder: %v", err)
	}
	deep := filepath.Join(sub, "deep", "x.bin")
	got, err := tree.Has(deep)
	if got {
		t.Fatalf("Has(%q) true after its folder was deleted", deep)
	}
	if err == nil {
		t.Fatalf("Has(%q) = no error after its folder was deleted; walk reports the missing parent as an error", deep)
	}
}
