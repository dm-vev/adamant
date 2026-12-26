package mcdb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/df-mc/goleveldb/leveldb/opt"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/mcdb/leveldat"
	"github.com/google/uuid"
)

// DB implements a world provider for the Minecraft world format, which
// is based on a leveldb database.
type DB struct {
	conf Config
	ldb  *leveldb.DB
	dir  string
	ldat *leveldat.Data
	lmu  sync.Mutex
	// wmu serialises the writes of level.dat, which happen outside lmu.
	// It is taken before lmu.
	wmu sync.Mutex
	// emu serialises column stores, which read the stored entity lists
	// and records of other chunks to decide what to delete.
	emu      sync.Mutex
	set      *world.Settings
	endFight map[string]any

	// cmu guards open, the commit open, if any (BeginCommit). A commit
	// holds it while it writes.
	cmu  sync.Mutex
	open *Commit
	// directWrite, if not nil, is called before each write to the
	// database outside a commit, for tests.
	directWrite func()
	// copiesTables is set once a snapshot could not hard-link a table and
	// copied it, which is logged once.
	copiesTables atomic.Bool
	// closed guards DB.Close against double-closing.
	closed bool
}

// getter reads the database, or a commit of it.
type getter interface {
	get(key []byte) ([]byte, error)
}

func worldDataKey(namespace string) []byte { return []byte("adamant:data:" + namespace) }

// Open creates a new provider reading and writing from/to files under the path
// passed using default options. If a world is present at the path, Open will
// parse its data and initialise the world with it. If the data cannot be
// parsed, an error is returned.
func Open(dir string) (*DB, error) {
	var conf Config
	return conf.Open(dir)
}

// SetBlockRegistry updates the block registry used for chunk and scheduled update encoding/decoding.
// It should be called before any columns are loaded or stored.
func (db *DB) SetBlockRegistry(br world.BlockRegistry) {
	if br == nil {
		br = world.DefaultBlockRegistry
	}
	br.Finalize()
	db.conf.Blocks = br
}

// Settings returns the world.Settings of the world loaded by the DB.
func (db *DB) Settings() *world.Settings {
	return db.set
}

// SaveSettings saves the world.Settings passed to the level.dat.
func (db *DB) SaveSettings(s *world.Settings) {
	s = s.Snapshot()
	db.lmu.Lock()
	defer db.lmu.Unlock()
	db.ldat.PutSettings(s)
}

// LoadWorldData reads an opaque Adamant-owned namespaced payload.
func (db *DB) LoadWorldData(namespace string) ([]byte, error) {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.ldb.Get(worldDataKey(namespace), nil)
}

// SaveWorldData writes an opaque Adamant-owned namespaced payload.
func (db *DB) SaveWorldData(namespace string, data []byte) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.putDirect(worldDataKey(namespace), data)
}

type positionTrackLastID struct {
	ID      string `nbt:"id"`
	Version byte   `nbt:"version"`
}

type positionTrackEntry struct {
	Dimension int32   `nbt:"dim"`
	ID        string  `nbt:"id"`
	Position  []int32 `nbt:"pos"`
	Status    byte    `nbt:"status"`
	Version   byte    `nbt:"version"`
}

// LoadPositionTrackingData loads Bedrock's position tracking database.
func (db *DB) LoadPositionTrackingData() (world.PositionTrackingData, error) {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.loadPositionTracking(db.direct())
}

// loadPositionTracking reads the position tracking database from s. The
// caller holds lmu, or s is a commit.
func (db *DB) loadPositionTracking(s store) (world.PositionTrackingData, error) {
	b, err := s.get([]byte(keyPositionTrackLast))
	if errors.Is(err, leveldb.ErrNotFound) {
		hasEntries := false
		if err := s.keys([]byte(keyPositionTrackEntry), func([]byte) { hasEntries = true }); err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("iterate position tracking entries: %w", err)
		}
		if hasEntries {
			return world.PositionTrackingData{}, errors.New("position tracking entries exist without a last ID")
		}
		return world.PositionTrackingData{}, nil
	} else if err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("read position tracking last ID: %w", err)
	}
	var last positionTrackLastID
	if err := nbt.UnmarshalEncoding(b, &last, nbt.LittleEndian); err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("decode position tracking last ID: %w", err)
	}
	next, err := parsePositionTrackID(last.ID)
	if err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("decode position tracking last ID: %w", err)
	}
	data := world.PositionTrackingData{Next: next}
	var keys [][]byte
	if err := s.keys([]byte(keyPositionTrackEntry), func(key []byte) { keys = append(keys, key) }); err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("iterate position tracking entries: %w", err)
	}
	for _, key := range keys {
		value, err := s.get(key)
		if err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("read position tracking entry %q: %w", key, err)
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(string(key), keyPositionTrackEntry), 16, 31)
		if err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry key %q: %w", key, err)
		}
		handle := int32(n)
		if handle == 0 || handle > next {
			return world.PositionTrackingData{}, fmt.Errorf("position tracking entry handle %d exceeds last ID %d", handle, next)
		}
		var entry positionTrackEntry
		if err := nbt.UnmarshalEncoding(value, &entry, nbt.LittleEndian); err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: %w", handle, err)
		}
		if len(entry.Position) != 3 {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: position length is %d", handle, len(entry.Position))
		}
		entryHandle, err := parsePositionTrackID(entry.ID)
		if err != nil || entryHandle != handle {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: invalid ID %q", handle, entry.ID)
		}
		if entry.Status > 1 {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: invalid status %d", handle, entry.Status)
		}
		data.Entries = append(data.Entries, world.PositionTrackingEntry{
			Handle: handle, Position: cube.Pos{int(entry.Position[0]), int(entry.Position[1]), int(entry.Position[2])},
			Dimension: int(entry.Dimension), Active: entry.Status == 0,
		})
	}
	return data, nil
}

