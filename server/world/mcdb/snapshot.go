package mcdb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
)

// Verification is how much of a copy of a world is read to verify it.
type Verification uint8

const (
	// VerifyRecord opens the database of the copy read-only, replaying its
	// journals with every checksum checked, and reads and decodes the
	// record of its checkpoint.
	VerifyRecord Verification = iota
	// VerifyFull also reads every key of the database, checking the
	// checksum of each block of its tables. It reads the whole database.
	VerifyFull
	// VerifyOff reads nothing of the copy once it is made.
	VerifyOff
)

// SnapshotOptions holds the optional parameters of DB.Snapshot.
type SnapshotOptions struct {
	// Retries is how many times a copy that raced the database is made
	// again before Snapshot fails. If zero, 8.
	Retries int
	// Verify is how the copy is verified. A copy that fails verification
	// is made again, as one that raced the database. With VerifyOff the
	// result holds no checkpoint.
	Verify Verification
}

// SnapshotResult describes a copy made by DB.Snapshot.
type SnapshotResult struct {
	// Checkpoint is the record of the last checkpoint the copy holds, read
	// from it when it was verified.
	Checkpoint CheckpointRecord
	// Files is the number of files of the copy, and Bytes their size.
	Files int
	Bytes int64
	// Linked is the number of tables of the database hard-linked into the
	// copy rather than copied. Copied is the number of bytes copied.
	Linked int
	Copied int64
	// Raced holds why each copy made before the last was made again: the
	// database changed under it in a way the copy cannot hold.
	Raced []string
	// Took is how long Snapshot took, all attempts included.
	Took time.Duration
}

// A snapshot gate lets Close wait for copies without taking any reader
// or writer lock during a copy. Keep gates only while in use so independent
// databases can close concurrently and the registry retains no idle DBs.
type snapshotGate struct {
	mu   sync.RWMutex
	refs int
}

var (
	snapshotGatesMu sync.Mutex
	snapshotGates   = make(map[*DB]*snapshotGate)
)

func (db *DB) retainSnapshotGate() *snapshotGate {
	snapshotGatesMu.Lock()
	defer snapshotGatesMu.Unlock()
	g := snapshotGates[db]
	if g == nil {
		g = new(snapshotGate)
		snapshotGates[db] = g
	}
	g.refs++
	return g
}

func (db *DB) releaseSnapshotGate() {
	snapshotGatesMu.Lock()
	defer snapshotGatesMu.Unlock()
	g := snapshotGates[db]
	g.refs--
	if g.refs == 0 {
		delete(snapshotGates, db)
	}
}

// Snapshot copies the world in the folder of the DB to dst, which must not
// exist and whose parent must, as it is now, while the DB keeps being read
// and written: level.dat and level.dat_old, then the files of the database,
// then the other files and folders of the world. The tables of the database
// are hard-linked into the copy if dst is on the same file system, and
// copied otherwise. Snapshot takes no lock that the readers or writers of
// the DB take: it reads the files of the database as LevelDB keeps them,
// which are never changed once written but appended to, and keeps the
// tables of the current version from being deleted while it copies them.
//
// The copy holds the database as it was at one instant, every write before
// it and none after, as a crash at that instant would leave it: every
// checkpoint committed is in it whole or not at all. Snapshot checks that it
// does, by the sequence numbers of the writes, and makes the copy again,
// up to SnapshotOptions.Retries times, if the database was changed in a way
// that the copy cannot hold, such as a journal deleted by a flush before it
// was copied. The copy is then verified as SnapshotOptions.Verify says. On
// error, or if ctx is done, Snapshot deletes dst.
func (db *DB) Snapshot(ctx context.Context, dst string, o SnapshotOptions) (SnapshotResult, error) {
	start := time.Now()
	gate := db.retainSnapshotGate()
	defer db.releaseSnapshotGate()
	gate.mu.RLock()
	defer gate.mu.RUnlock()
	if db.closed {
		return SnapshotResult{}, fmt.Errorf("snapshot: %w", leveldb.ErrClosed)
	}
	retries := o.Retries
	if retries <= 0 {
		retries = 8
	}
	var raced []string
	for attempt := 0; ; attempt++ {
		if err := context.Cause(ctx); err != nil {
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", err)
		}
		c := &snapshotCopy{ctx: ctx, db: db, src: db.dir, dst: dst}
		// Only clean up a directory this attempt created. Another process
		// may have claimed dst between attempts.
		if err := c.mkdir(dst); err != nil {
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", err)
		}
		err := c.copy(o)
		if err == nil && ctx.Err() == nil {
			c.res.Raced, c.res.Took = raced, time.Since(start)
			return c.res, nil
		}
		if cleanupErr := os.RemoveAll(dst); cleanupErr != nil {
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", errors.Join(err, context.Cause(ctx), cleanupErr))
		}
		var race *raceError
		switch {
		case ctx.Err() != nil:
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", context.Cause(ctx))
		case !errors.As(err, &race):
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", err)
		case attempt >= retries:
			return SnapshotResult{}, fmt.Errorf("snapshot: %w (copied %d times)", err, attempt+1)
		}
		raced = append(raced, race.Error())
		// The database changed under the copy: a flush, a compaction or a
		// new manifest. Let it settle before copying again.
		t := time.NewTimer(10*time.Millisecond + rand.N(90*time.Millisecond))
		select {
		case <-ctx.Done():
			t.Stop()
			return SnapshotResult{}, fmt.Errorf("snapshot: %w", context.Cause(ctx))
		case <-t.C:
		}
	}
}

