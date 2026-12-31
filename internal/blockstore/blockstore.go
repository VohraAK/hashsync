package blockstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	ErrHashMismatch = errors.New("blockstore: hash does not match data")
	ErrHashLen      = errors.New("blockstore: hash length is invalid")
)

// blockstore process on server
// data stored as:
// f0/f0abc346...
// 64/64a612df...
type Store struct {
	rootPath string // root of store
}

func getChunkPath(path string, hash []byte) (string, error) {
	if len(hash) != 32 {
		return "", ErrHashLen
	}

	hashString := hex.EncodeToString(hash)
	return filepath.Join(path, hashString[:2], hashString), nil
}

// initialise the store at dir
func New(dir string) (*Store, error) {
	absDir, err := filepath.Abs(dir) // convert to abs path
	if err != nil {
		return nil, fmt.Errorf("blockstore: resolve root %q: %w", dir, err)
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("blockstore: create root: %w", err)
	}

	return &Store{
		rootPath: absDir,
	}, nil
}

// check if the store has chunk
func (s *Store) Has(hash []byte) (bool, error) {
	if _, err := os.Stat(s.rootPath); err != nil {
		return false, fmt.Errorf("blockstore: root unavailable: %w", err)
	}

	chunkPath, err := getChunkPath(s.rootPath, hash)
	if err != nil {
		return false, err
	}

	// check os.Stat and branch on error type
	if _, err := os.Stat(chunkPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("blockstore: stat chunk: %w", err)
	}

	// no err, chunk exists
	return true, nil
}

// read data from store
func (s *Store) Get(hash []byte) ([]byte, error) {
	if _, err := os.Stat(s.rootPath); err != nil {
		return nil, fmt.Errorf("blockstore: root unavailable: %w", err)
	}

	chunkPath, err := getChunkPath(s.rootPath, hash)
	if err != nil {
		return nil, err
	}

	// read chunk
	data, err := os.ReadFile(chunkPath)
	if err != nil {
		// failed to read
		return nil, fmt.Errorf("blockstore: read chunk: %w", err)
	}

	return data, nil
}

// put hash in store, verifying hash
func (s *Store) Put(hash []byte, data []byte) error {

	// check if bytes match given hash
	checkHash := sha256.Sum256(data)
	if !bytes.Equal(hash, checkHash[:]) {
		return ErrHashMismatch
	}

	found, err := s.Has(hash)
	if err != nil {
		return err
	}

	// chunk already exists, do nothing
	if found {
		return nil
	}

	// write chunk to store
	chunkPath, err := getChunkPath(s.rootPath, hash)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(chunkPath), 0o755); err != nil {
		return fmt.Errorf("blockstore: create chunk folder: %w", err)
	}

	// written straight to the final path: a server killed mid-write can leave a
	// partial chunk that Has reports as stored (fix later: temp file + rename)
	if err := os.WriteFile(chunkPath, data, 0o644); err != nil {
		// something went wrong, remove file and return err
		os.Remove(chunkPath)
		return fmt.Errorf("blockstore: write chunk: %w", err)
	}

	return nil
}