// SavePositionTrackingData saves Bedrock's position tracking database.
func (db *DB) SavePositionTrackingData(data world.PositionTrackingData) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	s := db.direct()
	if err := db.savePositionTracking(s, data); err != nil {
		return err
	}
	if err := s.flush(); err != nil {
		return fmt.Errorf("write position tracking data: %w", err)
	}
	return nil
}

// savePositionTracking stores the position tracking database in s.
func (db *DB) savePositionTracking(s store, data world.PositionTrackingData) error {
	if err := s.keys([]byte(keyPositionTrackEntry), s.delete); err != nil {
		return fmt.Errorf("iterate position tracking entries: %w", err)
	}

	last, err := nbt.MarshalEncoding(positionTrackLastID{ID: positionTrackID(data.Next), Version: 1}, nbt.LittleEndian)
	if err != nil {
		return fmt.Errorf("encode position tracking last ID: %w", err)
	}
	s.put([]byte(keyPositionTrackLast), last)
	for _, tracked := range data.Entries {
		if tracked.Handle <= 0 {
			continue
		}
		status := byte(1)
		if tracked.Active {
			status = 0
		}
		entry, err := nbt.MarshalEncoding(positionTrackEntry{
			Dimension: int32(tracked.Dimension), ID: positionTrackID(tracked.Handle),
			Position: []int32{int32(tracked.Position[0]), int32(tracked.Position[1]), int32(tracked.Position[2])},
			Status:   status, Version: 1,
		}, nbt.LittleEndian)
		if err != nil {
			return fmt.Errorf("encode position tracking entry %d: %w", tracked.Handle, err)
		}
		s.put(positionTrackKey(tracked.Handle), entry)
	}
	return nil
}

func positionTrackKey(handle int32) []byte {
	return []byte(keyPositionTrackEntry + fmt.Sprintf("%08x", uint32(handle)))
}

func positionTrackID(handle int32) string {
	return fmt.Sprintf("0x%08x", uint32(handle))
}

func parsePositionTrackID(id string) (int32, error) {
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "0x"), 16, 31)
	return int32(n), err
}

// playerData holds the fields that indicate where player data is stored for a player with a specific UUID.
type playerData struct {
	UUID         string `nbt:"MsaId"`
	ServerID     string `nbt:"ServerId"`
	SelfSignedID string `nbt:"SelfSignedId"`
}

// LoadPlayerSpawnPosition loads the players spawn position stored in the level.dat from their UUID.
func (db *DB) LoadPlayerSpawnPosition(id uuid.UUID) (pos cube.Pos, exists bool, err error) {
	serverData, _, exists, err := db.loadPlayerData(id)
	if !exists || err != nil {
		return cube.Pos{}, exists, err
	}
	x, xOK := serverData["SpawnX"].(int32)
	y, yOK := serverData["SpawnY"].(int32)
	z, zOK := serverData["SpawnZ"].(int32)
	if !xOK || !yOK || !zOK {
		return cube.Pos{}, true, fmt.Errorf("error reading spawn fields from server data for player %v", id)
	}
	return cube.Pos{int(x), int(y), int(z)}, true, nil
}

// loadPlayerData loads the data stored in a LevelDB database for a specific UUID.
func (db *DB) loadPlayerData(id uuid.UUID) (serverData map[string]interface{}, key string, exists bool, err error) {
	data, err := db.ldb.Get([]byte("player_"+id.String()), nil)
	if errors.Is(err, leveldb.ErrNotFound) {
		return nil, "", false, nil
	} else if err != nil {
		return nil, "", true, fmt.Errorf("error reading player data for uuid %v: %w", id, err)
	}

	var d playerData
	if err := nbt.UnmarshalEncoding(data, &d, nbt.LittleEndian); err != nil {
		return nil, "", true, fmt.Errorf("error decoding player data for uuid %v: %w", id, err)
	}
	if d.UUID != id.String() || d.ServerID == "" {
		return nil, d.ServerID, true, fmt.Errorf("invalid player data for uuid %v: %v", id, d)
	}
	serverDB, err := db.ldb.Get([]byte(d.ServerID), nil)
	if err != nil {
		return nil, d.ServerID, true, fmt.Errorf("error reading server data for player %v (%v): %w", id, d.ServerID, err)
	}

	if err := nbt.UnmarshalEncoding(serverDB, &serverData, nbt.LittleEndian); err != nil {
		return nil, d.ServerID, true, fmt.Errorf("error decoding server data for player %v", id)
	}
	return serverData, d.ServerID, true, nil
}

