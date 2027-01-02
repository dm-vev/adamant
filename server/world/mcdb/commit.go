package mcdb

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/server/world"
)

// commitOp is a write of a commit: a put of value, or a delete.
type commitOp struct {
	key, value []byte
	del        bool
}

// Commit holds the writes of one checkpoint to a DB and writes them all
// together: as one leveldb.Batch written with Sync, or, if they take more
// than 32 MiB, through a transaction, whose tables and manifest goleveldb
// syncs. A crash leaves the database with all of them or none. The writes
// made through a Commit are read back through it until it was committed.
// It implements world.Commit: the worlds of a checkpoint write their
// columns, data, maps, dragon fight and position tracking through it, and
// SaveSettings gives it the settings of the checkpoint. Players.Save puts
// the records of players in it too while it is open.
type Commit struct {
	db *DB

	mu       sync.Mutex
	ops      []commitOp
	index    map[string]int
	keySlabs [][]byte
	keySlab  []byte
	size     int
	// players holds the keys of must-survive (disconnect) player records
	// saved into the commit, which a failed or discarded commit writes again
	// at once. Checkpoint-captured online player writes saved via
	// SaveCheckpointPlayer are intentionally excluded so a failed commit does
	// not advance online players ahead of failed chunks.
	players   map[string]bool
	settings  *world.Settings
	ticks     map[world.Dimension]int64
	fight     map[string]any
	done      bool
	aborted   bool
	committed bool
	// ended is set with done, for writes to refuse a commit ended.
	ended atomic.Bool
}

const commitKeySlabSize = 64 << 10

// errCommitEnded is the error of a write into a commit committed or
// discarded.
var errCommitEnded = errors.New("commit: committed or discarded already")

var (
	_ world.Commit      = (*Commit)(nil)
	_ world.ActorStorer = (*Commit)(nil)
	_ world.ActorStorer = (*DB)(nil)
)

// BeginCommit opens a commit of the DB. Until it is committed or
// discarded, the records of players saved go into it. One commit is open
// at a time: BeginCommit discards one still open.
func (db *DB) BeginCommit() world.Commit {
	c := &Commit{db: db, index: map[string]int{}, players: map[string]bool{}, ticks: map[world.Dimension]int64{}}
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if db.closed {
		c.end()
		return c
	}
	if old := db.open; old != nil {
		db.restorePlayers(old)
		old.end()
	}
	db.open = c
	return c
}

func (c *Commit) get(key []byte) ([]byte, error) {
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return nil, errCommitEnded
	}
	i, ok := c.index[string(key)]
	var op commitOp
	if ok {
		op = c.ops[i]
	}
	c.mu.Unlock()
	if !ok {
		return c.db.ldb.Get(key, nil)
	}
	if op.del {
		return nil, leveldb.ErrNotFound
	}
	return slices.Clone(op.value), nil
}

// put records a write of key and value. Commit copies key into its internal slab;
// callers hand ownership of value to the commit (external entry points clone caller-owned buffers first).
func (c *Commit) put(key, value []byte) error {
	c.mu.Lock()
	err := c.add(commitOp{key: key, value: value})
	c.mu.Unlock()
	return err
}

// delete records a deletion of key. Commit copies key into its internal slab.
func (c *Commit) delete(key []byte) error {
	c.mu.Lock()
	err := c.add(commitOp{key: key, del: true})
	c.mu.Unlock()
	return err
}

// commitWrite adapts Commit to store while capturing any errCommitEnded
// returned by writes that race with Commit or Discard.
type commitWrite struct {
	c   *Commit
	err error
}

func (w *commitWrite) get(key []byte) ([]byte, error) { return w.c.get(key) }
func (w *commitWrite) put(key, value []byte) {
	if w.err == nil {
		w.err = w.c.put(key, value)
	}
}
func (w *commitWrite) delete(key []byte) {
	if w.err == nil {
		w.err = w.c.delete(key)
	}
}
func (w *commitWrite) keys(prefix []byte, f func(key []byte)) error { return w.c.keys(prefix, f) }

