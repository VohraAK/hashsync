package blockstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	return openStore(t, root), root
}

func openStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := New(root)
	if err != nil {
		t.Fatalf("New(%q): %v", root, err)
	}
	return s
}

func sum(data []byte) []byte {
	h := sha256.Sum256(data)
	return h[:]
}

// where a chunk should be on disk, worked out separately from getChunkPath
func diskPath(root string, hash []byte) string {
	name := hex.EncodeToString(hash)
	return filepath.Join(root, name[:2], name)
}

func mustPut(t *testing.T, s *Store, data []byte) []byte {
	t.Helper()
	hash := sum(data)
	if err := s.Put(hash, data); err != nil {
		t.Fatalf("Put: %v", err)
	}
	return hash
}

func wantHas(t *testing.T, s *Store, hash []byte, want bool) {
	t.Helper()
	got, err := s.Has(hash)
	if err != nil || got != want {
		t.Fatalf("Has = %v, %v; want %v, nil", got, err, want)
	}
}

func wantGet(t *testing.T, s *Store, hash, want []byte) {
	t.Helper()
	got, err := s.Get(hash)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Get returned %d bytes that differ from the %d stored", len(got), len(want))
	}
}

func TestNew(t *testing.T) {
	t.Run("creates missing nested root", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "a", "b", "c")
		openStore(t, root)
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			t.Fatalf("root was not created as a folder: %v", err)
		}
	})

	t.Run("existing root", func(t *testing.T) {
		openStore(t, t.TempDir())
	})

	t.Run("path is a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := New(path); err == nil {
			t.Fatal("New on a file: got nil error")
		}
	})
}

func TestPutHasGet(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"small", []byte("hello")},
		{"empty", []byte{}},
		{"256 KiB", bytes.Repeat([]byte("hashsync"), 32*1024)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := newStore(t)
			wantHas(t, s, sum(tt.data), false)

			hash := mustPut(t, s, tt.data)
			wantHas(t, s, hash, true)
			wantGet(t, s, hash, tt.data)

			onDisk, err := os.ReadFile(diskPath(root, hash))
			if err != nil {
				t.Fatalf("chunk not at expected path: %v", err)
			}
			if !bytes.Equal(onDisk, tt.data) {
				t.Fatal("chunk on disk differs from data")
			}
		})
	}
}

func TestPutTwice(t *testing.T) {
	s, _ := newStore(t)
	data := []byte("same chunk")
	mustPut(t, s, data)
	hash := mustPut(t, s, data)
	wantGet(t, s, hash, data)
}

func TestPutHashMismatch(t *testing.T) {
	s, root := newStore(t)
	hash := sum([]byte("expected"))
	if err := s.Put(hash, []byte("different")); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("Put = %v; want ErrHashMismatch", err)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("root has %d entries after a rejected Put; want 0", len(entries))
	}
}

func TestBadHashLength(t *testing.T) {
	s, _ := newStore(t)
	data := []byte("data")
	long := append(sum(data), 0)

	for name, hash := range map[string][]byte{
		"nil": nil, "1 byte": long[:1], "31 bytes": long[:31], "33 bytes": long,
	} {
		t.Run(name, func(t *testing.T) {
			if ok, err := s.Has(hash); ok || !errors.Is(err, ErrHashLen) {
				t.Errorf("Has = %v, %v; want false, ErrHashLen", ok, err)
			}
			if _, err := s.Get(hash); !errors.Is(err, ErrHashLen) {
				t.Errorf("Get = %v; want ErrHashLen", err)
			}
			if err := s.Put(hash, data); err == nil {
				t.Error("Put: got nil error")
			}
		})
	}
}

func TestMissingChunk(t *testing.T) {
	s, _ := newStore(t)
	hash := sum([]byte("never stored"))
	wantHas(t, s, hash, false)
	if _, err := s.Get(hash); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Get = %v; want fs.ErrNotExist", err)
	}
}

func TestRootRemoved(t *testing.T) {
	s, root := newStore(t)
	data := []byte("data")
	hash := mustPut(t, s, data)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}

	if ok, err := s.Has(hash); ok || err == nil {
		t.Errorf("Has = %v, %v; want false and an error", ok, err)
	}
	if _, err := s.Get(hash); err == nil {
		t.Error("Get: got nil error")
	}
	if err := s.Put(hash, data); err == nil {
		t.Error("Put: got nil error")
	}
}

func TestPutFailure(t *testing.T) {
	data := []byte("data")
	hash := sum(data)

	mkdir := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	readOnly := func(t *testing.T, path string) {
		t.Helper()
		if os.Geteuid() == 0 {
			t.Skip("root ignores folder permissions")
		}
		if err := os.Chmod(path, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o755) })
	}

	tests := []struct {
		name     string
		sabotage func(t *testing.T, root, chunk string)
	}{
		{"file where chunk folder should go", func(t *testing.T, root, chunk string) {
			if err := os.WriteFile(filepath.Dir(chunk), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"folder creation fails: read-only root", func(t *testing.T, root, chunk string) {
			readOnly(t, root)
		}},
		{"write fails: read-only chunk folder", func(t *testing.T, root, chunk string) {
			mkdir(t, filepath.Dir(chunk))
			readOnly(t, filepath.Dir(chunk))
		}},
		// Has sees no chunk, but the write follows the link into a missing folder
		{"write fails: dangling symlink", func(t *testing.T, root, chunk string) {
			mkdir(t, filepath.Dir(chunk))
			if err := os.Symlink(filepath.Join(root, "missing", "x"), chunk); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, root := newStore(t)
			tt.sabotage(t, root, diskPath(root, hash))

			if err := s.Put(hash, data); err == nil {
				t.Error("Put: got nil error")
			}
			// Has may itself fail here, it just must not say the chunk is stored
			if ok, _ := s.Has(hash); ok {
				t.Error("Has reports the chunk as stored after a failed Put")
			}
		})
	}
}

func TestReopen(t *testing.T) {
	s, root := newStore(t)
	data := []byte("still here")
	hash := mustPut(t, s, data)

	reopened := openStore(t, root)
	wantHas(t, reopened, hash, true)
	wantGet(t, reopened, hash, data)
}