// SavePlayerSpawnPosition saves the player spawn position passed to the levelDB database.
func (db *DB) SavePlayerSpawnPosition(id uuid.UUID, pos cube.Pos) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()

	playerKey := []byte("player_" + id.String())
	_, err := db.ldb.Get(playerKey, nil)
	d := make(map[string]interface{})
	k := "player_server_" + id.String()
	b := new(leveldb.Batch)

	if errors.Is(err, leveldb.ErrNotFound) {
		data, err := nbt.MarshalEncoding(playerData{UUID: id.String(), ServerID: k}, nbt.LittleEndian)
		if err != nil {
			return fmt.Errorf("marshal player data (uuid=%v): %w", id, err)
		}
		b.Put(playerKey, data)
	} else if err != nil {
		return fmt.Errorf("error reading player data for uuid %v: %w", id, err)
	} else if d, k, _, err = db.loadPlayerData(id); err != nil {
		if !errors.Is(err, leveldb.ErrNotFound) {
			return err
		}
		// Dangling player_<uuid> pointing at a missing server compound: recreate it.
		if k == "" {
			k = "player_server_" + id.String()
		}
		d = make(map[string]interface{})
	}
	if d == nil {
		d = make(map[string]interface{})
	}
	d["SpawnX"], d["SpawnY"], d["SpawnZ"] = int32(pos.X()), int32(pos.Y()), int32(pos.Z())

	data, err := nbt.MarshalEncoding(d, nbt.LittleEndian)
	if err != nil {
		return fmt.Errorf("marshal server data for player %v: %w", id, err)
	}
	b.Put([]byte(k), data)
	if err = db.writeDirect(b); err != nil {
		return fmt.Errorf("write server data for player %v: %w", id, err)
	}
	return nil
}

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

func (db *DB) postProcessing(g getter, k dbKey) ([][]uint16, error) {
	data, err := g.get(k.Sum([]byte(keyAdamantPostProcessing)...))
	if err != nil {
		return nil, err
	}
	sections := dimensionSectionCount(k.dim)
	if len(data) < 3 {
		return nil, errors.New("truncated header")
	}
	if data[0] != postProcessingVersion {
		return nil, fmt.Errorf("unsupported version %d", data[0])
	}
	rows := int(binary.LittleEndian.Uint16(data[1:3]))
	if rows > sections {
		return nil, fmt.Errorf("section row count %d exceeds dimension section count %d", rows, sections)
	}
	if rows == 0 {
		if len(data) != 3 {
			return nil, errors.New("unexpected data after empty section rows")
		}
		return nil, nil
	}
	if len(data)-3 < rows*4 {
		return nil, errors.New("truncated section counts")
	}
	out := make([][]uint16, rows)
	offset := 3
	for section := range out {
		count := binary.LittleEndian.Uint32(data[offset : offset+4])
		offset += 4
		if uint64(count) > uint64((len(data)-offset)/2) {
			return nil, fmt.Errorf("truncated markers in section %d", section)
		}
		if count != 0 {
			out[section] = make([]uint16, int(count))
			for i := range out[section] {
				value := binary.LittleEndian.Uint16(data[offset : offset+2])
				offset += 2
				if value&0xf000 != 0 {
					return nil, fmt.Errorf("invalid packed marker 0x%04x in section %d", value, section)
				}
				out[section][i] = value
			}
		}
	}
	if offset != len(data) {
		return nil, errors.New("unexpected trailing marker data")
	}
	return out, nil
}

const postProcessingVersion = 1

func dimensionSectionCount(dim world.Dimension) int {
	r := dim.Range()
	return (r[1] - r[0] + 1) / 16
}

