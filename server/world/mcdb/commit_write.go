package mcdb

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
)

// commitBatchLimit is the size of the largest commit written as one
// leveldb.Batch. A larger one is written through a transaction, which
// goleveldb warns is costly for small writes.
var commitBatchLimit = 32 << 20

// commitHook, if not nil, is called by a commit written through a
// transaction once it wrote half of its writes, for tests that crash it
// there.
var commitHook func()

// transactionChunk is the size of the batches a commit writes its
// transaction in.
var transactionChunk = 4 << 20

// Commit writes the writes of the commit to the DB, all together, with the
// record of checkpoint id (keyCheckpoint), and syncs them to disk. The DB
// then takes the settings saved; WriteSettings writes them to level.dat.
// Saves of players wait for it. If it fails, nothing of it was written, and
// the records of players saved into it are written again at once.
func (c *Commit) Commit(id uint64) error {
	db := c.db
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if c.done {
		return errCommitEnded
	}
	aborted := true
	defer func() { c.endState(aborted) }()

	db.lmu.Lock()
	ldat := *db.ldat
	// PutSettings mutates ExtraState in place. Keep the live rules intact
	// until both the checkpoint record and the database write succeed.
	if len(ldat.ExtraState) == 0 && len(ldat.LegacyExtraState) != 0 {
		// Adding only checkpoint_id would mask all legacy rules on reopen.
		ldat.ExtraState = maps.Clone(ldat.LegacyExtraState)
		ldat.LegacyExtraState = nil
	} else {
		ldat.ExtraState = maps.Clone(ldat.ExtraState)
	}
	c.mu.Lock()
	settings := c.settings
	c.mu.Unlock()
	if settings != nil {
		ldat.PutSettings(settings)
	}
	ldat.LastPlayed = time.Now().Unix()
	if ldat.ExtraState == nil {
		ldat.ExtraState = make(map[string]any, 1)
	}
	ldat.ExtraState[levelDatCheckpointIDKey] = int64(id)
	db.lmu.Unlock()
	record, err := c.record(id, &ldat)
	if err != nil {
		db.restorePlayers(c)
		return fmt.Errorf("commit: %w", err)
	}
	if err := c.put([]byte(keyCheckpoint), record); err != nil {
		db.restorePlayers(c)
		return fmt.Errorf("commit: %w", err)
	}

	c.mu.Lock()
	c.ended.Store(true)
	fight := c.fight
	playerOps := c.collectPlayerOpsLocked()
	ops := c.ops
	size := c.size
	c.mu.Unlock()
	if size <= commitBatchLimit {
		if len(ops) > 1024 {
			ops = slices.Clone(ops)
			sortCommitOps(ops)
		}
		err = db.ldb.Write(batchOf(ops, size), &opt.WriteOptions{Sync: true})
	} else {
		ops = slices.Clone(ops)
		err = db.commitTransaction(ops)
	}
	if err != nil {
		db.restorePlayersOps(playerOps)
		return fmt.Errorf("commit: %w", err)
	}
	db.lmu.Lock()
	*db.ldat = ldat
	db.lmu.Unlock()
	if fight != nil {
		db.lmu.Lock()
		db.endFight = fight
		db.lmu.Unlock()
	}
	aborted = false
	return nil
}

// sortCommitOps sorts deduplicated commit ops in ascending LevelDB key order so
// transaction flushes produce disjoint-key L0 tables with minimal L1 overlap.
func sortCommitOps(ops []commitOp) {
	slices.SortFunc(ops, func(a, b commitOp) int { return bytes.Compare(a.key, b.key) })
}

// batchOf returns the batch of the writes passed, in order, pre-sized to avoid
// repeated buffer growth inside leveldb.Batch.
func batchOf(ops []commitOp, size int) *leveldb.Batch {
	b := leveldb.MakeBatch(size + len(ops)*16)
	for _, op := range ops {
		if op.del {
			b.Delete(op.key)
		} else {
			b.Put(op.key, op.value)
		}
	}
	return b
}

// commitTransaction writes the writes passed through a transaction, in sorted
// key order and in reused batches of up to transactionChunk bytes, and commits it.
func (db *DB) commitTransaction(ops []commitOp) error {
	sortCommitOps(ops)
	tr, err := db.ldb.OpenTransaction()
	if err != nil {
		return err
	}
	batch := leveldb.MakeBatch(transactionChunk + 64<<10)
	written, half := 0, len(ops)/2
	for start := 0; start < len(ops); {
		end, size := start, 0
		batch.Reset()
		for end < len(ops) && (end == start || size < transactionChunk) {
			op := ops[end]
			if op.del {
				batch.Delete(op.key)
			} else {
				batch.Put(op.key, op.value)
			}
			size += len(op.key) + len(op.value)
			end++
		}
		if err := tr.Write(batch, nil); err != nil {
			tr.Discard()
			return err
		}
		if written < half && end >= half && commitHook != nil {
			commitHook()
		}
		written, start = end, end
	}
	if err := tr.Commit(); err != nil {
		tr.Discard()
		return err
	}
	return nil
}

// collectPlayerOpsLocked returns non-deleted player ops stored in c. The caller holds c.mu.
func (c *Commit) collectPlayerOpsLocked() []commitOp {
	if len(c.players) == 0 {
		return nil
	}
	ops := make([]commitOp, 0, len(c.players))
	for key := range c.players {
		if i, ok := c.index[key]; ok {
			if op := c.ops[i]; !op.del {
				ops = append(ops, op)
			}
		}
	}
	return ops
}

// restorePlayers writes at once the records of players saved into c, which
// failed to commit. The caller holds cmu.
func (db *DB) restorePlayers(c *Commit) {
	c.mu.Lock()
	ops := c.collectPlayerOpsLocked()
	c.mu.Unlock()
	db.restorePlayersOps(ops)
}

func (db *DB) restorePlayersOps(ops []commitOp) {
	if len(ops) == 0 {
		return
	}
	b := new(leveldb.Batch)
	for _, op := range ops {
		b.Put(op.key, op.value)
	}
	if err := db.writeDirect(b); err != nil {
		db.conf.Log.Error("save players of a failed commit: " + err.Error())
	}
}
