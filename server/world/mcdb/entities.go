package mcdb

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (db *DB) entities(g getter, k dbKey) ([]chunk.Entity, error) {
	// https://learn.microsoft.com/en-us/minecraft/creator/documents/actorstorage
	var keyBuf [len(keyEntity) + 8]byte
	ids, err := g.get(appendIndex(append(keyBuf[:0], keyEntityIdentifiers...), k.pos, k.dim))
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
		data, err := g.get(appendEntityIndex(keyBuf[:0], id))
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

type encodedEntity struct {
	id   int64
	data []byte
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

// removedEntities finds records no longer listed here that are still owned
// by this column. The caller holds emu through the subsequent write.
func (db *DB) removedEntities(g getter, k dbKey, idsKey []byte, encoded []encodedEntity) ([]int64, error) {
	previous, err := g.get(idsKey)
	if errors.Is(err, leveldb.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store entities: read chunk entity IDs: %w", err)
	}
	if len(previous)%8 != 0 {
		db.conf.Log.Error("store entities: previous entity ID list has trailing bytes", "len", len(previous))
	}
	kept := make(map[int64]struct{}, len(encoded))
	for _, e := range encoded {
		kept[e.id] = struct{}{}
	}

	var removed []int64
	for len(previous) >= 8 {
		id := int64(binary.LittleEndian.Uint64(previous))
		previous = previous[8:]
		if _, ok := kept[id]; ok {
			continue
		}
		data, err := g.get(entityIndex(id))
		if errors.Is(err, leveldb.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("store entities: read entity %d: %w", id, err)
		}
		if ownsEntity(k, data) {
			removed = append(removed, id)
		}
	}
	return removed, nil
}

func writeEntities(w columnWriter, idsKey []byte, encoded []encodedEntity, removed []int64) {
	if len(encoded) == 0 && len(removed) == 0 {
		w.delete(idsKey)
		return
	}
	var keyBuf [len(keyEntity) + 8]byte
	ids := make([]byte, 0, 8*len(encoded))
	for _, e := range encoded {
		w.put(appendEntityIndex(keyBuf[:0], e.id), e.data)
		ids = binary.LittleEndian.AppendUint64(ids, uint64(e.id))
	}
	for _, id := range removed {
		w.delete(appendEntityIndex(keyBuf[:0], id))
	}
	writeOptional(w, idsKey, ids)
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
func ownsEntity(k dbKey, data []byte) bool {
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

// blockPosFromNBT returns a position from the X, Y and Z components stored in the NBT data map passed. The
// map is assumed to have an 'x', 'y' and 'z' key.
func blockPosFromNBT(data map[string]any) cube.Pos {
	x, _ := data["x"].(int32)
	y, _ := data["y"].(int32)
	z, _ := data["z"].(int32)
	return cube.Pos{int(x), int(y), int(z)}
}