func encodePostProcessing(markers [][]uint16, dim world.Dimension) ([]byte, error) {
	if len(markers) == 0 {
		return nil, nil
	}
	if len(markers) > dimensionSectionCount(dim) || len(markers) > int(^uint16(0)) {
		return nil, fmt.Errorf("section row count %d exceeds supported dimension range", len(markers))
	}
	size := 3 + 4*len(markers)
	maxInt := int(^uint(0) >> 1)
	for section, row := range markers {
		if uint64(len(row)) > uint64(^uint32(0)) {
			return nil, fmt.Errorf("marker count %d in section %d exceeds supported range", len(row), section)
		}
		if len(row) > (maxInt-size)/2 {
			return nil, errors.New("post-processing payload is too large")
		}
		size += 2 * len(row)
		for _, marker := range row {
			if marker&0xf000 != 0 {
				return nil, fmt.Errorf("invalid packed marker 0x%04x in section %d", marker, section)
			}
		}
	}
	data := make([]byte, size)
	data[0] = postProcessingVersion
	binary.LittleEndian.PutUint16(data[1:3], uint16(len(markers)))
	offset := 3
	for _, row := range markers {
		binary.LittleEndian.PutUint32(data[offset:offset+4], uint32(len(row)))
		offset += 4
		for _, marker := range row {
			binary.LittleEndian.PutUint16(data[offset:offset+2], marker)
			offset += 2
		}
	}
	return data, nil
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

	var err error
	for i := range sub {
		y := uint8(i + (r[0] >> 4))
		sub[i], err = g.get(k.Sum(keySubChunkData, y))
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

func (db *DB) entities(g getter, k dbKey) ([]chunk.Entity, error) {
	// https://learn.microsoft.com/en-us/minecraft/creator/documents/actorstorage
	ids, err := g.get(append([]byte(keyEntityIdentifiers), index(k.pos, k.dim)...))
	if errors.Is(err, leveldb.ErrNotFound) {
		// Key not found, try old method of loading entities.
		return db.entitiesOld(g, k)
	}
	if err != nil {
		return nil, err
	}
	if len(ids)%8 != 0 {
		db.conf.Log.Error("entities: entity ID list has trailing bytes", "len", len(ids))
	}
	entities := make([]chunk.Entity, 0, min(len(ids)/8, 256))
	for i := 0; i+8 <= len(ids); i += 8 {
		id := int64(binary.LittleEndian.Uint64(ids[i : i+8]))
		data, err := g.get(entityIndex(id))
		if errors.Is(err, leveldb.ErrNotFound) {
			// A world saved before ownership checks may list an entity whose
			// record another chunk's save removed. The entity is gone, so the
			// rest of the chunk loads and the next save drops the reference.
			db.conf.Log.Debug("skip missing entity record", "ID", id)
			continue
		}
		if err != nil {
			db.conf.Log.Error("read entity: "+err.Error(), "ID", id)
			return nil, err
		}
		ent := chunk.Entity{ID: id, Data: make(map[string]any)}
		if err = nbt.UnmarshalEncoding(data, &ent.Data, nbt.LittleEndian); err != nil {
			db.conf.Log.Error("decode entity nbt: "+err.Error(), "ID", id)
			continue
		}
		entities = append(entities, ent)
	}
	return entities, nil
}

func (db *DB) entitiesOld(g getter, k dbKey) ([]chunk.Entity, error) {
	data, err := g.get(k.Sum(keyEntitiesOld))
	if err != nil {
		return nil, err
	}
	var entities []chunk.Entity

	buf := bytes.NewBuffer(data)
	dec, ok := nbt.NewDecoderWithEncoding(buf, nbt.LittleEndian), false

	for buf.Len() != 0 {
		ent := chunk.Entity{Data: make(map[string]any)}
		if err := dec.Decode(&ent.Data); err != nil {
			return nil, fmt.Errorf("decode entity nbt: %w", err)
		}
		ent.ID, ok = ent.Data["UniqueID"].(int64)
		if !ok {
			db.conf.Log.Error("missing unique ID field, generating random", "data", fmt.Sprint(ent.Data))
			ent.ID = rand.Int64()
		}
		entities = append(entities, ent)
	}
	return entities, nil
}

func (db *DB) blockEntities(g getter, k dbKey) ([]chunk.BlockEntity, error) {
	var blockEntities []chunk.BlockEntity

	data, err := g.get(k.Sum(keyBlockEntities))
	if err != nil {
		return blockEntities, err
	}

	buf := bytes.NewBuffer(data)
	dec := nbt.NewDecoderWithEncoding(buf, nbt.LittleEndian)

	for buf.Len() != 0 {
		be := chunk.BlockEntity{Data: make(map[string]any)}
		if err := dec.Decode(&be.Data); err != nil {
			return blockEntities, fmt.Errorf("decode nbt: %w", err)
		}
		be.Pos = blockPosFromNBT(be.Data)
		blockEntities = append(blockEntities, be)
	}
	return blockEntities, nil
}

func (db *DB) scheduledUpdates(g getter, k dbKey) ([]chunk.SavedScheduledTick, error) {
	data, err := g.get(k.Sum(keyPendingScheduledTicks))
	if err != nil {
		return nil, err
	}
	var saved scheduledUpdatesData
	if err := nbt.UnmarshalEncoding(data, &saved, nbt.LittleEndian); err != nil {
		return nil, fmt.Errorf("read nbt: %w", err)
	}

	updates := make([]chunk.SavedScheduledTick, 0, len(saved.TickList))
	bpe := chunk.BlockPaletteEncoding{Blocks: db.conf.Blocks}
	for _, entry := range saved.TickList {
		pos, err := scheduledTickPosition(entry)
		if err != nil {
			return nil, err
		}
		trigger, ok := entry["time"].(int64)
		if !ok {
			return nil, fmt.Errorf("read scheduled tick at %v: invalid time field", pos)
		}
		state, ok := entry["blockState"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("read scheduled tick at %v: invalid blockState field", pos)
		}
		block, err := bpe.DecodeBlockState(state)
		if err != nil {
			return nil, fmt.Errorf("read scheduled tick at %v: decode block state: %w", pos, err)
		}
		tick := chunk.ScheduledTick{Pos: pos}
		switch state["name"] {
		case "minecraft:water", "minecraft:flowing_water", "minecraft:lava", "minecraft:flowing_lava":
			tick.Kind = chunk.FluidTick
		}
		extra, ok := entry["adamant:state"].(map[string]any)
		if !ok {
			extra, ok = entry["adamant:java"].(map[string]any)
		}
		if ok && len(extra) != 0 {
			var typeOK, kindOK, priorityOK bool
			tick.Type, typeOK = extra["type"].(string)
			kind, validKind := extra["kind"].(uint8)
			tick.Kind = chunk.ScheduledTickKind(kind)
			kindOK = validKind && (tick.Kind == chunk.BlockTick || tick.Kind == chunk.FluidTick)
			tick.Priority, priorityOK = extra["priority"].(int32)
			if !typeOK || tick.Type == "" || !kindOK || !priorityOK {
				return nil, fmt.Errorf("read scheduled tick at %v: invalid tick metadata", pos)
			}
		}
		updates = append(updates, chunk.SavedScheduledTick{
			ScheduledTick: tick,
			Delay:         int32(trigger - int64(saved.CurrentTick)),
			NativeBlock:   block,
		})
	}
	return updates, nil
}

// StoreColumn stores a world.Column at a position and dimension in the DB. An
// error is returned if storing was unsuccessful.
func (db *DB) StoreColumn(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	k := dbKey{pos: pos, dim: dim}
	postProcessing, err := encodePostProcessing(col.PostProcessing, k.dim)
	if err != nil {
		return fmt.Errorf("store column %v (%v): encode Adamant post-processing markers: %w", pos, dim, err)
	}
	actors, err := db.prepareActors(k, col)
	if err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, err)
	}
	data := chunk.Encode(col.Chunk, chunk.DiskEncoding)

	s := db.direct()
	db.writeColumnBlocks(s, k, data, col.Chunk.Range(), postProcessing)
	db.emu.Lock()
	db.applyActorsLocked(s, k, actors)
	err = s.flush()
	db.emu.Unlock()
	if err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, err)
	}
	return nil
}