// raceError is an error of a copy that raced the database, which is made
// again: a file that vanished, sequence numbers missing, or a failed
// verification.
type raceError struct{ err error }

func (e *raceError) Error() string { return e.err.Error() }
func (e *raceError) Unwrap() error { return e.err }

// raced returns a raceError of the error formatted.
func raced(format string, a ...any) error { return &raceError{err: fmt.Errorf(format, a...)} }

// snapshotHook, if not nil, is called by a copy of Snapshot at each of its
// steps, for tests: "pinned" once the tables of the current version are
// pinned, "manifest" once the manifest is copied, "journals" once the
// journals are, and "tables" once the tables are linked or copied.
var snapshotHook func(step string)

// linkFile hard-links a table into a copy. Tests replace it to fail as
// across file systems.
var linkFile = os.Link

// snapshotCopy is one copy of Snapshot.
type snapshotCopy struct {
	ctx      context.Context
	db       *DB
	src, dst string
	res      SnapshotResult
	// copyTables is set once a hard link failed: the remaining tables are
	// copied.
	copyTables bool
	dirs       []string
}

func (c *snapshotCopy) copy(o SnapshotOptions) error {
	name, err := c.levelDat()
	if err != nil {
		return err
	}
	if err := c.database(); err != nil {
		return err
	}
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if err := c.worldFiles(name); err != nil {
		return err
	}
	for _, dir := range slices.Backward(c.dirs) {
		if err := syncDir(dir); err != nil {
			return fmt.Errorf("sync %v: %w", dir, err)
		}
	}
	if o.Verify != VerifyOff {
		r, err := VerifyBackup(c.dst, o.Verify == VerifyFull)
		if err != nil {
			return &raceError{err: fmt.Errorf("verify the copy: %w", err)}
		}
		c.res.Checkpoint = r
	}
	return nil
}

