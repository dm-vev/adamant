package mcdb

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// StoreColumn stores a world.Column at a position and dimension in the DB. An
// error is returned if storing was unsuccessful.
func (db *DB) StoreColumn(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if err := db.storeColumn(nil, dbKey{pos: pos, dim: dim}, col, true); err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, err)
	}
	return nil
}

// StoreColumnActors stores the entities, block entities, scheduled ticks
// and inhabited time of a column, leaving its blocks, biomes and
// post-processing marks as the DB holds them. It implements
// world.ActorStorer.
func (db *DB) StoreColumnActors(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if err := db.storeColumn(nil, dbKey{pos: pos, dim: dim}, col, false); err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, err)
	}
	return nil
}

var (
	chunkVersionBytes          = [1]byte{chunkVersion}
	finalisationPopulatedBytes = [4]byte{finalisationPopulated}
	zeroInhabitedTimeBytes     [8]byte
)

type preparedActors struct {
	entities      []encodedEntity
	blockEntities []byte
	scheduled     []byte
	inhabitedTime []byte
	components    []byte
}

// storeColumn writes directly when c is nil. An actor-only store has no
// chunk and leaves the block and post-processing keys untouched.
func (db *DB) storeColumn(c *Commit, k dbKey, col *chunk.Column, blocks bool) error {
	if c != nil && c.ended.Load() {
		return errCommitEnded
	}
	if col == nil || (blocks && col.Chunk == nil) {
		return errors.New("missing column or chunk")
	}
	var postProcessing []byte
	var err error
	if blocks {
		postProcessing, err = encodePostProcessing(col.PostProcessing, k.dim)
		if err != nil {
			return fmt.Errorf("encode Adamant post-processing markers: %w", err)
		}
	}
	actors, err := db.prepareActors(k, col)
	if err != nil {
		return err
	}
	var data chunk.SerialisedData
	if blocks {
		data = chunk.Encode(col.Chunk, chunk.DiskEncoding)
	}

	// The entity list uses "digp" followed by the same position and
	// dimension that prefix all the other column keys.
	var keyBuf [64]byte
	idsKey := appendIndex(append(keyBuf[:0], keyEntityIdentifiers...), k.pos, k.dim)
	prefix := idsKey[len(keyEntityIdentifiers):]
	var g getter = ldbGetter{db}
	if c != nil {
		g = c
	}

	// A moving entity may have been stored in another column. Decide
	// which records to delete before changing any key in the commit.
	db.emu.Lock()
	defer db.emu.Unlock()
	removed, err := db.removedEntities(g, k, idsKey, actors.entities)
	if err != nil {
		return err
	}
	w := columnWriter{commit: c}
	if c == nil {
		w.direct = db.direct()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.ended.Load() {
			return errCommitEnded
		}
	}
	if blocks {
		writeColumnBlocks(w, prefix, data, col.Chunk.Range(), postProcessing)
	}
	writeEntities(w, idsKey, actors.entities, removed)
	writeActors(w, prefix, actors)
	if w.direct != nil {
		return w.direct.flush()
	}
	return nil
}

// columnWriter writes to a direct batch or stages a complete column under
// one acquisition of Commit.mu. Commit cannot publish a partial column.
// Both paths copy the key before the next write reuses its buffer.
type columnWriter struct {
	direct *directStore
	commit *Commit
}

func (w columnWriter) put(key, value []byte) {
	if w.commit != nil {
		w.commit.addLocked(commitOp{key: key, value: value})
	} else {
		w.direct.put(key, value)
	}
}

func (w columnWriter) delete(key []byte) {
	if w.commit != nil {
		w.commit.addLocked(commitOp{key: key, del: true})
	} else {
		w.direct.delete(key)
	}
}

func writeColumnBlocks(w columnWriter, prefix []byte, data chunk.SerialisedData, r cube.Range, postProcessing []byte) {
	w.put(append(prefix, keyVersion), chunkVersionBytes[:])
	biomes := make([]byte, 512+len(data.Biomes))
	copy(biomes[512:], data.Biomes)
	w.put(append(prefix, key3DData), biomes)
	key := prefix
	key = append(key, keySubChunkData, 0)
	for i, sub := range data.SubChunks {
		key[len(key)-1] = byte(i + (r[0] >> 4))
		// DiskEncoding normally provides an explicit three-byte empty
		// subchunk. A missing payload must also clear any older blocks.
		writeOptional(w, key, sub)
	}
	w.put(append(prefix, keyFinalisation), finalisationPopulatedBytes[:])
	writeOptional(w, append(prefix, keyAdamantPostProcessing...), postProcessing)
}

// prepareActors encodes every fallible payload before mutating the store so a
// failed StoreColumn or StoreColumnActors never leaves partial keys in a Commit.
func (db *DB) prepareActors(k dbKey, col *chunk.Column) (preparedActors, error) {
	entities, err := encodeEntities(k, col.Entities)
	if err != nil {
		return preparedActors{}, err
	}
	blockEntities, err := encodeBlockEntities(col.BlockEntities)
	if err != nil {
		return preparedActors{}, err
	}
	scheduled, err := db.encodeScheduledUpdates(col.ScheduledTicks)
	if err != nil {
		return preparedActors{}, err
	}
	var components []byte
	if len(col.Components) != 0 {
		components, err = nbt.MarshalEncoding(col.Components, nbt.LittleEndian)
		if err != nil {
			return preparedActors{}, fmt.Errorf("store chunk components: %w", err)
		}
	}
	var inhabitedTime []byte
	if col.InhabitedTime == 0 {
		inhabitedTime = zeroInhabitedTimeBytes[:]
	} else {
		inhabitedTime = make([]byte, 8)
		binary.LittleEndian.PutUint64(inhabitedTime, col.InhabitedTime)
	}
	return preparedActors{
		entities:      entities,
		blockEntities: blockEntities,
		scheduled:     scheduled,
		inhabitedTime: inhabitedTime,
		components:    components,
	}, nil
}

func writeActors(w columnWriter, prefix []byte, actors preparedActors) {
	w.delete(append(prefix, keyEntitiesOld))
	writeOptional(w, append(prefix, keyBlockEntities), actors.blockEntities)
	writeOptional(w, append(prefix, keyPendingScheduledTicks), actors.scheduled)
	w.put(append(prefix, keyAdamantInhabitedTime...), actors.inhabitedTime)
	writeOptional(w, append(prefix, keyAdamantChunkComponents...), actors.components)
}

func writeOptional(w columnWriter, key, value []byte) {
	if len(value) == 0 {
		w.delete(key)
	} else {
		w.put(key, value)
	}
}
