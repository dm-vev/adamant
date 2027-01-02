package server

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dm-vev/adamant/server/audit"
	"github.com/dm-vev/adamant/server/logging"
)

// backups runs the backups of a Server, one at a time.
type backups struct {
	srv *Server
	// ctx is cancelled as the server closes, which cancels the backup
	// running and refuses new ones.
	ctx    context.Context
	cancel context.CancelCauseFunc
	wg     sync.WaitGroup
	// done is closed when the schedule ends.
	done chan struct{}

	mu      sync.Mutex
	running *runningBackup
	// hold is the save /save hold holds, nil if none.
	hold   *saveHold
	closed bool
	last   BackupStatus

	// now and free, if not nil, replace the clock and diskFree, for tests.
	now  func() time.Time
	free func(path string) (uint64, bool, error)
}

// runningBackup is the backup running.
type runningBackup struct {
	started time.Time
	by      Actor
	done    chan struct{}
}

// BackupStatus is the state of the backups of a Server.
type BackupStatus struct {
	// Running is set while a backup runs, Started when it started and By
	// who started it.
	Running bool
	Started time.Time
	By      Actor
	// Last is the last backup made since the server started, and LastErr
	// the error of the last backup that failed after it, if any, at
	// LastErrAt.
	Last      *BackupInfo
	LastErr   error
	LastErrAt time.Time
	// Next is when the next scheduled backup is due, zero if none is.
	Next time.Time
}

// init readies the backups of srv.
func (b *backups) init(srv *Server) {
	b.srv = srv
	b.ctx, b.cancel = context.WithCancelCause(context.Background())
	b.done = make(chan struct{})
}

// log returns the logger of the backups.
func (b *backups) log() *slog.Logger { return logging.Sub(b.srv.conf.Log, logging.Save) }

// clock returns the time now.
func (b *backups) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// close cancels the backup running, waits for it to end, as it deletes what
// it wrote, and refuses backups from then on. It also ends the schedule,
// which Server.Listen started.
func (b *backups) close() {
	b.mu.Lock()
	b.closed = true
	b.last.Next = time.Time{}
	b.mu.Unlock()
	b.cancel(errServerClosing)
	b.wg.Wait()
	<-b.done
	b.mu.Lock()
	h := b.hold
	b.hold = nil
	folder := b.srv.conf.Backup.Folder
	b.mu.Unlock()
	if h != nil && folder != "" {
		_ = os.RemoveAll(filepath.Join(folder, holdFolder))
	}
}

// run makes a backup every BackupConfig.Interval, from the end of the last
// backup, scheduled or not, until the server closes. The first is due an
// interval after the start, so that a server that crashes as it starts does
// not fill the disk. One due while saving is off is skipped. It first
// deletes the backups a crash left unfinished.
func (b *backups) run() {
	defer close(b.done)
	defer b.srv.recoverGoroutine("backups.run")
	b.sweepAtStart()
	conf := b.srv.conf.Backup
	if conf.Interval <= 0 || conf.Folder == "" {
		<-b.ctx.Done()
		return
	}
	snap, ok := b.srv.conf.WorldProvider.(worldSnapshotter)
	if !ok {
		b.log().Info("Backups are not scheduled: the world provider cannot copy its world while it runs.")
		<-b.ctx.Done()
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.last.Next = time.Now().Add(conf.Interval)
	b.mu.Unlock()
	by := Actor{Kind: ActorServer, Name: "Server"}
	for b.waitScheduled(by, conf.Interval) {
		info, err := b.execute(b.ctx, snap, by, "autosave")
		b.record(by, "autosave", info, err)
	}
}

// waitScheduled claims the next due backup under the same lock as begin.
// If a manual backup spans the deadline, wait for its end to set a new
// deadline. Retrying the expired timer would continuously log refusals.
func (b *backups) waitScheduled(by Actor, interval time.Duration) bool {
	for {
		b.mu.Lock()
		switch {
		case b.closed:
			b.mu.Unlock()
			return false
		case b.running != nil:
			done := b.running.done
			b.mu.Unlock()
			select {
			case <-b.ctx.Done():
				return false
			case <-done:
			}
		case time.Now().Before(b.last.Next):
			t := time.NewTimer(time.Until(b.last.Next))
			b.mu.Unlock()
			select {
			case <-b.ctx.Done():
				t.Stop()
				return false
			case <-t.C:
			}
		case !b.srv.SaveEnabledState():
			b.last.Next = time.Now().Add(interval)
			b.mu.Unlock()
			b.log().Info("Skipped a scheduled backup: saving is off. /backup makes one anyway.")
			b.srv.audit.Record(audit.Record{Actor: audit.Actor{Kind: audit.KindServer}, Action: "backup", Result: audit.ResultRefused,
				Output: []string{"Backup (autosave) refused: saving is off."}})
		default:
			b.beginLocked(by)
			b.mu.Unlock()
			return true
		}
	}
}

// begin starts a backup by the actor passed, or fails if one is running or
// the server closes.
func (b *backups) begin(by Actor) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errServerClosing
	}
	if r := b.running; r != nil {
		return fmt.Errorf("%w (started %s by %s)", ErrBackupRunning, r.started.Local().Format(time.TimeOnly), r.by)
	}
	b.beginLocked(by)
	return nil
}

// beginLocked reserves the single backup slot before close can wait on it.
func (b *backups) beginLocked(by Actor) {
	b.running = &runningBackup{started: b.clock(), by: by, done: make(chan struct{})}
	b.wg.Add(1)
}

// end ends the backup running, which made info or failed with err.
func (b *backups) end(info BackupInfo, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.running.done)
	b.running = nil
	if !b.last.Next.IsZero() {
		b.last.Next = time.Now().Add(b.srv.conf.Backup.Interval)
	}
	if err != nil {
		b.last.LastErr, b.last.LastErrAt = err, b.clock()
	} else {
		info.Admin = slices.Clone(info.Admin)
		b.last.Last, b.last.LastErr, b.last.LastErrAt = &info, nil, time.Time{}
	}
	b.wg.Done()
}

// BackupStatus returns the state of the backups of the server.
func (srv *Server) BackupStatus() BackupStatus {
	b := &srv.backups
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.last
	if s.Last != nil {
		info := *s.Last
		info.Admin = slices.Clone(info.Admin)
		s.Last = &info
	}
	if r := b.running; r != nil {
		s.Running, s.Started, s.By = true, r.started, r.by
	}
	return s
}
