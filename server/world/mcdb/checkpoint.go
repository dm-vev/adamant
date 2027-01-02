package mcdb

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
)

// keyCheckpoint holds the record of the last checkpoint committed
// (checkpointRecord).
const keyCheckpoint = "adamant:checkpoint"

// levelDatCheckpointIDKey is the ExtraState (adamant:state) field in level.dat
// storing the ID of the last checkpoint committed.
const levelDatCheckpointIDKey = "checkpoint_id"

// checkpointRecord is the record of a checkpoint the DB holds under
// keyCheckpoint, written in the same commit as the checkpoint: its number,
// the time it was committed, the current tick of each dimension it saved
// and of the settings, and the level.dat of its settings, header included,
// from which Open restores a level.dat older than it.
type checkpointRecord struct {
	ID          int64            `nbt:"id"`
	Time        int64            `nbt:"time"`
	CurrentTick int64            `nbt:"currentTick"`
	Dimensions  map[string]int64 `nbt:"dimensions"`
	LevelDat    []byte           `nbt:"levelDat"`
}

// CheckpointRecord describes the last checkpoint a world database holds, as
// its record adamant:checkpoint says.
type CheckpointRecord struct {
	// ID is the number of the checkpoint, 0 if the database records none.
	ID uint64
	// Time is when the checkpoint was committed, to the second.
	Time time.Time
	// CurrentTick is the current tick of the world the checkpoint saved.
	CurrentTick int64
}

// recordOf returns the CheckpointRecord of r.
func recordOf(r checkpointRecord) CheckpointRecord {
	return CheckpointRecord{ID: uint64(r.ID), Time: time.Unix(r.Time, 0).UTC(), CurrentTick: r.CurrentTick}
}

// LastCheckpoint returns the record of the last checkpoint the DB
// committed. Its ID is 0 if the DB holds none.
func (db *DB) LastCheckpoint() (CheckpointRecord, error) {
	r, ok, err := db.lastCheckpoint()
	if err != nil || !ok {
		return CheckpointRecord{}, err
	}
	return recordOf(r), nil
}

// record encodes the record of checkpoint id, with the level.dat ldat.
func (c *Commit) record(id uint64, ldat *leveldat.Data) ([]byte, error) {
	// The on-disk ID is signed and VerifyBackup requires it to be positive.
	if int64(id) <= 0 {
		return nil, fmt.Errorf("invalid checkpoint ID %d", id)
	}
	var l leveldat.LevelDat
	if err := l.Marshal(*ldat); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := l.Write(&buf); err != nil {
		return nil, err
	}
	r := checkpointRecord{ID: int64(id), Time: ldat.LastPlayed, CurrentTick: ldat.CurrentTick, Dimensions: map[string]int64{}, LevelDat: buf.Bytes()}
	c.mu.Lock()
	for dim, tick := range c.ticks {
		if n, ok := world.DimensionID(dim); ok {
			r.Dimensions[fmt.Sprint(n)] = tick
		}
	}
	c.mu.Unlock()
	return nbt.MarshalEncoding(r, nbt.LittleEndian)
}

// lastCheckpoint reads the record of the last checkpoint committed. ok is
// false if the DB holds none.
func (db *DB) lastCheckpoint() (r checkpointRecord, ok bool, err error) {
	b, err := db.ldb.Get([]byte(keyCheckpoint), nil)
	if errors.Is(err, leveldb.ErrNotFound) {
		return r, false, nil
	} else if err != nil {
		return r, false, err
	}
	if err := nbt.UnmarshalEncoding(b, &r, nbt.LittleEndian); err != nil {
		return r, false, fmt.Errorf("decode %s: %w", keyCheckpoint, err)
	}
	return r, true, nil
}

// levelDatCheckpointID returns the checkpoint ID stored in d's ExtraState, if present.
func levelDatCheckpointID(d *leveldat.Data) (int64, bool) {
	extra := d.ExtraState
	if len(extra) == 0 {
		extra = d.LegacyExtraState
	}
	if extra == nil {
		return 0, false
	}
	id, ok := extra[levelDatCheckpointIDKey].(int64)
	return id, ok
}

// reconcile takes the settings of the last checkpoint the DB committed if
// level.dat is older than it, as a crash between the commit and the write
// of level.dat leaves it: level.dat is written after each commit. found
// reports whether a level.dat was read; if not, the checkpoint's settings
// are taken whenever there is one.
func (db *DB) reconcile(found bool) (bool, error) {
	r, ok, err := db.lastCheckpoint()
	if err != nil || !ok {
		return found, err
	}
	ldatID, hasID := levelDatCheckpointID(db.ldat)
	if found {
		if hasID {
			if r.ID <= ldatID {
				return found, nil
			}
		} else if r.CurrentTick < db.ldat.CurrentTick {
			return found, nil
		}
	}
	l, err := leveldat.Read(bytes.NewReader(r.LevelDat))
	if err != nil {
		return found, fmt.Errorf("read the level.dat of %s: %w", keyCheckpoint, err)
	}
	var data leveldat.Data
	if err := l.Unmarshal(&data); err != nil {
		return found, fmt.Errorf("decode the level.dat of %s: %w", keyCheckpoint, err)
	}
	if found && !hasID && r.CurrentTick == db.ldat.CurrentTick {
		if _, cpHasID := levelDatCheckpointID(&data); !cpHasID {
			return found, nil
		}
	}
	if found {
		if hasID {
			db.conf.Log.Warn("level.dat is older than the last checkpoint: its settings are taken from the checkpoint.", "checkpoint", r.ID, "level.dat checkpoint", ldatID, "level.dat tick", db.ldat.CurrentTick, "checkpoint tick", r.CurrentTick)
		} else {
			db.conf.Log.Warn("level.dat is older than the last checkpoint: its settings are taken from the checkpoint.", "checkpoint", r.ID, "level.dat tick", db.ldat.CurrentTick, "checkpoint tick", r.CurrentTick)
		}
	} else {
		db.conf.Log.Warn("level.dat is missing: the settings are taken from the last checkpoint.", "checkpoint", r.ID)
	}
	*db.ldat = data
	return true, nil
}