// StoreColumnActors stores the entities, block entities, scheduled ticks
// and inhabited time of a column, leaving its blocks, biomes and
// post-processing marks as the DB holds them. It implements
// world.ActorStorer.
func (db *DB) StoreColumnActors(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	k := dbKey{pos: pos, dim: dim}
	actors, err := db.prepareActors(k, col)
	if err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, err)
	}
	s := db.direct()
	db.emu.Lock()
	db.applyActorsLocked(s, k, actors)
	err = s.flush()
	db.emu.Unlock()
	if err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, err)
	}
	return nil
}

var (
	chunkVersionValueBytes     [256][1]byte
	finalisationPopulatedBytes = [4]byte{finalisationPopulated, 0, 0, 0}
	zeroInhabitedTimeBytes     [8]byte
)

func init() {
	for i := range chunkVersionValueBytes {
		chunkVersionValueBytes[i][0] = uint8(i)
	}
}

type encodedEntity struct {
	id   int64
	data []byte
}

type preparedActors struct {
	entities      []encodedEntity
	blockEntities []byte
	scheduled     []byte
	inhabitedTime []byte
	components    []byte
}

// storeColumn stores col in s. The entities it no longer holds are deleted
// unless another column stored them since, as s reads back: within a
// commit, a column stored before in the same commit.
func (db *DB) storeColumn(s store, k dbKey, col *chunk.Column) error {
	postProcessing, err := encodePostProcessing(col.PostProcessing, k.dim)
	if err != nil {
		return fmt.Errorf("encode Adamant post-processing markers: %w", err)
	}
	actors, err := db.prepareActors(k, col)
	if err != nil {
		return err
	}
	data := chunk.Encode(col.Chunk, chunk.DiskEncoding)
	db.writeColumnBlocks(s, k, data, col.Chunk.Range(), postProcessing)
	db.applyActors(s, k, actors)
	return nil
}

func (db *DB) writeColumnBlocks(s store, k dbKey, data chunk.SerialisedData, r cube.Range, postProcessing []byte) {
	var keyBuf [64]byte
	db.storeVersion(s, k, chunkVersion, keyBuf[:0])
	db.storeBiomes(s, k, data.Biomes, keyBuf[:0])
	db.storeSubChunks(s, k, data.SubChunks, r, keyBuf[:0])
	db.storeFinalisation(s, k, finalisationPopulated, keyBuf[:0])
	ppKey := k.appendStr(keyBuf[:0], keyAdamantPostProcessing)
	if len(postProcessing) == 0 {
		s.delete(ppKey)
	} else {
		s.put(ppKey, postProcessing)
	}
}