// allocKey copies key into an immutable slab owned by c and returns both the
// slice and a string view sharing those immutable bytes. The caller holds mu.
func (c *Commit) allocKey(key []byte) ([]byte, string) {
	if len(key) > commitKeySlabSize {
		cp := slices.Clone(key)
		return cp, unsafe.String(unsafe.SliceData(cp), len(cp))
	}
	if len(c.keySlab)+len(key) > cap(c.keySlab) {
		c.keySlab = make([]byte, 0, commitKeySlabSize)
		c.keySlabs = append(c.keySlabs, c.keySlab)
	}
	start := len(c.keySlab)
	c.keySlab = append(c.keySlab, key...)
	k := c.keySlab[start : start+len(key) : start+len(key)]
	return k, unsafe.String(unsafe.SliceData(k), len(k))
}

// add records op while the commit is open. The caller holds mu.
func (c *Commit) add(op commitOp) error {
	if c.ended.Load() || c.index == nil {
		return errCommitEnded
	}
	c.addLocked(op)
	return nil
}

// addLocked overwrites an earlier write of the same key in place. The
// caller holds mu and has checked that the commit is still open.
func (c *Commit) addLocked(op commitOp) {
	if i, ok := c.index[string(op.key)]; ok {
		old := c.ops[i]
		c.size -= len(old.key) + len(old.value)
		op.key = old.key
		c.ops[i] = op
		c.size += len(op.key) + len(op.value)
		return
	}
	keySlice, keyStr := c.allocKey(op.key)
	op.key = keySlice
	c.index[keyStr] = len(c.ops)
	c.ops = append(c.ops, op)
	c.size += len(op.key) + len(op.value)
}

func (c *Commit) keys(prefix []byte, f func(key []byte)) error {
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return errCommitEnded
	}
	if c.committed || c.index == nil {
		c.mu.Unlock()
		return c.db.prefixKeys(prefix, f)
	}
	c.mu.Unlock()
	held := map[string]bool{}
	err := c.db.prefixKeys(prefix, func(key []byte) {
		held[string(key)] = true
	})
	if err != nil {
		return err
	}
	pfx := string(prefix)
	c.mu.Lock()
	if c.aborted {
		c.mu.Unlock()
		return errCommitEnded
	}
	if c.committed || c.index == nil {
		// Commit.Commit succeeded while we scanned pre-commit keys; re-scan
		// so the caller sees committed additions and deletions.
		c.mu.Unlock()
		return c.db.prefixKeys(prefix, f)
	}
	for key, i := range c.index {
		if strings.HasPrefix(key, pfx) {
			held[key] = !c.ops[i].del
		}
	}
	c.mu.Unlock()
	keys := make([]string, 0, len(held))
	for key, ok := range held {
		if ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		f([]byte(key))
	}
	return nil
}

// Size returns the bytes of the writes held.
func (c *Commit) Size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size
}

// Close discards the commit.
func (c *Commit) Close() error {
	c.Discard()
	return nil
}

// Discard drops the writes of the commit, which then holds no more. The
// records of players saved into it are written at once.
func (c *Commit) Discard() {
	c.db.cmu.Lock()
	defer c.db.cmu.Unlock()
	if !c.done {
		c.db.restorePlayers(c)
		c.end()
	}
}

// end ends the commit as aborted. The caller holds cmu.
func (c *Commit) end() {
	c.endState(true)
}

// endState ends the commit, marking it aborted when aborted is true so reads
// fail with errCommitEnded rather than falling through to the database. The
// caller holds cmu.
func (c *Commit) endState(aborted bool) {
	c.done = true
	c.mu.Lock()
	c.ended.Store(true)
	if aborted {
		c.aborted = true
	} else {
		c.committed = true
	}
	c.ops = nil
	c.index = nil
	c.keySlabs = nil
	c.keySlab = nil
	c.mu.Unlock()
	if c.db.open == c {
		c.db.open = nil
	}
}