// database copies the folder db of the world. With the tables of the
// current version pinned by an iterator, so that LevelDB deletes none of
// them meanwhile, it copies the manifest named by CURRENT up to its last
// whole record, then the journals the manifest needs, oldest first, each up
// to its last whole record, checking that their writes follow the
// manifest's and each other's without a gap, and last links or copies the
// tables the manifest copied names.
//
// LevelDB writes a table once and only deletes it, and appends to the
// manifest and the journals records that are each checksummed. The copy of
// the manifest holds the version of some instant; the journals the
// sequence of writes after it, all of each but the newest, which LevelDB
// was still writing; a write is in it whole or not at all. The copy is made
// again if the journal the manifest names was flushed into a table it does
// not name yet and deleted, if sequence numbers are missing, as a
// transaction committed after the manifest was copied leaves them, or if a
// table the manifest names was deleted before it was linked.
func (c *snapshotCopy) database() error {
	srcDB, dstDB := filepath.Join(c.src, "db"), filepath.Join(c.dst, "db")
	if err := c.mkdir(dstDB); err != nil {
		return err
	}
	it := c.db.ldb.NewIterator(nil, &opt.ReadOptions{DontFillCache: true})
	defer it.Release()
	if err := it.Error(); err != nil {
		return fmt.Errorf("pin database tables: %w", err)
	}
	c.step("pinned")

	current, err := os.ReadFile(filepath.Join(srcDB, "CURRENT"))
	if err != nil {
		return fmt.Errorf("read CURRENT: %w", err)
	}
	manifest := strings.TrimSuffix(string(current), "\n")
	if _, ok := manifestNum(manifest); !ok || len(current) == len(manifest) {
		return fmt.Errorf("CURRENT names no manifest: %q", current)
	}
	var m manifestState
	if err := c.copyLog(filepath.Join(srcDB, manifest), filepath.Join(dstDB, manifest), -1, m.apply); errors.Is(err, fs.ErrNotExist) {
		return raced("the manifest %v was replaced before it was copied", manifest)
	} else if err != nil {
		return fmt.Errorf("copy %v: %w", manifest, err)
	}
	if !m.hasJournal || !m.hasSeq {
		return fmt.Errorf("%v names no journal or sequence number", manifest)
	}
	c.step("manifest")

	journals, err := listJournals(srcDB, &m)
	if err != nil {
		return err
	}
	if !slices.Contains(journals, m.journal) {
		// Flushed into a table that the manifest copied does not name:
		// LevelDB deletes a journal once a newer manifest holds its writes.
		return raced("the journal %06d.log that %v names was flushed before it was copied", m.journal, manifest)
	}
	seq := sequence{next: m.seq + 1}
	for _, num := range journals {
		seq.allowPrev = m.prevJournal != 0 && num == m.prevJournal
		name := fmt.Sprintf("%06d.log", num)
		err := c.copyLog(filepath.Join(srcDB, name), filepath.Join(dstDB, name), batchHeaderLen, seq.follow)
		if errors.Is(err, fs.ErrNotExist) {
			return raced("the journal %v was deleted before it was copied", name)
		} else if err != nil {
			return fmt.Errorf("copy %v: %w", name, err)
		}
	}
	c.step("journals")
	if err := c.writeFile(filepath.Join(dstDB, "CURRENT"), current); err != nil {
		return err
	}

	for _, t := range m.sortedTables() {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		if err := c.table(srcDB, dstDB, t); err != nil {
			return err
		}
	}
	c.step("tables")
	return nil
}

// step calls snapshotHook with the step passed.
func (c *snapshotCopy) step(name string) {
	if h := snapshotHook; h != nil {
		h(name)
	}
}

// table links the table t of the folder src into dst, or copies it if it
// cannot be linked.
func (c *snapshotCopy) table(src, dst string, t manifestTable) error {
	name, err := tableName(src, t.num)
	if err != nil {
		return err
	}
	from, to := filepath.Join(src, name), filepath.Join(dst, name)
	if !c.copyTables {
		err := linkFile(from, to)
		if err == nil {
			fi, err := os.Lstat(to)
			if err != nil {
				return err
			}
			if fi.Size() != t.size {
				return raced("the table %v is %d bytes, the manifest says %d", name, fi.Size(), t.size)
			}
			c.res.Linked++
			c.res.Files++
			c.res.Bytes += t.size
			return nil
		}
		if _, serr := os.Lstat(from); errors.Is(serr, fs.ErrNotExist) {
			return raced("the table %v was deleted before it was linked", name)
		}
		// Another file system, or one without hard links: the tables are
		// copied, while they stay pinned.
		c.copyTables = true
		if !c.db.copiesTables.Swap(true) {
			c.db.conf.Log.Info("Snapshots copy the tables of the world: they cannot be hard-linked into the copy.", "dst", c.dst, "error", err)
		}
	}
	n, err := c.copyFile(from, to)
	if errors.Is(err, fs.ErrNotExist) {
		return raced("the table %v was deleted before it was copied", name)
	} else if err != nil {
		return err
	}
	if n != t.size {
		return raced("the table %v is %d bytes, the manifest says %d", name, n, t.size)
	}
	return nil
}

// tableName returns the name of the table num in the folder dir: LevelDB
// names tables NNNNNN.ldb, and once named them NNNNNN.sst.
func tableName(dir string, num int64) (string, error) {
	name := fmt.Sprintf("%06d.ldb", num)
	if _, err := os.Lstat(filepath.Join(dir, name)); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return name, err
	}
	old := fmt.Sprintf("%06d.sst", num)
	if _, err := os.Lstat(filepath.Join(dir, old)); err == nil {
		return old, nil
	}
	return name, nil
}
