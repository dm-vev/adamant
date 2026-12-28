package session

import (
	"encoding/binary"
	"slices"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

type virtualItemFrame struct {
	id        int32
	facing    cube.Face // outward direction (frame.Facing.Opposite())
	glowing   bool
	item      item.Stack
	rotations int
}

func virtualItemFrameUUID(pos cube.Pos) uuid.UUID {
	var raw [12]byte
	binary.BigEndian.PutUint32(raw[0:4], uint32(int32(pos[0])))
	binary.BigEndian.PutUint32(raw[4:8], uint32(int32(pos[1])))
	binary.BigEndian.PutUint32(raw[8:12], uint32(int32(pos[2])))
	return uuid.NewSHA1(uuid.NameSpaceOID, raw[:])
}

func itemFrameChunkPos(pos cube.Pos) world.ChunkPos {
	return world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
}

// Lock ordering: ex.mu -> s.entityMu.RLock (never acquire ex.mu while holding s.entityMu).
func (s *Session) allocateVirtualItemFrameID(ex *sessionExtras) int32 {
	for {
		id := s.nextRuntimeEntityID()
		s.entityMu.RLock()
		_, entityTaken := s.entities[id]
		s.entityMu.RUnlock()
		if entityTaken {
			continue
		}
		if _, frameTaken := ex.itemFrameByID[id]; !frameTaken {
			return id
		}
	}
}

func (s *Session) itemFrameMetadata(outward cube.Face, st item.Stack, rotations int) []v777.EntityDataEntry {
	data := s.table()
	// In 1.21.6+ (including 26.x / v775-v779), HangingEntity.DATA_DIRECTION is index 8,
	// ItemFrame.DATA_ITEM is index 9, and ItemFrame.DATA_ROTATION is index 10.
	return []v777.EntityDataEntry{
		{Index: 8, Serializer: v777.SerDirection, Value: int32(javaFaceOrdinal(outward))},
		{Index: 9, Serializer: v777.SerItemStack, Value: encodeItemStack(data, st)},
		{Index: 10, Serializer: v777.SerInt, Value: int32(rotations)},
	}
}

func (s *Session) syncVirtualItemFrame(pos cube.Pos, frame block.ItemFrame) {
	if s == nil || s.closing.Load() {
		return
	}
	outward := frame.Facing.Opposite()
	ex := s.extras()
	var removeID int32
	var updateOnlyID int32
	var spawnID int32

	typeName := "minecraft:item_frame"
	if frame.Glowing {
		typeName = "minecraft:glow_item_frame"
	}
	typeID, _, _, typeOK := s.table().ResolveEntityType(typeName)

	// Lock ordering: ex.mu -> s.entityMu.RLock.
	ex.mu.Lock()
	cur, exists := ex.itemFrames[pos]
	if exists && cur.glowing == frame.Glowing && cur.facing == outward {
		cur.item = frame.Item
		cur.rotations = frame.Rotations
		ex.itemFrames[pos] = cur
		updateOnlyID = cur.id
		ex.mu.Unlock()
		s.writePacket(&v777.PlayS2CSetEntityDataPacket{
			EntityID: updateOnlyID,
			Items:    s.itemFrameMetadata(outward, frame.Item, frame.Rotations),
		})
		return
	}
	if exists {
		removeID = cur.id
		s.deleteVirtualItemFrameLocked(ex, pos, cur.id)
	}
	if !typeOK {
		ex.mu.Unlock()
		if removeID != 0 {
			s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{removeID}})
		}
		return
	}
	spawnID = s.allocateVirtualItemFrameID(ex)
	ex.itemFrames[pos] = virtualItemFrame{
		id:        spawnID,
		facing:    outward,
		glowing:   frame.Glowing,
		item:      frame.Item,
		rotations: frame.Rotations,
	}
	ex.itemFrameByID[spawnID] = pos
	cp := itemFrameChunkPos(pos)
	if ex.itemFrameChunks[cp] == nil {
		ex.itemFrameChunks[cp] = make(map[cube.Pos]struct{})
	}
	ex.itemFrameChunks[cp][pos] = struct{}{}
	ex.virtualFrameCount.Store(int32(len(ex.itemFrames)))
	ex.mu.Unlock()

	if removeID != 0 {
		s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{removeID}})
	}
	s.writePacket(&v777.PlayS2CAddEntityPacket{
		EntityID: spawnID,
		UUID:     virtualItemFrameUUID(pos),
		TypeID:   typeID,
		Pos:      v777.Vec3{X: float64(pos[0]), Y: float64(pos[1]), Z: float64(pos[2])},
		Data:     int32(javaFaceOrdinal(outward)),
	})
	s.writePacket(&v777.PlayS2CSetEntityDataPacket{
		EntityID: spawnID,
		Items:    s.itemFrameMetadata(outward, frame.Item, frame.Rotations),
	})
}

