package engine

import (
	"crypto/sha1"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cenkalti/rain/v2/torrent"
	"github.com/zeebo/bencode"

	"torro/internal/store"
)

func TestStorageAndDuplicates(t *testing.T) {
	paths, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := torrent.DefaultConfig
	config.DHTEnabled = false
	config.BlocklistURL = ""
	config.Host = "127.0.0.1"
	open := func() *Engine {
		t.Helper()
		e, err := Open(paths, config)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	defer func() {
		if e != nil {
			e.Close()
		}
	}()

	payload := []byte("Torro test data")
	hash := sha1.Sum(payload)
	encoded, err := bencode.EncodeBytes(map[string]any{"info": map[string]any{
		"name": "test.txt", "length": len(payload), "piece length": 16384, "pieces": hash[:], "private": 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(paths.Home, "test.torrent")
	if err := os.WriteFile(file, encoded, 0600); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(paths.Home, "dest")
	var adds sync.WaitGroup
	for range 2 {
		adds.Go(func() {
			if _, err := e.Add(file, dir); err != nil {
				t.Error(err)
			}
		})
	}
	adds.Wait()
	rows := e.Snapshot().Rows
	if len(rows) != 1 || filepath.Dir(rows[0].Dir) != dir {
		t.Fatalf("torrents: %+v", rows)
	}
	row := rows[0]
	other := filepath.Join(paths.Home, "other")
	if duplicate, err := e.Add(file, other); err != nil || !duplicate {
		t.Fatalf("duplicate: %t, %v", duplicate, err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("folder created by duplicate: %v", err)
	}
	if err := e.Toggle(row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = nil
	backup := row.Dir + "-backup"
	if err := os.Rename(row.Dir, backup); err != nil {
		t.Fatal(err)
	}
	e = open()
	rows = e.Snapshot().Rows
	if len(rows) != 1 || !rows[0].FolderError || rows[0].Active {
		t.Fatalf("missing folder: %+v", rows)
	}

	newRoot := filepath.Join(other, row.ID)
	if err := os.MkdirAll(newRoot, 0700); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(newRoot, "test.txt")
	if err := os.WriteFile(file, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.ChangeFolder(row.ID, other); err != nil {
		t.Fatal(err)
	}
	// Keep the durable marker across shutdown before the original process
	// has recorded completion, regardless of when Rain finishes hashing.
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = nil
	saved, err := paths.Load()
	if err != nil || !saved.Torrents[row.ID].Verify {
		t.Fatalf("verification should repeat: %+v, %v", saved, err)
	}
	e = open()
	deadline := time.Now().Add(5 * time.Second)
	for {
		row = e.Snapshot().Rows[0]
		if !row.Checking && row.Completed == int64(len(payload)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("verification result: %+v", row)
		}
		time.Sleep(30 * time.Millisecond)
	}
	if row.Active || row.Dir != newRoot || row.Status != torrent.Stopped {
		t.Fatalf("state after verification: %+v", row)
	}
	if err := e.Remove(row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if len(e.Snapshot().Rows) != 0 {
		t.Fatal("removed torrent remained in the list")
	}
}

func TestStorageRoot(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "item")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..", filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	s := &torrentStorage{dir: dir}
	for _, name := range []string{"../test.txt", "linked/test.txt"} {
		if f, _, err := s.Open(name, 10); err == nil {
			f.Close()
			t.Errorf("path %q can be opened outside the torrent folder", name)
		}
	}
}
