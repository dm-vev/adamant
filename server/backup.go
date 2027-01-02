package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dm-vev/adamant/server/audit"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world/mcdb"
)

// BackupFormat is how a backup is written.
type BackupFormat uint8

const (
	// BackupFolder writes a backup as a folder holding a copy of the world
	// that opens as it is, whose tables are hard-links to those of the
	// world and of the other backups on the same file system.
	BackupFolder BackupFormat = iota
	// BackupZip writes a backup as a .mcworld archive, which the game
	// imports as a world: the files of the world at its root, the tables of
	// its database stored and the other files deflated, with backup.json as
	// adamant-backup.json and the admin lists in adamant-admin/.
	BackupZip
)

// String returns the name of f in config.toml: "folder" or "zip".
func (f BackupFormat) String() string {
	if f == BackupZip {
		return "zip"
	}
	return "folder"
}

// BackupConfig is how a Server backs up its world (Server.Backup). A
// Server whose BackupConfig has no Folder makes no backups.
type BackupConfig struct {
	// Folder holds the backups. It must not lie inside the folder of the
	// world.
	Folder string
	// Format is how each backup is written.
	Format BackupFormat
	// Interval is the time between two scheduled backups, from the end of
	// one to the start of the next. Zero or less schedules none.
	Interval time.Duration
	// Keep is how many backups are kept: older ones are deleted after each
	// backup. If zero, DefaultBackupKeep.
	Keep int
	// MaxAge deletes the backups older than it after each backup, the
	// newest excepted. Zero or less deletes none for its age.
	MaxAge time.Duration
	// MinFreeSpace is how many bytes a backup must leave free on the disk
	// of Folder: one that would leave less is refused. Zero checks only
	// that it fits.
	MinFreeSpace int64
	// SaveFirst saves a checkpoint before each backup, so that it holds the
	// world as it is when the backup starts.
	SaveFirst bool
	// Verify is how each backup is verified before it counts.
	Verify mcdb.Verification
}

// DefaultBackupKeep is the Keep of a BackupConfig that sets none.
const DefaultBackupKeep = 10

// BackupInfo describes a backup.
type BackupInfo struct {
	// Name is the name of the backup, as 2026-11-04T14-00-00Z-manual, and
	// Path its folder or archive.
	Name, Path string
	// Created is when the backup was started, and Took how long it took.
	Created time.Time
	Took    time.Duration
	// Reason is why it was made, as "manual" or "scheduled", and By who
	// made it.
	Reason string
	By     Actor
	Format BackupFormat
	// Checkpoint is the record of the checkpoint the world of the backup
	// holds, read when it was verified. Its ID is 0 if it was not, or if
	// the world was never checkpointed.
	Checkpoint mcdb.CheckpointRecord
	// Files and Bytes are the files of the world of the backup and their
	// size, and Linked the number of them hard-linked to the world's.
	Files  int
	Bytes  int64
	Linked int
	// Verified is how the backup was verified: "record", "full" or "off".
	Verified string
	// Admin are the files of the admin lists copied with the world.
	Admin []string
}

var (
	// ErrBackupsOff is the error of Server.Backup on a server whose
	// BackupConfig has no Folder.
	ErrBackupsOff = errors.New("backups are off: no backup folder is set")
	// ErrBackupRunning is the error of Server.Backup while another backup
	// runs.
	ErrBackupRunning = errors.New("a backup is running")
	// ErrBackupNotFound is the error of a backup asked for by a name the
	// backup folder holds none of.
	ErrBackupNotFound = errors.New("no backup of that name")
)

// errServerClosing is the cause of the cancellation of a backup by the
// close of the server.
var errServerClosing = errors.New("the server is closing")

// worldSnapshotter is a world provider that copies its world while it
// runs, as mcdb.DB does.
type worldSnapshotter interface {
	Snapshot(ctx context.Context, dst string, o mcdb.SnapshotOptions) (mcdb.SnapshotResult, error)
	// Dir returns the folder of the world.
	Dir() string
}

// Backup backs up the server: it saves a checkpoint first if
// BackupConfig.SaveFirst is set, then copies the world while it runs
// (mcdb.DB.Snapshot) and the files of the admin lists into a new backup in
// BackupConfig.Folder, verifies it, publishes it under its name and
// deletes the backups the config keeps no more. by is who asked for it and
// reason why, which name it: "manual" if empty.
//
// One backup runs at a time: Backup fails with ErrBackupRunning while one
// does. It waits for no world owner but for the checkpoint first, as
// /save-all does, and must not be called on one. A backup that would leave
// less than BackupConfig.MinFreeSpace free is refused. A backup that fails,
// or is cancelled by ctx or by the close of the server, leaves nothing in
// the folder.
//
// Every call is recorded in the audit log, as action "backup", with how it
// ended: "ok", "refused" (backups off, one running, the server closing, too
// little space) or "error".
func (srv *Server) Backup(ctx context.Context, by Actor, reason string) (BackupInfo, error) {
	b := &srv.backups
	info, err := b.start(ctx, by, reason)
	b.record(by, reason, info, err)
	if err != nil {
		return BackupInfo{}, err
	}
	return info, nil
}

