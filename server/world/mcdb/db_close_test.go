package mcdb

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/df-mc/goleveldb/leveldb/opt"
)

func TestDBCloseClosesLevelDBOnWriteError(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Replace level.dat_new with a non-empty directory so atomic write fails.
	blocker := filepath.Join(dir, "level.dat_new")
	if err := os.Mkdir(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err == nil {
		t.Fatal("expected DB.Close to return write error")
	}
	// Underlying LevelDB must still have been closed.
	if _, err := db.ldb.Get([]byte("missing"), nil); err == nil {
		t.Fatal("expected leveldb to be closed after DB.Close returned error")
	}
}

func TestDBCloseReadOnlyAndDoubleClose(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}

	ro, err := Config{LDBOptions: &opt.Options{ReadOnly: true}}.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ro.Close(); err != nil {
		t.Fatalf("read-only Close returned error: %v", err)
	}
}