// storeActors stores the entities, block entities, scheduled ticks and
// inhabited time of col in s.
func (db *DB) storeActors(s store, k dbKey, col *chunk.Column) error {
	actors, err := db.prepareActors(k, col)
	if err != nil {
		return err
	}
	db.applyActors(s, k, actors)
	return nil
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

func (db *DB) applyActors(s store, k dbKey, actors preparedActors) {
	db.emu.Lock()
	defer db.emu.Unlock()
	db.applyActorsLocked(s, k, actors)
}

func (db *DB) applyActorsLocked(s store, k dbKey, actors preparedActors) {
	var keyBuf [64]byte
	db.applyEntities(s, k, actors.entities)

	beKey := k.appendTo(keyBuf[:0], keyBlockEntities)
	if len(actors.blockEntities) == 0 {
		s.delete(beKey)
	} else {
		s.put(beKey, actors.blockEntities)
	}
	schedKey := k.appendTo(keyBuf[:0], keyPendingScheduledTicks)
	if len(actors.scheduled) == 0 {
		s.delete(schedKey)
	} else {
		s.put(schedKey, actors.scheduled)
	}
	s.put(k.appendStr(keyBuf[:0], keyAdamantInhabitedTime), actors.inhabitedTime)
	compKey := k.appendStr(keyBuf[:0], keyAdamantChunkComponents)
	if len(actors.components) == 0 {
		s.delete(compKey)
	} else {
		s.put(compKey, actors.components)
	}
}

func (db *DB) storeVersion(s store, k dbKey, ver uint8, keyBuf []byte) {
	s.put(k.appendTo(keyBuf[:0], keyVersion), chunkVersionValueBytes[ver][:])
}

func (db *DB) storeBiomes(s store, k dbKey, biomes []byte, keyBuf []byte) {
	b := make([]byte, 512+len(biomes))
	copy(b[512:], biomes)
	s.put(k.appendTo(keyBuf[:0], key3DData), b)
}

func (db *DB) storeSubChunks(s store, k dbKey, subChunks [][]byte, r cube.Range, keyBuf []byte) {
	base := k.appendTo(keyBuf[:0], keySubChunkData)
	base = append(base, 0)
	yIdx := len(base) - 1
	for i, sub := range subChunks {
		base[yIdx] = byte(i + (r[0] >> 4))
		s.put(base, sub)
	}
}

func (db *DB) storeFinalisation(s store, k dbKey, finalisation uint32, keyBuf []byte) {
	var p []byte
	if finalisation == finalisationPopulated {
		p = finalisationPopulatedBytes[:]
	} else {
		p = make([]byte, 4)
		binary.LittleEndian.PutUint32(p, finalisation)
	}
	s.put(k.appendTo(keyBuf[:0], keyFinalisation), p)
}

func encodeEntities(k dbKey, entities []chunk.Entity) ([]encodedEntity, error) {
	if len(entities) == 0 {
		return nil, nil
	}
	owner := entityOwner(k)
	encoded := make([]encodedEntity, len(entities))
	for i, e := range entities {
		var data map[string]any
		if e.Data == nil {
			data = make(map[string]any, 2)
		} else {
			data = maps.Clone(e.Data)
		}
		data["UniqueID"] = e.ID
		data[entityOwnerKey] = owner
		b, err := nbt.MarshalEncoding(data, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("store entities: encode NBT for entity %d: %w", e.ID, err)
		}
		encoded[i] = encodedEntity{id: e.ID, data: b}
	}
	return encoded, nil
}

func (db *DB) applyEntities(s store, k dbKey, encoded []encodedEntity) {
	var keyBuf [64]byte
	idsKey := append(keyBuf[:0], keyEntityIdentifiers...)
	idsKey = appendIndex(idsKey, k.pos, k.dim)

	// load the ids of the previous entities
	var prevBuf [8]int64
	previousIDs := prevBuf[:0]
	digpPrev, err := s.get(idsKey)
	if err != nil && !errors.Is(err, leveldb.ErrNotFound) {
		db.conf.Log.Error("store entities: read chunk entity IDs: " + err.Error())
	}
	if err == nil {
		if len(digpPrev)%8 != 0 {
			db.conf.Log.Error("store entities: previous entity ID list has trailing bytes", "len", len(digpPrev))
		}
		for i := 0; i+8 <= len(digpPrev); i += 8 {
			previousIDs = append(previousIDs, int64(binary.LittleEndian.Uint64(digpPrev[i:i+8])))
		}
	}

	var entKeyBuf [32]byte
	var newIDSet map[int64]struct{}
	if len(previousIDs) > 0 && len(encoded) > 0 {
		newIDSet = make(map[int64]struct{}, len(encoded))
	}
	for _, e := range encoded {
		s.put(appendEntityIndex(entKeyBuf[:0], e.id), e.data)
		if newIDSet != nil {
			newIDSet[e.id] = struct{}{}
		}
	}

	// Remove entities that left the chunk, unless another chunk already
	// stored them after they moved there.
	for _, uniqueID := range previousIDs {
		if _, keep := newIDSet[uniqueID]; !keep && db.ownsEntity(s, k, uniqueID) {
			s.delete(appendEntityIndex(entKeyBuf[:0], uniqueID))
		}
	}
	if len(encoded) == 0 {
		s.delete(idsKey)
	} else {
		// Save the index of entities in the chunk.
		ids := make([]byte, 0, 8*len(encoded))
		for _, e := range encoded {
			ids = binary.LittleEndian.AppendUint64(ids, uint64(e.id))
		}
		s.put(idsKey, ids)
	}

	// Remove old entity data for this chunk.
	s.delete(k.appendTo(keyBuf[:0], keyEntitiesOld))
}

// entityOwnerKey is the entity record field naming the chunk whose entity
// list holds the entity.
const entityOwnerKey = "adamant:owner"

// entityOwner returns the owner field of entities stored in the chunk k.
func entityOwner(k dbKey) map[string]any {
	dim, _ := world.DimensionID(k.dim)
	return map[string]any{"x": k.pos[0], "z": k.pos[1], "dim": int32(dim)}
}

// ownsEntity reports whether the stored record of the entity belongs to the
// chunk k. Records without an owner field, written before it existed, belong
// to the chunk holding their position.
func (db *DB) ownsEntity(s store, k dbKey, id int64) bool {
	var entKeyBuf [32]byte
	data, err := s.get(appendEntityIndex(entKeyBuf[:0], id))
	if err != nil {
		return false
	}
	var record map[string]any
	if err := nbt.UnmarshalEncoding(data, &record, nbt.LittleEndian); err != nil {
		return true
	}
	if owner, ok := record[entityOwnerKey].(map[string]any); ok {
		want := entityOwner(k)
		return owner["x"] == want["x"] && owner["z"] == want["z"] && owner["dim"] == want["dim"]
	}
	pos, ok := record["Pos"].([]any)
	if !ok || len(pos) != 3 {
		return true
	}
	x, xOK := pos[0].(float32)
	z, zOK := pos[2].(float32)
	if !xOK || !zOK {
		return true
	}
	return world.ChunkPos{int32(math.Floor(float64(x))) >> 4, int32(math.Floor(float64(z))) >> 4} == k.pos
}

func entityIndex(id int64) []byte {
	return appendEntityIndex(make([]byte, 0, len(keyEntity)+8), id)
}

func appendEntityIndex(dst []byte, id int64) []byte {
	dst = append(dst, keyEntity...)
	return binary.LittleEndian.AppendUint64(dst, uint64(id))
}

func encodeBlockEntities(blockEntities []chunk.BlockEntity) ([]byte, error) {
	if len(blockEntities) == 0 {
		return nil, nil
	}

	buf := bytes.NewBuffer(nil)
	enc := nbt.NewEncoderWithEncoding(buf, nbt.LittleEndian)
	for _, b := range blockEntities {
		var data map[string]any
		if b.Data == nil {
			data = make(map[string]any, 3)
		} else {
			data = maps.Clone(b.Data)
		}
		data["x"], data["y"], data["z"] = int32(b.Pos[0]), int32(b.Pos[1]), int32(b.Pos[2])
		if err := enc.Encode(data); err != nil {
			return nil, fmt.Errorf("store block entities: encode nbt at %v: %w", b.Pos, err)
		}
	}
	return buf.Bytes(), nil
}

func (db *DB) encodeScheduledUpdates(updates []chunk.SavedScheduledTick) ([]byte, error) {
	if len(updates) == 0 {
		return nil, nil
	}
	entries := make([]scheduledTickNBT, len(updates))
	palette := chunk.BlockPaletteEncoding{Blocks: db.conf.Blocks}
	for i, tick := range updates {
		if tick.Kind != chunk.BlockTick && tick.Kind != chunk.FluidTick {
			return nil, fmt.Errorf("store scheduled updates: invalid tick kind %d", tick.Kind)
		}
		var extra map[string]any
		if tick.Type != "" {
			extra = map[string]any{
				"type": tick.Type, "kind": uint8(tick.Kind), "priority": tick.Priority,
			}
		}
		entries[i] = scheduledTickNBT{
			BlockState: palette.EncodeBlockState(tick.NativeBlock),
			Time:       int64(tick.Delay),
			X:          int32(tick.Pos[0]), Y: int32(tick.Pos[1]), Z: int32(tick.Pos[2]),
			Extra: extra,
		}
	}
	// BDS stores currentTick as an int and time as a long. Rebasing both to
	// zero retains paused delays; extra queue identity stays outside states.
	data, err := nbt.MarshalEncoding(scheduledUpdatesNBT{TickList: entries}, nbt.LittleEndian)
	if err != nil {
		return nil, fmt.Errorf("store scheduled updates: encode nbt: %w", err)
	}
	return data, nil
}

type scheduledTickNBT struct {
	BlockState any            `nbt:"blockState"`
	Time       int64          `nbt:"time"`
	X          int32          `nbt:"x"`
	Y          int32          `nbt:"y"`
	Z          int32          `nbt:"z"`
	Extra      map[string]any `nbt:"adamant:state,omitempty"`
}

type scheduledUpdatesNBT struct {
	CurrentTick int32              `nbt:"currentTick"`
	TickList    []scheduledTickNBT `nbt:"tickList"`
}

type scheduledUpdatesData struct {
	CurrentTick int32            `nbt:"currentTick"`
	TickList    []map[string]any `nbt:"tickList"`
}

func scheduledTickPosition(data map[string]any) (cube.Pos, error) {
	x, xOK := data["x"].(int32)
	y, yOK := data["y"].(int32)
	z, zOK := data["z"].(int32)
	if !xOK || !yOK || !zOK {
		return cube.Pos{}, fmt.Errorf("read scheduled tick: invalid position fields")
	}
	return cube.Pos{int(x), int(y), int(z)}, nil
}

// NewColumnIterator returns a ColumnIterator that may be used to iterate over all
// position/chunk pairs in a database.
// An IteratorRange r may be passed to specify limits in terms of what chunks
// should be read. r may be set to nil to read all chunks from the DB.
func (db *DB) NewColumnIterator(r *IteratorRange) *ColumnIterator {
	if r == nil {
		r = &IteratorRange{}
	}
	return newColumnIterator(db, r)
}

// WriteSettings writes the settings last passed to SaveSettings to
// level.dat at once, atomically and keeping level.dat_old, as Close does,
// and the name of the world to levelname.txt. It implements
// world.SettingsWriter.
func (db *DB) WriteSettings() error {
	db.wmu.Lock()
	defer db.wmu.Unlock()
	db.lmu.Lock()
	ldat, name, err := db.marshalLevelDat()
	db.lmu.Unlock()
	if err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := db.writeLevelDat(ldat, name); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// marshalLevelDat encodes the level.dat held in memory, with the time it was
// last played set to now, and returns it with the name of the world. The
// caller holds lmu.
func (db *DB) marshalLevelDat() (*leveldat.LevelDat, string, error) {
	db.ldat.LastPlayed = time.Now().Unix()
	var ldat leveldat.LevelDat
	if err := ldat.Marshal(*db.ldat); err != nil {
		return nil, "", err
	}
	return &ldat, db.ldat.LevelName, nil
}

// writeLevelDat writes ldat to level.dat and name to levelname.txt. The
// caller holds wmu.
func (db *DB) writeLevelDat(ldat *leveldat.LevelDat, name string) error {
	if err := ldat.WriteFile(filepath.Join(db.dir, "level.dat")); err != nil {
		return err
	}
	if err := writeFileAtomicSimple(filepath.Join(db.dir, "levelname.txt"), []byte(name)); err != nil {
		return fmt.Errorf("write levelname.txt: %w", err)
	}
	return nil
}

func writeFileAtomicSimple(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(path))
}

func (db *DB) readOnly() bool {
	return db.conf.LDBOptions != nil && db.conf.LDBOptions.ReadOnly
}

func (db *DB) syncWAL() error {
	if db.readOnly() {
		return nil
	}
	return db.ldb.Delete([]byte("adamant:wal_sync"), &opt.WriteOptions{Sync: true})
}

// Close closes the provider, saving any file that might need to be saved, such as the level.dat.
func (db *DB) Close() error {
	// Follow lock order wmu -> cmu -> lmu (Commit.Commit holds cmu -> lmu).
	db.wmu.Lock()
	defer db.wmu.Unlock()
	db.cmu.Lock()
	defer db.cmu.Unlock()
	db.lmu.Lock()
	defer db.lmu.Unlock()
	if db.closed {
		return nil
	}
	db.closed = true

	if old := db.open; old != nil {
		if !db.readOnly() {
			db.restorePlayers(old)
		}
		old.end()
	}

	var err error
	if !db.readOnly() {
		if syncErr := db.syncWAL(); syncErr != nil {
			err = fmt.Errorf("close: sync wal: %w", syncErr)
		}
		ldat, name, marshalErr := db.marshalLevelDat()
		if marshalErr != nil {
			err = errors.Join(err, fmt.Errorf("close: %w", marshalErr))
		} else if writeErr := db.writeLevelDat(ldat, name); writeErr != nil {
			err = errors.Join(err, fmt.Errorf("close: %w", writeErr))
		}
	}
	return errors.Join(err, db.ldb.Close())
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

func (k dbKey) appendTo(dst []byte, p ...byte) []byte {
	dst = appendIndex(dst, k.pos, k.dim)
	return append(dst, p...)
}

func (k dbKey) appendStr(dst []byte, s string) []byte {
	dst = appendIndex(dst, k.pos, k.dim)
	return append(dst, s...)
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

// blockPosFromNBT returns a position from the X, Y and Z components stored in the NBT data map passed. The
// map is assumed to have an 'x', 'y' and 'z' key.
func blockPosFromNBT(data map[string]any) cube.Pos {
	x, _ := data["x"].(int32)
	y, _ := data["y"].(int32)
	z, _ := data["z"].(int32)
	return cube.Pos{int(x), int(y), int(z)}
}
