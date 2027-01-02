package mcdb

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// LoadColumn reads a world.Column from the DB at a position and dimension in
// the DB. If no column at that position exists, errors.Is(err,
// leveldb.ErrNotFound) equals true.
func (db *DB) LoadColumn(pos world.ChunkPos, dim world.Dimension) (*chunk.Column, error) {
	k := dbKey{pos: pos, dim: dim}
	col, err := db.column(ldbGetter{db}, k)
	if err != nil {
		return nil, fmt.Errorf("load column %v (%v): %w", pos, dim, err)
	}
	return col, nil
}

// LoadsConcurrently reports that LoadColumn may be called from several
// goroutines at once, and while columns are stored, as LevelDB reads are:
// the world then reads the columns its loaders are about to ask for ahead of
// its owner.
func (db *DB) LoadsConcurrently() bool { return true }

const chunkVersion = 42

func (db *DB) column(g getter, k dbKey) (*chunk.Column, error) {
	var cdata chunk.SerialisedData
	col := new(chunk.Column)

	ver, err := db.version(g, k)
	if err != nil {
		return nil, fmt.Errorf("read version: %w", err)
	}
	if ver != chunkVersion {
		db.conf.Log.Debug("column: unsupported chunk version, trying to load anyway", "X", k.pos[0], "Z", k.pos[1], "dimension", fmt.Sprint(k.dim), "ver", ver)
	}
	cdata.Biomes, err = db.biomes(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		// Some chunks still use 2D chunk data and might not have this field, in
		// which case we can just move on.
		return nil, fmt.Errorf("read biomes: %w", err)
	}
	cdata.SubChunks, err = db.subChunks(g, k)
	if err != nil {
		return nil, fmt.Errorf("read sub chunks: %w", err)
	}
	col.Chunk, err = chunk.DiskDecode(db.conf.Blocks, cdata, k.dim.Range())
	if err != nil {
		return nil, fmt.Errorf("decode chunk data: %w", err)
	}
	col.Entities, err = db.entities(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		// Not all chunks need to have entities, so an ErrNotFound is fine here.
		return nil, fmt.Errorf("read entities: %w", err)
	}
	col.BlockEntities, err = db.blockEntities(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		// Same as with entities, an ErrNotFound is fine here.
		return nil, fmt.Errorf("read block entities: %w", err)
	}
	col.ScheduledTicks, err = db.scheduledUpdates(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		return nil, fmt.Errorf("read scheduled updates: %w", err)
	}
	col.PostProcessing, err = db.postProcessing(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		return nil, fmt.Errorf("read Adamant post-processing markers: %w", err)
	}
	if errors.Is(err, leveldb.ErrNotFound) {
		col.PostProcessing = nil
	}
	inhabitedTime, err := g.get(k.Sum([]byte(keyAdamantInhabitedTime)...))
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		return nil, fmt.Errorf("read Adamant inhabited time: %w", err)
	}
	if err == nil {
		if len(inhabitedTime) != 8 {
			return nil, fmt.Errorf("read Adamant inhabited time: expected 8 bytes, got %d", len(inhabitedTime))
		}
		col.InhabitedTime = binary.LittleEndian.Uint64(inhabitedTime)
	}
	col.Components, err = db.chunkComponents(g, k)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		return nil, fmt.Errorf("read Adamant chunk components: %w", err)
	}

	return col, nil
}

func (db *DB) chunkComponents(g getter, k dbKey) (map[string]any, error) {
	data, err := g.get(k.Sum([]byte(keyAdamantChunkComponents)...))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	comps := make(map[string]any)
	if err := nbt.UnmarshalEncoding(data, &comps, nbt.LittleEndian); err != nil {
		return nil, err
	}
	return comps, nil
}

func (db *DB) version(g getter, k dbKey) (byte, error) {
	p, err := g.get(k.Sum(keyVersion))
	if errors.Is(err, leveldb.ErrNotFound) {
		// Although the version at `keyVersion` may not be found, there is
		// another `keyVersionOld` where the version may be found.
		if p, err = g.get(k.Sum(keyVersionOld)); err != nil {
			return 0, err
		}
	}
	if err != nil {
		return 0, err
	}
	if n := len(p); n != 1 {
		return 0, fmt.Errorf("expected 1 version byte, got %v", n)
	}
	return p[0], nil
}

func (db *DB) biomes(g getter, k dbKey) ([]byte, error) {
	biomes, err := g.get(k.Sum(key3DData))
	if err != nil {
		return nil, err
	}
	// The first 512 bytes is a heightmap (16*16 int16s), the biomes follow. We
	// calculate a heightmap on startup so the heightmap can be discarded.
	if n := len(biomes); n <= 512 {
		return nil, fmt.Errorf("expected at least 513 bytes for 3D data, got %v", n)
	}
	return biomes[512:], nil
}

func (db *DB) subChunks(g getter, k dbKey) ([][]byte, error) {
	r := k.dim.Range()
	sub := make([][]byte, (r.Height()>>4)+1)

	key := k.Sum(keySubChunkData, 0)
	var err error
	for i := range sub {
		key[len(key)-1] = byte(i + (r[0] >> 4))
		sub[i], err = g.get(key)
		if errors.Is(err, leveldb.ErrNotFound) {
			// No sub chunk present at this Y level. We skip this one and move
			// to the next, which might still be present.
			continue
		} else if err != nil {
			return nil, fmt.Errorf("sub chunk %v: %w", int8(i), err)
		}
	}
	return sub, nil
}

// dbKey holds a position and dimension.
type dbKey struct {
	pos world.ChunkPos
	dim world.Dimension
}

// Sum converts k to its []byte representation and appends p in a single
// allocation.
func (k dbKey) Sum(p ...byte) []byte {
	dim, _ := world.DimensionID(k.dim)
	base := 8
	if dim != 0 {
		base = 12
	}
	b := make([]byte, base+len(p))
	binary.LittleEndian.PutUint32(b, uint32(k.pos[0]))
	binary.LittleEndian.PutUint32(b[4:], uint32(k.pos[1]))
	if dim != 0 {
		binary.LittleEndian.PutUint32(b[8:], uint32(dim))
	}
	copy(b[base:], p)
	return b
}

// index returns a byte buffer holding the written index of the chunk position passed. If the dimension passed
// is not world.Overworld, the length of the index returned is 12. It is 8 otherwise.
func index(position world.ChunkPos, d world.Dimension) []byte {
	return appendIndex(make([]byte, 0, 12), position, d)
}

func appendIndex(dst []byte, position world.ChunkPos, d world.Dimension) []byte {
	dim, _ := world.DimensionID(d)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(position[0]))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(position[1]))
	if dim != 0 {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(dim))
	}
	return dst
}