func (s *Session) deleteVirtualItemFrameLocked(ex *sessionExtras, pos cube.Pos, id int32) {
	delete(ex.itemFrames, pos)
	delete(ex.itemFrameByID, id)
	cp := itemFrameChunkPos(pos)
	if set := ex.itemFrameChunks[cp]; set != nil {
		delete(set, pos)
		if len(set) == 0 {
			delete(ex.itemFrameChunks, cp)
		}
	}
	ex.virtualFrameCount.Store(int32(len(ex.itemFrames)))
}

func (s *Session) removeVirtualItemFrame(pos cube.Pos) {
	if s == nil {
		return
	}
	ex := s.extras()
	if ex.virtualFrameCount.Load() == 0 {
		return
	}
	ex.mu.Lock()
	cur, ok := ex.itemFrames[pos]
	if ok {
		s.deleteVirtualItemFrameLocked(ex, pos, cur.id)
	}
	ex.mu.Unlock()
	if ok {
		s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{cur.id}})
	}
}

func (s *Session) removeVirtualItemFramesInChunk(cp world.ChunkPos) {
	if s == nil {
		return
	}
	ex := s.extras()
	if ex.virtualFrameCount.Load() == 0 {
		return
	}
	var ids []int32
	ex.mu.Lock()
	if set := ex.itemFrameChunks[cp]; len(set) > 0 {
		ids = make([]int32, 0, len(set))
		for pos := range set {
			if cur, ok := ex.itemFrames[pos]; ok {
				ids = append(ids, cur.id)
				delete(ex.itemFrameByID, cur.id)
				delete(ex.itemFrames, pos)
			}
		}
		delete(ex.itemFrameChunks, cp)
		ex.virtualFrameCount.Store(int32(len(ex.itemFrames)))
	}
	ex.mu.Unlock()
	if len(ids) > 0 {
		s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: ids})
	}
}

func (s *Session) clearVirtualItemFrames() {
	if s == nil {
		return
	}
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.itemFrames)
	clear(ex.itemFrameByID)
	clear(ex.itemFrameChunks)
	ex.virtualFrameCount.Store(0)
	ex.mu.Unlock()
}

func (s *Session) syncChunkItemFrames(cp world.ChunkPos, col *world.Column) {
	if s == nil || col == nil || s.closing.Load() {
		return
	}
	var staleIDs []int32
	ex := s.extras()
	ex.mu.Lock()
	if set := ex.itemFrameChunks[cp]; len(set) > 0 {
		for pos := range set {
			if _, ok := col.BlockEntities[pos].(block.ItemFrame); !ok {
				if cur, exists := ex.itemFrames[pos]; exists {
					staleIDs = append(staleIDs, cur.id)
					delete(ex.itemFrameByID, cur.id)
					delete(ex.itemFrames, pos)
				}
				delete(set, pos)
			}
		}
		if len(set) == 0 {
			delete(ex.itemFrameChunks, cp)
		}
		ex.virtualFrameCount.Store(int32(len(ex.itemFrames)))
	}
	ex.mu.Unlock()
	if len(staleIDs) > 0 {
		s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: slices.Clone(staleIDs)})
	}
	for pos, b := range col.BlockEntities {
		if frame, ok := b.(block.ItemFrame); ok {
			s.syncVirtualItemFrame(pos, frame)
		}
	}
}

func (s *Session) hasVirtualItemFrame(pos cube.Pos) bool {
	if s == nil {
		return false
	}
	ex := s.extras()
	if ex.virtualFrameCount.Load() == 0 {
		return false
	}
	ex.mu.Lock()
	_, ok := ex.itemFrames[pos]
	ex.mu.Unlock()
	return ok
}

func (s *Session) lookupVirtualItemFrame(id int32) (cube.Pos, bool) {
	if s == nil {
		return cube.Pos{}, false
	}
	ex := s.extras()
	if ex.virtualFrameCount.Load() == 0 {
		return cube.Pos{}, false
	}
	ex.mu.Lock()
	pos, ok := ex.itemFrameByID[id]
	ex.mu.Unlock()
	return pos, ok
}
