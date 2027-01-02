package mcdb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
)

func TestSnapshotCancellationAfterTables(t *testing.T) {
	db := openChurn(t, t.TempDir())
	defer db.Close()
	dst := filepath.Join(t.TempDir(), "copy")
	ctx, cancel := context.WithCancelCause(t.Context())
	want := errors.New("stop after copying tables")
	snapshotHook = func(step string) {
		if step == "tables" {
			cancel(want)
		}
	}
	defer func() { snapshotHook = nil }()
	if _, err := db.Snapshot(ctx, dst, SnapshotOptions{Verify: VerifyOff}); !errors.Is(err, want) {
		t.Fatalf("Snapshot error = %v, want cancellation cause", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cancelled snapshot left destination: %v", err)
	}
}

func TestCloseWaitsForSnapshot(t *testing.T) {
	db := openChurn(t, t.TempDir())
	defer db.Close()
	dir := t.TempDir()
	started := make(chan struct{})
	closed := make(chan error, 1)
	snapshotHook = func(step string) {
		if step != "pinned" {
			return
		}
		snapshotHook = nil
		go func() {
			close(started)
			closed <- db.Close()
		}()
		<-started
		select {
		case err := <-closed:
			t.Fatalf("Close returned while snapshot was pinned: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer func() { snapshotHook = nil }()
	if _, err := db.Snapshot(t.Context(), filepath.Join(dir, "copy"), SnapshotOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close still blocked after snapshot finished")
	}
}

func TestClosedDBRejectsNewWritesAndSnapshots(t *testing.T) {
	db := openChurn(t, t.TempDir())
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteSettings(); !errors.Is(err, leveldb.ErrClosed) {
		t.Errorf("WriteSettings after Close = %v", err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := db.Snapshot(t.Context(), dst, SnapshotOptions{}); !errors.Is(err, leveldb.ErrClosed) {
		t.Errorf("Snapshot after Close = %v", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Snapshot after Close created destination: %v", err)
	}
	c := db.BeginCommit().(*Commit)
	defer c.Discard()
	if err := c.SaveWorldData("closed", []byte{1}); !errors.Is(err, errCommitEnded) {
		t.Errorf("write to commit opened on closed DB = %v", err)
	}
}

func TestReadOnlyWriteSettings(t *testing.T) {
	dir := t.TempDir()
	if err := openChurn(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	db, err := (Config{LDBOptions: &opt.Options{ReadOnly: true}}).Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.WriteSettings(); !errors.Is(err, leveldb.ErrReadOnly) {
		t.Errorf("WriteSettings = %v, want read-only error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "level.dat_old")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read-only save rotated level.dat: %v", err)
	}
}

func TestSnapshotRetainsExistingDestination(t *testing.T) {
	db := openTestDB(t)
	dst := t.TempDir()
	path := filepath.Join(dst, "sentinel")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Snapshot(t.Context(), dst, SnapshotOptions{}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Snapshot error = %v, want existing destination", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "existing" {
		t.Fatalf("existing file changed: %q, %v", got, err)
	}
}

type shortLogWriter struct{}

func (shortLogWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestSnapshotLogShortWrite(t *testing.T) {
	_, err := scanLog(t.Context(), bytes.NewReader([]byte{1}), 1, shortLogWriter{}, 0, nil)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("scanLog error = %v, want short write", err)
	}
}

func TestSnapshotSequenceOverflow(t *testing.T) {
	var batch [batchHeaderLen]byte
	binary.LittleEndian.PutUint64(batch[:], math.MaxUint64-1)
	binary.LittleEndian.PutUint32(batch[8:], 2)
	s := sequence{next: math.MaxUint64 - 1}
	if err := s.follow(batch[:]); err == nil || s.next != math.MaxUint64-1 {
		t.Fatalf("journal sequence wrapped to %d, error %v", s.next, err)
	}
	var m manifestState
	if err := m.apply(binary.AppendUvarint([]byte{recSeqNum}, math.MaxUint64)); err == nil {
		t.Fatal("accepted a manifest whose next sequence wraps to zero")
	}
}

func TestSequenceFollowGuardsUnderflowAndPrevJournal(t *testing.T) {
	var rec [batchHeaderLen]byte
	// seq == 0 must not underflow to max uint64.
	binary.LittleEndian.PutUint64(rec[:8], 0)
	binary.LittleEndian.PutUint32(rec[8:12], 1)
	s := sequence{next: 5}
	err := s.follow(rec[:])
	if err == nil {
		t.Fatal("expected error for seq 0 when expecting 5")
	}
	if strings.Contains(err.Error(), "18446744073709551615") {
		t.Fatalf("uint64 underflow in error message: %v", err)
	}

	// Legacy prevJournal batch with seq <= m.seq is accepted without advancing past next.
	s = sequence{next: 10, allowPrev: true}
	binary.LittleEndian.PutUint64(rec[:8], 4)
	binary.LittleEndian.PutUint32(rec[8:12], 3)
	if err := s.follow(rec[:]); err != nil {
		t.Fatalf("prevJournal batch rejected: %v", err)
	}
	if s.next != 10 {
		t.Fatalf("s.next = %d, want 10", s.next)
	}
	// Batch spanning m.seq advances s.next to seq+n.
	binary.LittleEndian.PutUint64(rec[:8], 8)
	binary.LittleEndian.PutUint32(rec[8:12], 5)
	if err := s.follow(rec[:]); err != nil {
		t.Fatalf("spanning prevJournal batch rejected: %v", err)
	}
	if s.next != 13 {
		t.Fatalf("s.next = %d, want 13", s.next)
	}
}
