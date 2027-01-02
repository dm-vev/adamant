package server

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

func TestBackupCancelledBeforeSpaceCheckKeepsArchives(t *testing.T) {
	conf := backupConfig(t, t.TempDir(), BackupConfig{
		Format: BackupZip, Keep: 2, MinFreeSpace: 1, Verify: mcdb.VerifyFull,
	})
	jt := newJoinTest(t, conf.PlayerProvider, conf)
	srv := jt.srv
	jt.start()
	defer srv.Close()

	if err := srv.checkpoints.checkpoint(t.Context(), "manual"); err != nil {
		t.Fatal(err)
	}
	var archives []BackupInfo
	for range 2 {
		info, err := srv.Backup(t.Context(), Actor{}, "manual")
		if err != nil {
			t.Fatal(err)
		}
		archives = append(archives, info)
	}
	srv.backups.free = func(string) (uint64, bool, error) { return 0, true, nil }
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("cancelled by caller")
	cancel(cause)
	if _, err := srv.Backup(ctx, Actor{}, "cancelled"); !errors.Is(err, cause) {
		t.Fatalf("cancelled backup returned %v, want caller's cause", err)
	}
	for _, info := range archives {
		if _, err := srv.VerifyBackup(info.Name, true); err != nil {
			t.Errorf("existing archive %s failed verification: %v", info.Name, err)
		}
	}
	if entries, err := os.ReadDir(conf.Backup.Folder); err != nil || len(entries) != 2 {
		t.Errorf("backup folder contains %d entries after cancellation, want two archives: %v", len(entries), err)
	}
}

func TestBackupSpaceBoundary(t *testing.T) {
	for _, tc := range []struct {
		free          uint64
		need, reserve int64
		fits          bool
	}{
		{100, 75, 25, true},
		{99, 75, 25, false},
		{0, 0, 0, true},
		{math.MaxInt64, math.MaxInt64, 1, false},
		{math.MaxUint64, 100, 100, true},
	} {
		if got := fits(tc.free, tc.need, tc.reserve); got != tc.fits {
			t.Errorf("fits(%d, %d, %d) = %v, want %v", tc.free, tc.need, tc.reserve, got, tc.fits)
		}
	}
}

func TestBackupStatusOwnsLastBackup(t *testing.T) {
	srv := new(Server)
	b := &srv.backups
	b.init(srv)
	defer b.cancel(nil)
	if err := b.begin(Actor{}); err != nil {
		t.Fatal(err)
	}
	info := BackupInfo{Name: "manual", Admin: []string{"ops.json"}}
	b.end(info, nil)
	info.Admin[0] = "changed by caller"
	status := srv.BackupStatus()
	if status.Last == nil || status.Last.Admin[0] != "ops.json" {
		t.Fatalf("caller changed the saved status: %+v", status.Last)
	}
	status.Last.Name = "changed in status"
	status.Last.Admin[0] = "changed in status"
	if last := srv.BackupStatus().Last; last.Name != "manual" || last.Admin[0] != "ops.json" {
		t.Errorf("status snapshots share state: %+v", last)
	}
}

func TestBackupScheduleWaitsForManualBackup(t *testing.T) {
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		const interval = time.Minute
		srv := &Server{world: new(world.World), conf: Config{
			WorldProvider: new(mcdb.DB), Backup: BackupConfig{Folder: folder, Interval: interval},
		}}
		b := &srv.backups
		b.init(srv)
		go b.run()
		defer b.close()
		synctest.Wait()
		if err := b.begin(Actor{Kind: ActorConsole}); err != nil {
			t.Fatal(err)
		}
		// A retry loop on the expired timer would prevent the virtual clock
		// from advancing. The running backup still owns the slot throughout.
		time.Sleep(2 * interval)
		synctest.Wait()
		if status := srv.BackupStatus(); !status.Running || status.By.Kind != ActorConsole {
			t.Errorf("manual backup lost its slot: %+v", status)
		}
		b.end(BackupInfo{}, context.Canceled)
		want := time.Now().Add(interval)
		if status := srv.BackupStatus(); status.Running || !status.Next.Equal(want) || !errors.Is(status.LastErr, context.Canceled) {
			t.Errorf("after cancellation got %+v, want next backup at %v", status, want)
		}
		time.Sleep(interval - time.Nanosecond)
		synctest.Wait()
	})
}

func TestBackupNameCollisionAndLookupError(t *testing.T) {
	folder := t.TempDir()
	srv := &Server{conf: Config{Backup: BackupConfig{Folder: folder}}}
	b := &srv.backups
	b.init(srv)
	defer b.cancel(nil)
	now := time.Date(2026, 12, 3, 4, 5, 6, 0, time.UTC)
	const base = "2026-12-03T04-05-06Z-manual"
	if err := os.Mkdir(filepath.Join(folder, base), 0755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(folder, base+"-2"+zipExtension)
	if err := os.WriteFile(archive, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if name, err := b.name(t.Context(), now, "manual"); err != nil || name != base+"-3" {
		t.Errorf("name after a folder and an archive = %q, %v", name, err)
	}
	// A non-directory parent fails every lookup, regardless of suffix.
	srv.conf.Backup.Folder = archive
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := b.name(ctx, now, "manual"); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("name lookup returned %v, want a filesystem error", err)
	}
}

// staleBackupSnapshot simulates a provider returning the previous checkpoint.
type staleBackupSnapshot struct {
	*mcdb.DB
}

func (s staleBackupSnapshot) Snapshot(ctx context.Context, dst string, opts mcdb.SnapshotOptions) (mcdb.SnapshotResult, error) {
	res, err := s.DB.Snapshot(ctx, dst, opts)
	if res.Checkpoint.ID > 1 {
		res.Checkpoint.ID--
	}
	return res, err
}

func TestBackupStaleSnapshotDoesNotPublishOrRetain(t *testing.T) {
	conf := backupConfig(t, t.TempDir(), BackupConfig{
		Format: BackupZip, Keep: 1, SaveFirst: true, Verify: mcdb.VerifyRecord,
	})
	conf.WorldProvider = staleBackupSnapshot{conf.WorldProvider.(*mcdb.DB)}
	jt := newJoinTest(t, conf.PlayerProvider, conf)
	jt.start()
	srv := jt.srv
	defer srv.Close()
	first, err := srv.Backup(t.Context(), Actor{}, "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Backup(t.Context(), Actor{}, "stale"); err == nil || !strings.Contains(err.Error(), "older than checkpoint") {
		t.Fatalf("stale snapshot returned %v, want a checkpoint mismatch", err)
	}
	status := srv.BackupStatus()
	if status.Last == nil || status.Last.Name != first.Name || status.LastErr == nil || status.Running {
		t.Errorf("unexpected status after failed verification: %+v", status)
	}
	entries, err := os.ReadDir(conf.Backup.Folder)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(first.Path) {
		t.Errorf("want only the previous archive after failed verification, got %v (%v)", entries, err)
	}
}