// refusedError is the error of a backup refused before it wrote anything.
type refusedError struct{ error }

// Unwrap returns the error refusedError wraps.
func (e refusedError) Unwrap() error { return e.error }

// start makes the backup of Server.Backup, unless it is refused, and
// returns what it made of it, the name included, even if it failed.
func (b *backups) start(ctx context.Context, by Actor, reason string) (BackupInfo, error) {
	srv := b.srv
	if srv.conf.Backup.Folder == "" {
		return BackupInfo{}, refusedError{ErrBackupsOff}
	}
	snap, ok := srv.conf.WorldProvider.(worldSnapshotter)
	if !ok {
		return BackupInfo{}, refusedError{fmt.Errorf("backup: the world provider %T cannot copy its world while it runs", srv.conf.WorldProvider)}
	}
	if err := b.begin(by); err != nil {
		return BackupInfo{}, refusedError{fmt.Errorf("backup: %w", err)}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(b.ctx, func() { cancel(context.Cause(b.ctx)) })
	defer stop()
	return b.execute(ctx, snap, by, reason)
}

// execute runs a backup after the caller has reserved its slot.
func (b *backups) execute(ctx context.Context, snap worldSnapshotter, by Actor, reason string) (BackupInfo, error) {
	info, err := b.backup(ctx, snap, by, reason)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("backup cancelled: %w", context.Cause(ctx))
	}
	b.end(info, err)
	return info, err
}

// record writes to the audit log how the backup by the actor passed, for
// reason, ended: it made info, or failed or was refused with err.
func (b *backups) record(by Actor, reason string, info BackupInfo, err error) {
	r := audit.Record{Actor: by.auditActor(), Action: "backup", Target: info.Name, Result: audit.ResultOK}
	switch {
	case err == nil:
		r.Output = []string{fmt.Sprintf("Backup %s done (%s): %s, %d files (%d linked), checkpoint %d, verified (%s), took %.2f s.",
			info.Name, info.Reason, formatBytes(info.Bytes), info.Files, info.Linked, info.Checkpoint.ID, info.Verified, info.Took.Seconds())}
	case errors.As(err, new(refusedError)):
		// A backup refused for its space had a name, of no backup made.
		r.Target, r.Result, r.Output = "", audit.ResultRefused, []string{fmt.Sprintf("Backup (%s) refused: %v", backupReason(reason), err)}
	default:
		r.Result, r.Output = audit.ResultError, []string{fmt.Sprintf("Backup (%s) failed: %v", backupReason(reason), err)}
	}
	b.srv.audit.Record(r)
	if err != nil {
		b.log().Error("Backup failed: "+err.Error(), "by", by.String(), "reason", backupReason(reason))
		return
	}
	b.log().Info("Backup done.", "name", info.Name, "bytes", info.Bytes, "files", info.Files, "linked", info.Linked, "checkpoint", info.Checkpoint.ID, "verified", info.Verified, "took", info.Took.Round(time.Millisecond))
}

// backup makes the backup of Server.Backup.
func (b *backups) backup(ctx context.Context, snap worldSnapshotter, by Actor, reason string) (BackupInfo, error) {
	srv, conf := b.srv, b.srv.conf.Backup
	start := b.clock()
	info := BackupInfo{Created: start.UTC(), Reason: backupReason(reason), By: by, Format: conf.Format, Verified: verificationName(conf.Verify)}
	if err := context.Cause(ctx); err != nil {
		return info, err
	}
	if err := os.MkdirAll(conf.Folder, 0755); err != nil {
		return info, fmt.Errorf("backup: %w", err)
	}
	b.sweep(partialPrefix)
	if !srv.playersInWorld {
		if _, nop := srv.conf.PlayerProvider.(player.NopProvider); !nop {
			b.log().Warn("The players are saved apart from the world: the backup holds the world and not them.")
		}
	}
	var saved uint64
	if conf.SaveFirst {
		if err := srv.checkpoints.checkpoint(ctx, "backup"); err != nil {
			if ctx.Err() != nil {
				return info, err
			}
			b.log().Warn("The checkpoint before the backup failed: the backup holds the last checkpoint saved.", "error", err)
		} else {
			saved = srv.checkpoints.lastID()
		}
	}
	var err error
	info.Name, err = b.name(ctx, info.Created, info.Reason)
	if err != nil {
		return info, fmt.Errorf("backup: %w", err)
	}
	if err := b.checkSpace(snap.Dir()); err != nil {
		return info, err
	}
	partial := filepath.Join(conf.Folder, partialPrefix+info.Name)
	err = b.write(ctx, snap, partial, &info)
	if err == nil && saved != 0 && conf.Verify != mcdb.VerifyOff && info.Checkpoint.ID < saved {
		err = fmt.Errorf("backup: the copy holds checkpoint %d, older than checkpoint %d saved before it", info.Checkpoint.ID, saved)
	}
	if err == nil {
		info.Took = b.clock().Sub(start)
		if conf.Format == BackupZip {
			err = b.publishArchive(ctx, partial, &info)
		} else {
			err = b.publish(ctx, partial, &info)
		}
	}
	if err != nil {
		_ = os.RemoveAll(partial)
		return info, err
	}
	b.retain(info.Name)
	return info, nil
}
