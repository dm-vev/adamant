package session

import (
	"crypto/sha256"
	"encoding/binary"
	"image/color"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func overworldClockRegistryID(data *javadata.Table) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	id, _ := data.RegistryID("world_clock", "minecraft:overworld")
	return id
}

func (s *Session) tickWorld(tx *world.Tx, c Controllable) error {
	if s == nil || s.closing.Load() {
		return nil
	}
	if err := s.tickKeepAlive(time.Now()); err != nil {
		return err
	}
	s.worldAge.Add(1)

	if w := tx.World(); w != nil && s.chunkLoader != nil {
		if s.chunkLoader.World() != w {
			wasRespawn := s.respawnedChunkReset.Swap(false)
			if wasRespawn && s.currentDim() == w.Dimension() {
				s.completeRespawnWorldSwitch(tx, w, c)
			} else {
				s.switchWorldDimension(tx, w, c)
			}
		} else if s.respawnedChunkReset.Swap(false) {
			s.chunkLoader.ChangeWorld(tx, w)
			pos := c.Position()
			cp := chunkPosFromVec(pos)
			s.dimMu.Lock()
			s.lastChunkPos = cp
			s.dimMu.Unlock()
			s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
			s.chunkLoader.Move(tx, pos)
		}
	}
	s.tickChunks(tx, c)
	return nil
}

func (s *Session) completeRespawnWorldSwitch(tx *world.Tx, w *world.World, c Controllable) {
	diffID, _ := world.DifficultyID(w.Difficulty())
	s.dimMu.Lock()
	s.dim = w.Dimension()
	s.blockReg = w.BlockRegistry()
	s.lastWorldSeed = w.Seed()
	s.hasWorldSeed = true
	s.dimMu.Unlock()

	s.writePacket(&v777.PlayS2CChangeDifficultyPacket{Difficulty: uint8(diffID)})
	s.chunkLoader.ChangeWorld(tx, w)
	pos := c.Position()
	cp := chunkPosFromVec(pos)
	s.dimMu.Lock()
	s.lastChunkPos = cp
	s.dimMu.Unlock()
	s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
	s.chunkLoader.Move(tx, pos)
}

func (s *Session) switchWorldDimension(tx *world.Tx, w *world.World, c Controllable) {
	gm := c.GameMode()
	s.cachedGameMode.Store(GameTypeFromMode(gm))
	spawnInfo := buildCommonSpawnInfo(s.table(), w, gm)
	diffID, _ := world.DifficultyID(w.Difficulty())

	s.dimMu.Lock()
	prevDim := s.dim
	s.dim = w.Dimension()
	s.blockReg = w.BlockRegistry()
	s.lastWorldSeed = w.Seed()
	s.hasWorldSeed = true
	s.resetClientWorldState()
	s.clearSessionWorldExtras()
	s.writePacket(&v777.PlayS2CRespawnPacket{
		CommonPlayerSpawnInfo: spawnInfo,
		DataToKeep:            0x03,
	})
	s.writePacket(&v777.PlayS2CChangeDifficultyPacket{Difficulty: uint8(diffID)})
	s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventLevelChunksStart})
	s.dimMu.Unlock()

	s.chunkLoader.ChangeWorld(tx, w)
	pos := c.Position()
	cp := chunkPosFromVec(pos)
	s.dimMu.Lock()
	s.lastChunkPos = cp
	s.dimMu.Unlock()
	s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
	s.ViewEntityTeleport(c, pos)
	if c != nil && c.H() != nil {
		food := c.Food()
		ex := s.extras()
		ex.mu.Lock()
		ex.lastFood = food
		ex.mu.Unlock()
		s.resyncPlayerStateAfterRespawn(c)
	}
	s.writePacket(&v777.PlayS2CSoundPacket{
		Sound:  soundHolderByName(s.table(), "minecraft:block.portal.travel"),
		Source: v777.SoundSourceBlocks,
		X:      int32(pos[0] * 8),
		Y:      int32(pos[1] * 8),
		Z:      int32(pos[2] * 8),
		Volume: 0.25,
		Pitch:  float32(0.8 + rand.Float64()*0.4),
		Seed:   rand.Int64(),
	})
	if prevDim == world.End && w.Dimension() != world.End && !s.extras().seenCredits.Swap(true) {
		s.extras().showingCredits.Store(true)
		s.writePacket(&v777.PlayS2CGameEventPacket{
			Event: v777.GameEventWinGame,
			Param: 1,
		})
	}
}

func buildCommonSpawnInfo(data *javadata.Table, w *world.World, gm world.GameMode) v777.CommonPlayerSpawnInfo {
	if data == nil {
		data = javadata.Latest()
	}
	dim := w.Dimension()
	dimKey := dimensionIdentifier(dim)
	dimTypeID, _ := data.RegistryID("dimension_type", dimKey)
	gmID, _ := world.GameModeID(gm)
	return v777.CommonPlayerSpawnInfo{
		DimensionTypeID: dimTypeID,
		Dimension:       dimKey,
		HashedSeed:      hashedWorldSeed(w.Seed()),
		GameType:        int32(gmID),
		SeaLevel:        dimensionSeaLevel(dim),
	}
}

func dimensionIdentifier(dim world.Dimension) string {
	switch dim {
	case world.Nether:
		return "minecraft:the_nether"
	case world.End:
		return "minecraft:the_end"
	default:
		return "minecraft:overworld"
	}
}

func dimensionSeaLevel(dim world.Dimension) int32 {
	switch dim {
	case world.Nether:
		return 32
	case world.End:
		return 0
	default:
		return 63
	}
}

func hashedWorldSeed(seed int64) int64 {
	var raw [8]byte
	binary.LittleEndian.PutUint64(raw[:], uint64(seed))
	sum := sha256.Sum256(raw[:])
	return int64(binary.LittleEndian.Uint64(sum[:8]))
}

type animatingPistonState struct {
	headPos   cube.Pos
	extending bool
	hasBase   bool
	baseSID   int32
	hasHead   bool
	headSID   int32
}

func javaFaceOrdinal(f cube.Face) uint8 {
	switch f {
	case cube.FaceDown:
		return 0
	case cube.FaceUp:
		return 1
	case cube.FaceNorth:
		return 2
	case cube.FaceSouth:
		return 3
	case cube.FaceWest:
		return 4
	case cube.FaceEast:
		return 5
	default:
		return 0
	}
}

func (s *Session) clearAnimatingPistonsInChunk(cp world.ChunkPos) {
	ex := s.extras()
	ex.mu.Lock()
	for pos, st := range ex.animatingPistons {
		if (world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}) == cp {
			delete(ex.animatingPistons, pos)
			if st != nil {
				if owner, ok := ex.animatingPistonHeads[st.headPos]; ok && owner == pos {
					delete(ex.animatingPistonHeads, st.headPos)
				}
			}
		}
	}
	for headPos, ownerPos := range ex.animatingPistonHeads {
		if (world.ChunkPos{int32(headPos[0] >> 4), int32(headPos[2] >> 4)}) == cp ||
			(world.ChunkPos{int32(ownerPos[0] >> 4), int32(ownerPos[2] >> 4)}) == cp {
			delete(ex.animatingPistonHeads, headPos)
		}
	}
	ex.mu.Unlock()
}

func (s *Session) clearSessionWorldExtras() {
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.animatingPistons)
	clear(ex.animatingPistonHeads)
	ex.mu.Unlock()
	s.clearVirtualItemFrames()
}

func (s *Session) deferAnimatingPistonUpdate(pos cube.Pos, b world.Block, sid int32) bool {
	ex := s.extras()
	ex.mu.Lock()
	defer ex.mu.Unlock()
	if mb, isMoving := b.(block.MovingBlock); isMoving {
		if _, animating := ex.animatingPistons[mb.PistonPos]; animating {
			return true
		}
	}
	if st, ok := ex.animatingPistons[pos]; ok {
		if _, isPiston := b.(block.Piston); isPiston {
			st.hasBase, st.baseSID = true, sid
			return true
		}
		delete(ex.animatingPistons, pos)
		delete(ex.animatingPistonHeads, st.headPos)
		return false
	}
	if pistonPos, ok := ex.animatingPistonHeads[pos]; ok {
		if st := ex.animatingPistons[pistonPos]; st != nil {
			if st.extending {
				if _, isHead := b.(block.PistonHead); isHead {
					st.hasHead, st.headSID = true, sid
					return true
				}
			} else {
				_, isAir := b.(block.Air)
				if b == nil || isAir {
					st.hasHead, st.headSID = true, sid
					return true
				}
			}
		}
		delete(ex.animatingPistonHeads, pos)
	}
	return false
}

func (s *Session) handlePistonAction(pos cube.Pos, jPos java.Position, t block.PistonAction) {
	headPos := pos.Side(t.Facing)
	ex := s.extras()
	if !t.Finished {
		blockName := "minecraft:piston"
		if t.Sticky {
			blockName = "minecraft:sticky_piston"
		}
		blockID, _, _, _ := s.table().ResolveBlock(blockName)
		b0 := uint8(1)
		if t.Extending {
			b0 = 0
		}
		b1 := javaFaceOrdinal(t.Facing)
		ex.mu.Lock()
		if prev, ok := ex.animatingPistons[pos]; ok && prev != nil && prev.headPos != headPos {
			if owner, ok := ex.animatingPistonHeads[prev.headPos]; ok && owner == pos {
				delete(ex.animatingPistonHeads, prev.headPos)
			}
		}
		ex.animatingPistons[pos] = &animatingPistonState{headPos: headPos, extending: t.Extending}
		ex.animatingPistonHeads[headPos] = pos
		ex.mu.Unlock()
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: b0, B1: b1, BlockID: blockID})
		return
	}
	ex.mu.Lock()
	st := ex.animatingPistons[pos]
	delete(ex.animatingPistons, pos)
	if owner, ok := ex.animatingPistonHeads[headPos]; ok && owner == pos {
		delete(ex.animatingPistonHeads, headPos)
	}
	if st != nil && st.headPos != headPos {
		if owner, ok := ex.animatingPistonHeads[st.headPos]; ok && owner == pos {
			delete(ex.animatingPistonHeads, st.headPos)
		}
	}
	ex.mu.Unlock()
	if st == nil {
		return
	}
	if st.hasBase {
		s.writePacket(&v777.PlayS2CBlockUpdatePacket{Pos: jPos, BlockState: st.baseSID})
	}
	if st.hasHead {
		hp := st.headPos
		s.writePacket(&v777.PlayS2CBlockUpdatePacket{
			Pos:        java.Position{X: int32(hp[0]), Y: int32(hp[1]), Z: int32(hp[2])},
			BlockState: st.headSID,
		})
	}
}

// ViewBlockUpdate enqueues or sends a single-block state update.
func (s *Session) ViewBlockUpdate(pos cube.Pos, b world.Block, layer int) {
	if s == nil || s.closing.Load() {
		return
	}
	bm := blockMapForProtocol(s.table(), s.blockRegistry())
	sid := s.resolveLayeredBlockState(bm, pos, b, layer)
	if layer == 0 && s.deferAnimatingPistonUpdate(pos, b, sid) {
		return
	}

	if s.isBatching() {
		s.blockUpdatesMu.Lock()
		if s.blockUpdates == nil {
			s.blockUpdates = make(map[cube.Pos]int32)
		}
		if s.blockUpdatesLayer0 == nil {
			s.blockUpdatesLayer0 = make(map[cube.Pos]struct{})
		}
		if s.blockEntityUpdates == nil {
			s.blockEntityUpdates = make(map[cube.Pos]world.Block)
		}
		s.blockUpdates[pos] = sid
		if layer == 0 {
			s.blockUpdatesLayer0[pos] = struct{}{}
			if _, ok := b.(world.NBTer); ok {
				s.blockEntityUpdates[pos] = b
			} else {
				delete(s.blockEntityUpdates, pos)
			}
		}
		s.blockUpdatesMu.Unlock()
		return
	}
	s.writePacket(&v777.PlayS2CBlockUpdatePacket{
		Pos:        java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		BlockState: sid,
	})
	if layer == 0 {
		s.syncBlockUpdateExtras(pos, b)
	}
}

func (s *Session) syncBlockUpdateExtras(pos cube.Pos, b world.Block) {
	if frame, ok := b.(block.ItemFrame); ok {
		s.syncVirtualItemFrame(pos, frame)
		return
	}
	s.removeVirtualItemFrame(pos)
	s.sendBlockEntityIfPresent(pos, b)
}

func (s *Session) resolveLayeredBlockState(bm *blockMap, pos cube.Pos, b world.Block, layer int) int32 {
	if layer == 1 {
		primaryRID := s.chunkLayerBlockRID(pos, 0, bm.airRID)
		liqRID := bm.airRID
		if b != nil {
			liqRID = bm.reg.BlockRuntimeID(b)
		}
		sid, _ := bm.mapCell(primaryRID, liqRID, 0)
		return sid
	}
	liq := s.chunkLayerBlockRID(pos, 1, bm.airRID)
	if sid, ok := bm.mapChestState(pos, b, liq != bm.airRID && bm.liquidIsWater(liq)); ok {
		return sid
	}
	if liq != bm.airRID {
		return bm.mapWaterloggedBlock(b, liq)
	}
	return bm.mapBlock(b)
}

func (s *Session) chunkLayerBlockRID(pos cube.Pos, layer uint8, fallback uint32) uint32 {
	if s.chunkLoader == nil {
		return fallback
	}
	col, ok := s.chunkLoader.Chunk(world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)})
	if !ok || col == nil || col.Chunk == nil {
		return fallback
	}
	rng := col.Range()
	if pos[1] < rng.Min() || pos[1] > rng.Max() {
		return fallback
	}
	return col.Block(uint8(pos[0]&15), int16(pos[1]), uint8(pos[2]&15), layer)
}

// ViewBlockUpdates sends batched block updates grouped by 16x16x16 section.
// Packets are built per session because waterlogging resolution depends on
// each session's own loaded chunk state.
func (s *Session) ViewBlockUpdates(u *world.BlockUpdates) {
	if s == nil || s.closing.Load() || u == nil || len(u.Updates) == 0 {
		return
	}
	bm := blockMapForProtocol(s.table(), s.blockRegistry())
	packets, frameUpdates := s.buildBlockUpdatePackets(bm, u.Updates)
	for _, pk := range packets {
		s.writePacket(pk)
	}
	for pos, upd := range frameUpdates {
		if upd.isFrame {
			s.syncVirtualItemFrame(pos, upd.frame)
		} else {
			s.removeVirtualItemFrame(pos)
		}
	}
}

type itemFrameSyncUpdate struct {
	isFrame bool
	frame   block.ItemFrame
}

func (s *Session) chunkLayerBlockRIDCached(pos cube.Pos, layer uint8, fallback uint32, lastCP *world.ChunkPos, lastCol **world.Column, hasLast *bool) uint32 {
	if s.chunkLoader == nil {
		return fallback
	}
	cp := world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
	var col *world.Column
	if *hasLast && cp == *lastCP {
		col = *lastCol
	} else {
		var ok bool
		col, ok = s.chunkLoader.Chunk(cp)
		if !ok {
			col = nil
		}
		*lastCP = cp
		*lastCol = col
		*hasLast = true
	}
	if col == nil || col.Chunk == nil {
		return fallback
	}
	rng := col.Range()
	if pos[1] < rng.Min() || pos[1] > rng.Max() {
		return fallback
	}
	return col.Block(uint8(pos[0]&15), int16(pos[1]), uint8(pos[2]&15), layer)
}

func (s *Session) resolveLayeredBlockStateCached(bm *blockMap, pos cube.Pos, b world.Block, layer int, lastCP *world.ChunkPos, lastCol **world.Column, hasLast *bool) int32 {
	if layer == 1 {
		primaryRID := s.chunkLayerBlockRIDCached(pos, 0, bm.airRID, lastCP, lastCol, hasLast)
		liqRID := bm.airRID
		if b != nil {
			liqRID = bm.reg.BlockRuntimeID(b)
		}
		sid, _ := bm.mapCell(primaryRID, liqRID, 0)
		return sid
	}
	liq := s.chunkLayerBlockRIDCached(pos, 1, bm.airRID, lastCP, lastCol, hasLast)
	if sid, ok := bm.mapChestState(pos, b, liq != bm.airRID && bm.liquidIsWater(liq)); ok {
		return sid
	}
	if liq != bm.airRID {
		return bm.mapWaterloggedBlock(b, liq)
	}
	return bm.mapBlock(b)
}

func (s *Session) buildBlockUpdatePackets(bm *blockMap, updates []world.BlockUpdate) ([]v777.Packet, map[cube.Pos]itemFrameSyncUpdate) {
	states := make(map[cube.Pos]int32, len(updates))
	beByPos := make(map[cube.Pos]world.Block)
	var frameUpdates map[cube.Pos]itemFrameSyncUpdate
	var deferred []cube.Pos
	var lastCP world.ChunkPos
	var lastCol *world.Column
	var hasLast bool

	for _, u := range updates {
		sid := s.resolveLayeredBlockStateCached(bm, u.Pos, u.Block, u.Layer, &lastCP, &lastCol, &hasLast)
		if u.Layer == 0 && s.deferAnimatingPistonUpdate(u.Pos, u.Block, sid) {
			delete(states, u.Pos)
			delete(beByPos, u.Pos)
			deferred = append(deferred, u.Pos)
			continue
		}
		states[u.Pos] = sid
		if u.Layer == 0 {
			if frame, ok := u.Block.(block.ItemFrame); ok {
				if frameUpdates == nil {
					frameUpdates = make(map[cube.Pos]itemFrameSyncUpdate)
				}
				frameUpdates[u.Pos] = itemFrameSyncUpdate{isFrame: true, frame: frame}
				delete(beByPos, u.Pos)
				continue
			}
			if s.hasVirtualItemFrame(u.Pos) {
				if frameUpdates == nil {
					frameUpdates = make(map[cube.Pos]itemFrameSyncUpdate)
				}
				frameUpdates[u.Pos] = itemFrameSyncUpdate{}
			}
			if _, ok := u.Block.(world.NBTer); ok {
				beByPos[u.Pos] = u.Block
			} else {
				delete(beByPos, u.Pos)
			}
		}
	}

	s.blockUpdatesMu.Lock()
	for pos := range states {
		delete(s.blockUpdates, pos)
		delete(s.blockUpdatesLayer0, pos)
		delete(s.blockEntityUpdates, pos)
	}
	for _, pos := range deferred {
		delete(s.blockUpdates, pos)
		delete(s.blockUpdatesLayer0, pos)
		delete(s.blockEntityUpdates, pos)
	}
	s.blockUpdatesMu.Unlock()

	packets := groupBlockUpdatePackets(states)
	for pos, b := range beByPos {
		if info, ok := toJavaBlockEntityInfo(s.table(), pos, b); ok {
			packets = append(packets, blockEntityDataPacket(pos, info))
		}
	}
	return packets, frameUpdates
}

func (s *Session) flushBlockUpdates() {
	if s == nil || s.closing.Load() {
		return
	}
	s.blockUpdatesMu.Lock()
	pending := s.blockUpdates
	pendingLayer0 := s.blockUpdatesLayer0
	pendingBE := s.blockEntityUpdates
	if len(pending) > 0 {
		s.blockUpdates = make(map[cube.Pos]int32)
	}
	if len(pendingLayer0) > 0 {
		s.blockUpdatesLayer0 = make(map[cube.Pos]struct{})
	}
	if len(pendingBE) > 0 {
		s.blockEntityUpdates = make(map[cube.Pos]world.Block)
	}
	s.blockUpdatesMu.Unlock()

	if len(pending) > 0 {
		for _, pk := range groupBlockUpdatePackets(pending) {
			s.writePacket(pk)
		}
	}
	for pos := range pendingLayer0 {
		if frame, ok := pendingBE[pos].(block.ItemFrame); ok {
			s.syncVirtualItemFrame(pos, frame)
		} else {
			s.removeVirtualItemFrame(pos)
		}
	}
	for pos, b := range pendingBE {
		if _, isFrame := b.(block.ItemFrame); isFrame {
			continue
		}
		s.sendBlockEntityIfPresent(pos, b)
	}
	if seq := s.blockAckSeq.Swap(0); seq > 0 {
		s.writePacket(&v777.PlayS2CBlockChangedAckPacket{Sequence: seq})
	}
}

func groupBlockUpdatePackets(states map[cube.Pos]int32) []v777.Packet {
	type secEntry struct {
		pos cube.Pos
		sid int32
	}
	bySec := make(map[v777.SectionPos][]secEntry)
	for pos, sid := range states {
		sp := v777.SectionPos{
			X: int32(pos[0] >> 4),
			Y: int32(pos[1] >> 4),
			Z: int32(pos[2] >> 4),
		}
		bySec[sp] = append(bySec[sp], secEntry{pos: pos, sid: sid})
	}

	out := make([]v777.Packet, 0, len(bySec))
	for sp, items := range bySec {
		if len(items) == 1 {
			it := items[0]
			out = append(out, &v777.PlayS2CBlockUpdatePacket{
				Pos:        java.Position{X: int32(it.pos[0]), Y: int32(it.pos[1]), Z: int32(it.pos[2])},
				BlockState: it.sid,
			})
			continue
		}
		entries := make([]v777.SectionBlockEntry, len(items))
		for i, it := range items {
			entries[i] = v777.SectionBlockEntry{
				LocalPos:   v777.PackSectionLocalPos(it.pos[0], it.pos[1], it.pos[2]),
				BlockState: it.sid,
			}
		}
		out = append(out, &v777.PlayS2CSectionBlocksUpdatePacket{
			SectionPos: sp,
			Blocks:     entries,
		})
	}
	return out
}

func (s *Session) sendBlockEntityIfPresent(pos cube.Pos, b world.Block) {
	if info, ok := toJavaBlockEntityInfo(s.table(), pos, b); ok {
		s.writePacket(blockEntityDataPacket(pos, info))
	}
}

func blockEntityDataPacket(pos cube.Pos, info v777.BlockEntityInfo) *v777.PlayS2CBlockEntityDataPacket {
	tag := info.Tag
	if tag == nil {
		tag = map[string]any{}
	}
	return &v777.PlayS2CBlockEntityDataPacket{
		Pos:    java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		TypeID: info.TypeID,
		Tag:    tag,
	}
}

// ViewBlockAction translates block actions (chests, bells, cracks, pots) to Java packets.
func (s *Session) ViewBlockAction(pos cube.Pos, a world.BlockAction) {
	if s == nil || s.closing.Load() {
		return
	}
	jPos := java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])}
	switch t := a.(type) {
	case block.OpenAction:
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: 1, BlockID: s.javaBlockTypeAt(pos, "minecraft:chest")})
	case block.CloseAction:
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: 0, BlockID: s.javaBlockTypeAt(pos, "minecraft:chest")})
	case block.BellRingAction:
		id, _, _, _ := s.table().ResolveBlock("minecraft:bell")
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: javaFaceOrdinal(t.Bell.RingDirection()), BlockID: id})
	case block.DecoratedPotWobbleAction:
		id, _, _, _ := s.table().ResolveBlock("minecraft:decorated_pot")
		var b1 uint8
		if t.Success {
			b1 = 1
		}
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: b1, BlockID: id})
	case block.EndGatewayCooldownAction:
		id, _, _, _ := s.table().ResolveBlock("minecraft:end_gateway")
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: 0, BlockID: id})
	case block.PistonAction:
		s.handlePistonAction(pos, jPos, t)
	case block.StartCrackAction:
		if bpos, ok := s.breakingAt(); ok && pos == bpos {
			return
		}
		if t.BreakTime > 0 {
			s.writePacket(&v777.PlayS2CBlockDestructionPacket{EntityID: posBreakerID(pos), Pos: jPos, Progress: 0})
		}
	case block.ContinueCrackAction:
		if bpos, ok := s.breakingAt(); ok && pos == bpos {
			return
		}
		if t.BreakTime > 0 {
			s.writePacket(&v777.PlayS2CBlockDestructionPacket{EntityID: posBreakerID(pos), Pos: jPos, Progress: 4})
		}
	case block.StopCrackAction:
		if bpos, ok := s.breakingAt(); ok && pos == bpos {
			return
		}
		s.writePacket(&v777.PlayS2CBlockDestructionPacket{EntityID: posBreakerID(pos), Pos: jPos, Progress: 255})
	}
}

func posBreakerID(pos cube.Pos) int32 {
	h := uint32(pos[0]*73856093 ^ pos[1]*19349663 ^ pos[2]*83492791)
	return int32(h & 0x7fffffff)
}

func (s *Session) javaBlockTypeAt(pos cube.Pos, fallback string) int32 {
	data := s.table()
	bm := blockMapForProtocol(data, s.blockRegistry())
	rid := s.chunkLayerBlockRID(pos, 0, bm.airRID)
	if sid, _ := bm.mapCell(rid, bm.airRID, 0); sid > 0 {
		if name, _, ok := data.BlockStateByID(sid); ok {
			if bid, _, _, ok := data.ResolveBlock(name); ok {
				return bid
			}
		}
	}
	id, _, _, _ := data.ResolveBlock(fallback)
	return id
}

// ViewTime sends a world-clock time update in 26.3 PlayS2CSetTimePacket format.
func (s *Session) ViewTime(t int) {
	if s == nil || s.closing.Load() {
		return
	}
	s.dayTime.Store(int64(t))
	s.sendWorldTime()
}

// ViewTimeCycle toggles whether the overworld clock advances automatically.
func (s *Session) ViewTimeCycle(doDayLightCycle bool) {
	if s == nil || s.closing.Load() {
		return
	}
	s.timePaused.Store(!doDayLightCycle)
	s.sendWorldTime()
}

func (s *Session) sendWorldTime() {
	rate := float32(1.0)
	if s.timePaused.Load() {
		rate = 0.0
	}

	s.writePacket(&v777.PlayS2CSetTimePacket{
		GameTime: s.worldAge.Load(),
		ClockStates: []v777.ClockNetworkState{{
			ClockID:    overworldClockRegistryID(s.table()),
			TotalTicks: s.dayTime.Load(),
			Rate:       rate,
		}},
	})
}

// ViewWorldSpawn sends the world's spawn position to the client.
func (s *Session) ViewWorldSpawn(pos cube.Pos) {
	if s == nil || s.closing.Load() {
		return
	}
	s.writePacket(&v777.PlayS2CSetDefaultSpawnPositionPacket{
		RespawnData: v777.GlobalPos{
			Dimension: dimensionIdentifier(s.currentDim()),
			Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		},
	})
}

// ViewWeather updates rain and thunder state using GameEvent transitions and levels.
func (s *Session) ViewWeather(raining, thunder bool) {
	if s == nil || s.closing.Load() {
		return
	}
	if s.knownWeatherRain.Swap(raining) != raining {
		if raining {
			s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventStartRaining})
			s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventRainLevelChange, Param: 1})
		} else {
			s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventStopRaining})
			s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventRainLevelChange, Param: 0})
		}
	}
	if s.knownWeatherThunder.Swap(thunder) != thunder {
		var level float32
		if thunder {
			level = 1
		}
		s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventThunderLevelChange, Param: level})
	}
}

// ViewParticle renders a world.Particle at pos for the Java client.
func (s *Session) ViewParticle(pos mgl64.Vec3, p world.Particle) {
	if s == nil || s.closing.Load() || p == nil {
		return
	}
	if pb, ok := p.(particle.PunchBlock); ok {
		if bpos, brk := s.breakingAt(); brk && cube.PosFromVec3(pos) == bpos {
			// In Java 26.3 (v777), MultiPlayerGameMode.continueDestroyBlock no longer plays
			// local hit sounds or particles; ServerPlayerGameMode.tick drives them via
			// LevelEvent 2019 (particles) and 2020 (particles + hit sound every 4 ticks).
			if s.codec().Number >= 777 {
				if _, isAir := pb.Block.(block.Air); !isAir && pb.Block != nil {
					eventType := int32(2019)
					if s.worldAge.Load()%4 == 0 {
						eventType = 2020
					}
					s.writePacket(&v777.PlayS2CLevelEventPacket{
						Type: eventType,
						Pos:  java.Position{X: int32(bpos[0]), Y: int32(bpos[1]), Z: int32(bpos[2])},
						Data: int32(javaFaceOrdinal(pb.Face)),
					})
				}
			}
			return
		}
	}
	if s.emitParticleLevelEvent(pos, p) {
		return
	}
	if pk, ok := s.particlePacket(pos, p); ok {
		s.writePacket(pk)
	}
}

func (s *Session) emitParticleLevelEvent(pos mgl64.Vec3, p world.Particle) bool {
	bp := cube.PosFromVec3(pos)
	switch pa := p.(type) {
	case particle.MaceSmash:
		power := pa.Power
		if power <= 0 {
			power = 750
		}
		s.writePacket(&v777.PlayS2CLevelEventPacket{
			Type: 2013, // LevelEvent.PARTICLES_SMASH_ATTACK
			Pos:  java.Position{X: int32(bp[0]), Y: int32(bp[1]), Z: int32(bp[2])},
			Data: int32(power),
		})
		return true
	case particle.BlockBreak:
		sid := blockMapForProtocol(s.table(), s.blockRegistry()).mapBlock(pa.Block)
		if sid <= 0 {
			return true
		}
		if bpos, ok := s.breakingAt(); ok && bp == bpos {
			// Suppress self-echo: the Java client already played LevelEvent 2001 locally.
			return true
		}
		s.writePacket(&v777.PlayS2CLevelEventPacket{
			Type: 2001, // LevelEvent.PARTICLES_DESTROY_BLOCK
			Pos:  java.Position{X: int32(bp[0]), Y: int32(bp[1]), Z: int32(bp[2])},
			Data: sid,
		})
		return true
	}
	return false
}

// ViewNamedParticle renders a named particle identifier at pos.
func (s *Session) ViewNamedParticle(pos mgl64.Vec3, name string, _ world.Dimension) {
	if s == nil || s.closing.Load() {
		return
	}
	opts, ok := resolveSimpleParticleOptions(s.table(), name)
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CLevelParticlesPacket{
		Particle: opts,
		X:        pos[0], Y: pos[1], Z: pos[2],
		Count: 1,
	})
}

func punchBlockParticleCoords(bp cube.Pos, face cube.Face) (x, y, z float64, dx, dy, dz float32) {
	x, y, z = float64(bp[0])+0.5, float64(bp[1])+0.5, float64(bp[2])+0.5
	const offset = 0.55
	const tang = float32(0.25)
	const norm = float32(0.05)
	switch face {
	case cube.FaceDown:
		return x, y - offset, z, tang, norm, tang
	case cube.FaceUp:
		return x, y + offset, z, tang, norm, tang
	case cube.FaceNorth:
		return x, y, z - offset, tang, tang, norm
	case cube.FaceSouth:
		return x, y, z + offset, tang, tang, norm
	case cube.FaceWest:
		return x - offset, y, z, norm, tang, tang
	case cube.FaceEast:
		return x + offset, y, z, norm, tang, tang
	default:
		return x, y + offset, z, tang, norm, tang
	}
}

func (s *Session) particlePacket(pos mgl64.Vec3, p world.Particle) (*v777.PlayS2CLevelParticlesPacket, bool) {
	data := s.table()
	pk := &v777.PlayS2CLevelParticlesPacket{X: pos[0], Y: pos[1], Z: pos[2], Count: 1}
	switch pa := p.(type) {
	case particle.PunchBlock:
		if bpos, ok := s.breakingAt(); ok && cube.PosFromVec3(pos) == bpos {
			return nil, false
		}
		id, _, _, ok := data.ResolveParticleType("minecraft:block")
		if !ok {
			return nil, false
		}
		sid := blockMapForProtocol(data, s.blockRegistry()).mapBlock(pa.Block)
		if sid <= 0 {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, BlockState: sid}
		pk.X, pk.Y, pk.Z, pk.XDist, pk.YDist, pk.ZDist = punchBlockParticleCoords(cube.PosFromVec3(pos), pa.Face)
	case particle.Dust:
		id, _, _, ok := data.ResolveParticleType("minecraft:dust")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, Color: packRGBAInt(pa.Colour), Scale: 1}
	case particle.Effect:
		id, _, _, ok := data.ResolveParticleType("minecraft:effect")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, Color: packRGBAInt(pa.Colour), Power: 1}
	case particle.Splash:
		id, _, _, ok := data.ResolveParticleType("minecraft:effect")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, Color: packRGBAInt(pa.Colour), Power: 1}
	case particle.Note:
		id, _, _, ok := data.ResolveParticleType("minecraft:note")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id}
		pk.Count = 0
		pk.XDist = float32(pa.Pitch) / 24.0
		pk.XMaxSpeed = 1.0
	case particle.VibrationSignal:
		id, _, _, ok := data.ResolveParticleType("minecraft:vibration")
		if !ok {
			return nil, false
		}
		dst := cube.PosFromVec3(pa.Destination)
		pk.Particle = v777.ParticleOptions{
			TypeID:           id,
			VibrationPosType: 0,
			VibrationPos:     java.Position{X: int32(dst[0]), Y: int32(dst[1]), Z: int32(dst[2])},
			ArrivalInTicks:   int32(max(1, pa.TravelTicks)),
		}
	default:
		name, ok := mapSimpleParticleName(p)
		if !ok {
			return nil, false
		}
		opts, ok := resolveSimpleParticleOptions(data, name)
		if !ok {
			return nil, false
		}
		pk.Particle = opts
	}
	return pk, true
}

func resolveSimpleParticleOptions(data *javadata.Table, name string) (v777.ParticleOptions, bool) {
	id, fbName, used, ok := data.ResolveParticleType(name)
	if !ok {
		return v777.ParticleOptions{}, false
	}
	opts := v777.ParticleOptions{TypeID: id}
	if used && fbName == "minecraft:item" && strings.TrimPrefix(name, "minecraft:") == "item_snowball" {
		snowballID, ok := data.ItemID("minecraft:snowball")
		if !ok {
			return v777.ParticleOptions{}, false
		}
		opts.Item = v777.ItemStack{ItemID: snowballID, Count: 1}
	}
	return opts, true
}

func packRGBAInt(c color.RGBA) int32 {
	a := c.A
	if a == 0 {
		a = 0xff
	}
	return (int32(a) << 24) | (int32(c.R) << 16) | (int32(c.G) << 8) | int32(c.B)
}

func mapSimpleParticleName(p world.Particle) (string, bool) {
	switch p.(type) {
	case particle.Flame:
		return "minecraft:flame", true
	case particle.EntityFlame:
		return "minecraft:flame", true
	case particle.HugeExplosion:
		return "minecraft:explosion", true
	case particle.EndermanTeleport:
		return "minecraft:portal", true
	case particle.SnowballPoof:
		return "minecraft:item_snowball", true
	case particle.EyeOfEnderDeath:
		return "minecraft:poof", true
	case particle.SonicExplosion:
		return "minecraft:sonic_boom", true
	case particle.WindBurst:
		return "minecraft:gust", true
	case particle.BoneMeal:
		return "minecraft:happy_villager", true
	case particle.WaterSplash:
		return "minecraft:splash", true
	case particle.WaterDrip:
		return "minecraft:dripping_water", true
	case particle.LavaDrip:
		return "minecraft:dripping_lava", true
	case particle.Lava:
		return "minecraft:lava", true
	case particle.Evaporate:
		return "minecraft:poof", true
	case particle.DustPlume:
		return "minecraft:dust_plume", true
	case particle.SculkSoul:
		return "minecraft:sculk_soul", true
	case particle.SculkCharge, particle.SculkChargePop:
		return "minecraft:sculk_charge_pop", true
	case particle.EggCrack:
		return "minecraft:egg_crack", true
	case particle.ElectricSpark:
		return "minecraft:electric_spark", true
	case particle.BlockForceField:
		return "minecraft:block_marker", true
	case particle.DragonEggTeleport:
		return "minecraft:portal", true
	case particle.DragonDestroyBlock:
		return "minecraft:explosion_emitter", true
	}
	return "", false
}

// ViewSound plays a positional world.Sound at pos.
func (s *Session) ViewSound(pos mgl64.Vec3, t world.Sound) {
	if s == nil || s.closing.Load() || t == nil {
		return
	}
	s.emitSoundPacket(t, pos)
}

// PlaySound plays a world.Sound to the client at pos.
func (s *Session) PlaySound(t world.Sound, pos mgl64.Vec3) {
	if s == nil || s.closing.Load() || t == nil {
		return
	}
	s.emitSoundPacket(t, pos)
}

func (s *Session) isNearSelf(pos mgl64.Vec3, maxDist float64) bool {
	s.teleportMu.Lock()
	selfPos := s.lastPos
	s.teleportMu.Unlock()
	return selfPos.Sub(pos).LenSqr() <= maxDist*maxDist
}

func (s *Session) emitSoundPacket(t world.Sound, pos mgl64.Vec3) {
	if _, ok := t.(sound.MusicDiscEnd); ok {
		s.writePacket(&v777.PlayS2CStopSoundPacket{Source: java.Some(v777.SoundSourceRecords)})
		return
	}
	if _, ok := t.(sound.BlockBreaking); ok {
		if bpos, brk := s.breakingAt(); brk && cube.PosFromVec3(pos) == bpos {
			// Suppress self-echo: the Java client already plays block hit audio locally while mining.
			return
		}
	}
	if atk, ok := t.(sound.Attack); ok && !atk.Damage && (s.extras().swingingArm.Load() || s.isBreaking()) {
		return
	}
	if _, ok := t.(sound.EquipItem); ok {
		ex := s.extras()
		if ex.selfEquipping.Load() {
			return
		}
		if last := ex.lastSelfEquipNano.Load(); last != 0 &&
			time.Now().UnixNano()-last < int64(250*time.Millisecond) &&
			s.isNearSelf(pos, 4.0) {
			return
		}
	}
	if s.extras().placingBlock.Load() && suppressSelfInteractSound(t) {
		return
	}
	holder, source, vol, pitch, ok := mapJavaSound(s.table(), t)
	if !ok {
		return
	}
	if _, isBell := t.(sound.BellRing); isBell {
		pos = cube.PosFromVec3(pos).Vec3Centre()
	}
	s.writePacket(&v777.PlayS2CSoundPacket{
		Sound:  holder,
		Source: source,
		X:      int32(pos[0] * 8),
		Y:      int32(pos[1] * 8),
		Z:      int32(pos[2] * 8),
		Volume: vol,
		Pitch:  pitch,
		Seed:   rand.Int64(),
	})
	if sc, ok := t.(sound.Custom); ok && sc.Name == "block.sculk_shrieker.shriek" {
		s.emitShriekRingParticles(pos)
	}
}

func (s *Session) emitShriekRingParticles(pos mgl64.Vec3) {
	id, _, _, ok := s.table().ResolveParticleType("minecraft:shriek")
	if !ok {
		return
	}
	for i := range int32(10) {
		s.writePacket(&v777.PlayS2CLevelParticlesPacket{
			Particle: v777.ParticleOptions{TypeID: id, Delay: i * 5},
			X:        pos[0],
			Y:        pos[1] + 0.5,
			Z:        pos[2],
			Count:    1,
		})
	}
}

// StopSound stops a playing sound by identifier or all sounds.
func (s *Session) StopSound(name string, all bool) {
	if s == nil || s.closing.Load() {
		return
	}
	pk := &v777.PlayS2CStopSoundPacket{}
	if name != "" {
		if !strings.Contains(name, ":") {
			name = "minecraft:" + name
		}
		pk.Name = java.Some(name)
	} else if !all {
		return
	}
	s.writePacket(pk)
}

func mapJavaSound(data *javadata.Table, t world.Sound) (holder v777.SoundEventHolder, source int32, volume, pitch float32, ok bool) {
	volume, pitch = 1.0, 1.0

	switch so := t.(type) {
	case sound.Custom:
		volume, pitch = float32(so.Volume), float32(so.Pitch)
		if volume == 0 && pitch == 0 {
			volume, pitch = 1.0, 1.0
		}
		return soundHolderByName(data, so.Name), customSoundSource(so.Name), volume, pitch, true
	case sound.Note:
		return soundHolderByName(data, noteInstrumentSoundName(so.Instrument)), v777.SoundSourceRecords, 3.0, notePitchMultiplier(so.Pitch), true
	case sound.MusicDiscPlay:
		return soundHolderByName(data, "minecraft:music_disc."+so.DiscType.String()), v777.SoundSourceRecords, 4.0, 1.0, true
	case sound.BellRing:
		return soundHolderByName(data, "minecraft:block.bell.use"), v777.SoundSourceBlocks, 2.0, 1.0, true
	case sound.Event:
		name, src, vol, pit := mapJavaEventSound(so)
		if name == "" {
			return v777.SoundEventHolder{}, 0, 0, 0, false
		}
		return soundHolderByName(data, name), src, vol, pit, true
	}

	name, src := mapTypedSoundName(t)
	if name == "" {
		return v777.SoundEventHolder{}, 0, 0, 0, false
	}
	if _, ok := t.(sound.BlockBreaking); ok {
		volume, pitch = 0.25, 0.5
	}
	return soundHolderByName(data, name), src, volume, pitch, true
}

func customSoundSource(name string) int32 {
	trimmed := strings.TrimPrefix(name, "minecraft:")
	if strings.HasPrefix(trimmed, "entity.shulker.") ||
		strings.HasPrefix(trimmed, "entity.shulker_bullet.") ||
		strings.HasPrefix(trimmed, "entity.dragon_fireball.") ||
		strings.HasPrefix(trimmed, "entity.ender_dragon.") ||
		strings.HasPrefix(trimmed, "entity.enderman.") {
		return v777.SoundSourceHostile
	}
	return v777.SoundSourceMaster
}

func soundHolderByName(data *javadata.Table, name string) v777.SoundEventHolder {
	if data == nil {
		data = javadata.Latest()
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	if id, _, _, ok := data.ResolveSoundEvent(name); ok {
		return v777.SoundEventHolder{ID: id}
	}
	return v777.SoundEventHolder{HasDirect: true, Location: name}
}

func mapTypedSoundName(t world.Sound) (string, int32) {
	if name, src := mapTypedBlockSoundName(t); name != "" {
		return name, src
	}
	return mapTypedEventSoundName(t)
}

func mapTypedBlockSoundName(t world.Sound) (string, int32) {
	switch so := t.(type) {
	case sound.Click:
		return "minecraft:ui.button.click", v777.SoundSourceBlocks
	case sound.ChestOpen:
		return "minecraft:block.chest.open", v777.SoundSourceBlocks
	case sound.ChestClose:
		return "minecraft:block.chest.close", v777.SoundSourceBlocks
	case sound.EnderChestOpen:
		return "minecraft:block.ender_chest.open", v777.SoundSourceBlocks
	case sound.EnderChestClose:
		return "minecraft:block.ender_chest.close", v777.SoundSourceBlocks
	case sound.BarrelOpen:
		return "minecraft:block.barrel.open", v777.SoundSourceBlocks
	case sound.BarrelClose:
		return "minecraft:block.barrel.close", v777.SoundSourceBlocks
	case sound.ShulkerBoxOpen:
		return "minecraft:block.shulker_box.open", v777.SoundSourceBlocks
	case sound.ShulkerBoxClose:
		return "minecraft:block.shulker_box.close", v777.SoundSourceBlocks
	case sound.DoorOpen:
		return blockDoorSoundName(so.Block, "open"), v777.SoundSourceBlocks
	case sound.DoorClose:
		return blockDoorSoundName(so.Block, "close"), v777.SoundSourceBlocks
	case sound.TrapdoorOpen:
		return blockTrapdoorSoundName(so.Block, "open"), v777.SoundSourceBlocks
	case sound.TrapdoorClose:
		return blockTrapdoorSoundName(so.Block, "close"), v777.SoundSourceBlocks
	case sound.FenceGateOpen:
		return blockFenceGateSoundName(so.Block, "open"), v777.SoundSourceBlocks
	case sound.FenceGateClose:
		return blockFenceGateSoundName(so.Block, "close"), v777.SoundSourceBlocks
	case sound.PistonIn:
		return "minecraft:block.piston.contract", v777.SoundSourceBlocks
	case sound.PistonOut:
		return "minecraft:block.piston.extend", v777.SoundSourceBlocks
	case sound.AnvilLand:
		return "minecraft:block.anvil.land", v777.SoundSourceBlocks
	case sound.AnvilUse:
		return "minecraft:block.anvil.use", v777.SoundSourceBlocks
	case sound.AnvilBreak:
		return "minecraft:block.anvil.destroy", v777.SoundSourceBlocks
	case sound.BellRing:
		return "minecraft:block.bell.use", v777.SoundSourceBlocks
	case sound.GlassBreak:
		return "minecraft:block.glass.break", v777.SoundSourceBlocks
	case sound.Fizz, sound.FireExtinguish:
		return "minecraft:block.fire.extinguish", v777.SoundSourceBlocks
	case sound.EndPortalCreated:
		return "minecraft:block.end_portal.spawn", v777.SoundSourceBlocks
	case sound.BlockPlace:
		if frame, ok := so.Block.(block.ItemFrame); ok {
			if frame.Glowing {
				return "minecraft:entity.glow_item_frame.place", v777.SoundSourceBlocks
			}
			return "minecraft:entity.item_frame.place", v777.SoundSourceBlocks
		}
		return blockPlaceSoundName(so.Block), v777.SoundSourceBlocks
	case sound.ItemAdd:
		return "minecraft:entity.item_frame.add_item", v777.SoundSourceBlocks
	case sound.ItemFrameRotate:
		return "minecraft:entity.item_frame.rotate_item", v777.SoundSourceBlocks
	case sound.ItemFrameRemove:
		return "minecraft:entity.item_frame.remove_item", v777.SoundSourceBlocks
	case sound.HangingPlace:
		return "minecraft:entity.painting.place", v777.SoundSourceBlocks
	case sound.HangingBreak:
		return "minecraft:entity.painting.break", v777.SoundSourceBlocks
	case sound.RespawnAnchorCharge:
		return "minecraft:block.respawn_anchor.charge", v777.SoundSourceBlocks
	case sound.RespawnAnchorDeplete:
		return "minecraft:block.respawn_anchor.deplete", v777.SoundSourceBlocks
	case sound.RespawnAnchorAmbient:
		return "minecraft:block.respawn_anchor.ambient", v777.SoundSourceBlocks
	case sound.CampfireCrackle:
		return "minecraft:block.campfire.crackle", v777.SoundSourceBlocks
	case sound.TNT:
		return "minecraft:entity.tnt.primed", v777.SoundSourceBlocks
	case sound.EnderEyePlaced:
		return "minecraft:block.end_portal_frame.fill", v777.SoundSourceBlocks
	case sound.BlockBreaking:
		return blockHitSoundName(so.Block), v777.SoundSourceBlocks
	}
	return "", 0
}

func blockPlaceSoundName(b world.Block) string {
	if b != nil {
		name, _ := b.EncodeBlock()
		switch strings.TrimPrefix(name, "minecraft:") {
		case "small_amethyst_bud", "medium_amethyst_bud", "large_amethyst_bud", "amethyst_cluster":
			return "minecraft:block." + strings.TrimPrefix(name, "minecraft:") + ".place"
		}
	}
	return "minecraft:block." + blockSoundMaterial(b) + ".place"
}

func blockHitSoundName(b world.Block) string {
	if b != nil {
		name, _ := b.EncodeBlock()
		switch strings.TrimPrefix(name, "minecraft:") {
		case "small_amethyst_bud", "medium_amethyst_bud", "large_amethyst_bud", "amethyst_cluster":
			return "minecraft:block.amethyst_cluster.hit"
		}
	}
	return "minecraft:block." + blockSoundMaterial(b) + ".hit"
}

func blockSoundMaterial(b world.Block) string {
	if b == nil {
		return "stone"
	}
	name, _ := b.EncodeBlock()
	name = strings.TrimPrefix(name, "minecraft:")
	switch {
	case strings.Contains(name, "leaves"), strings.Contains(name, "leaf_litter"):
		return "grass"
	case strings.Contains(name, "glass") || strings.Contains(name, "lantern") || strings.Contains(name, "ice"):
		return "glass"
	case strings.Contains(name, "wool") || strings.Contains(name, "carpet") || strings.HasSuffix(name, "_bed") || name == "bed":
		return "wool"
	case strings.Contains(name, "snow"):
		return "snow"
	case strings.Contains(name, "soul_soil"):
		return "soul_soil"
	case strings.Contains(name, "sand") && !strings.Contains(name, "sandstone"):
		if strings.Contains(name, "soul") {
			return "soul_sand"
		}
		return "sand"
	case strings.Contains(name, "gravel") || strings.Contains(name, "clay") ||
		strings.Contains(name, "dirt") || strings.Contains(name, "podzol") ||
		strings.Contains(name, "mycelium") || strings.Contains(name, "farmland") ||
		strings.Contains(name, "roots"):
		return "gravel"
	case strings.Contains(name, "moss"):
		return "moss"
	case strings.Contains(name, "grass") || strings.Contains(name, "fern") ||
		strings.Contains(name, "flower") || strings.Contains(name, "sapling") ||
		strings.Contains(name, "vine"):
		return "grass"
	case strings.Contains(name, "deepslate"):
		return "deepslate"
	case strings.Contains(name, "_ore") || strings.Contains(name, "raw_iron") || strings.Contains(name, "raw_gold"):
		return "stone"
	case strings.Contains(name, "netherite"):
		return "netherite_block"
	case strings.Contains(name, "copper"):
		return "copper"
	case strings.Contains(name, "chain"):
		return "chain"
	case strings.Contains(name, "iron") || strings.Contains(name, "gold") || strings.Contains(name, "anvil"):
		return "metal"
	case strings.Contains(name, "nether_brick"):
		return "nether_bricks"
	case strings.Contains(name, "cherry") &&
		(strings.Contains(name, "planks") || strings.Contains(name, "log") || strings.Contains(name, "wood") ||
			strings.Contains(name, "door") || strings.Contains(name, "trapdoor") || strings.Contains(name, "fence") ||
			strings.Contains(name, "slab") || strings.Contains(name, "stairs") || strings.Contains(name, "sign")):
		return "cherry_wood"
	case strings.Contains(name, "planks") || strings.Contains(name, "log") || strings.Contains(name, "wood") ||
		strings.Contains(name, "stem") || strings.Contains(name, "hyphae") || strings.Contains(name, "chest") ||
		strings.Contains(name, "barrel") || strings.Contains(name, "fence") || strings.Contains(name, "door") ||
		strings.Contains(name, "trapdoor") || strings.Contains(name, "sign") || strings.Contains(name, "bookshelf") ||
		strings.Contains(name, "shelf") || strings.Contains(name, "crafting_table"):
		return "wood"
	case strings.Contains(name, "netherrack"):
		return "netherrack"
	case strings.Contains(name, "basalt"):
		return "basalt"
	case strings.Contains(name, "amethyst"):
		return "amethyst_block"
	case strings.Contains(name, "tuff"):
		return "tuff"
	case strings.Contains(name, "mud"):
		return "mud"
	case strings.Contains(name, "bone_block"):
		return "bone_block"
	case strings.Contains(name, "bamboo"):
		return "bamboo"
	case strings.Contains(name, "sculk"):
		return "sculk"
	case strings.Contains(name, "froglight"):
		return "froglight"
	case strings.Contains(name, "decorated_pot"):
		return "decorated_pot"
	case strings.Contains(name, "coral"):
		return "coral_block"
	case strings.Contains(name, "slime"):
		return "slime_block"
	case strings.Contains(name, "honey"):
		return "honey_block"
	case strings.Contains(name, "scaffolding"):
		return "scaffolding"
	default:
		return "stone"
	}
}

func mapTypedEventSoundName(t world.Sound) (string, int32) {
	switch so := t.(type) {
	case sound.Explosion:
		return "minecraft:entity.generic.explode", v777.SoundSourceBlocks
	case sound.Thunder, sound.LightningThunder:
		return "minecraft:entity.lightning_bolt.thunder", v777.SoundSourceWeather
	case sound.LightningExplode:
		return "minecraft:entity.lightning_bolt.impact", v777.SoundSourceWeather
	case sound.Ignite:
		return "minecraft:item.flintandsteel.use", v777.SoundSourceBlocks
	case sound.LevelUp:
		return "minecraft:entity.player.levelup", v777.SoundSourcePlayers
	case sound.Experience:
		return "minecraft:entity.experience_orb.pickup", v777.SoundSourcePlayers
	case sound.Pop:
		return "minecraft:entity.item.pickup", v777.SoundSourcePlayers
	case sound.Teleport:
		return "minecraft:entity.player.teleport", v777.SoundSourcePlayers
	case sound.Burp:
		return "minecraft:entity.player.burp", v777.SoundSourcePlayers
	case sound.BowShoot:
		return "minecraft:entity.arrow.shoot", v777.SoundSourcePlayers
	case sound.ArrowHit:
		return "minecraft:entity.arrow.hit", v777.SoundSourceNeutral
	case sound.CrossbowLoad:
		switch so.Stage {
		case sound.CrossbowLoadingStart:
			if so.QuickCharge {
				return "minecraft:item.crossbow.quick_charge_1", v777.SoundSourcePlayers
			}
			return "minecraft:item.crossbow.loading_start", v777.SoundSourcePlayers
		case sound.CrossbowLoadingMiddle:
			return "minecraft:item.crossbow.loading_middle", v777.SoundSourcePlayers
		case sound.CrossbowLoadingEnd:
			return "minecraft:item.crossbow.loading_end", v777.SoundSourcePlayers
		}
	case sound.CrossbowShoot:
		return "minecraft:item.crossbow.shoot", v777.SoundSourcePlayers
	case sound.ShieldBlock:
		return "minecraft:item.shield.block", v777.SoundSourcePlayers
	case sound.Totem:
		return "minecraft:item.totem.use", v777.SoundSourcePlayers
	case sound.ItemBreak:
		return "minecraft:entity.item.break", v777.SoundSourcePlayers
	case sound.ItemThrow:
		return "minecraft:entity.snowball.throw", v777.SoundSourcePlayers
	case sound.BottleFill:
		return "minecraft:item.bottle.fill", v777.SoundSourceBlocks
	case sound.BucketFill:
		if _, isWater := so.Liquid.(block.Water); isWater {
			return "minecraft:item.bucket.fill", v777.SoundSourceBlocks
		}
		return "minecraft:item.bucket.fill_lava", v777.SoundSourceBlocks
	case sound.BucketEmpty:
		if _, isWater := so.Liquid.(block.Water); isWater {
			return "minecraft:item.bucket.empty", v777.SoundSourceBlocks
		}
		return "minecraft:item.bucket.empty_lava", v777.SoundSourceBlocks
	case sound.FireworkLaunch:
		return "minecraft:entity.firework_rocket.launch", v777.SoundSourceAmbient
	case sound.FireworkBlast:
		return "minecraft:entity.firework_rocket.blast", v777.SoundSourceAmbient
	case sound.FireworkHugeBlast:
		return "minecraft:entity.firework_rocket.large_blast", v777.SoundSourceAmbient
	case sound.FireworkTwinkle:
		return "minecraft:entity.firework_rocket.twinkle", v777.SoundSourceAmbient
	case sound.Attack:
		if so.Damage {
			return "minecraft:entity.player.attack.strong", v777.SoundSourcePlayers
		}
		return "minecraft:entity.player.attack.nodamage", v777.SoundSourcePlayers
	case sound.EquipItem:
		return equipItemSoundName(so.Item), v777.SoundSourcePlayers
	case sound.WindChargeImpact:
		return "minecraft:entity.wind_charge.wind_burst", v777.SoundSourceNeutral
	}
	return "", 0
}

func equipItemSoundName(it world.Item) string {
	if it == nil {
		return "minecraft:item.armor.equip_generic"
	}
	name, _ := it.EncodeItem()
	name = strings.TrimPrefix(name, "minecraft:")
	switch {
	case name == "elytra":
		return "minecraft:item.armor.equip_elytra"
	case name == "turtle_helmet":
		return "minecraft:item.armor.equip_turtle"
	case strings.HasPrefix(name, "leather_"):
		return "minecraft:item.armor.equip_leather"
	case strings.HasPrefix(name, "chainmail_"):
		return "minecraft:item.armor.equip_chain"
	case strings.HasPrefix(name, "iron_"):
		return "minecraft:item.armor.equip_iron"
	case strings.HasPrefix(name, "golden_"):
		return "minecraft:item.armor.equip_gold"
	case strings.HasPrefix(name, "diamond_"):
		return "minecraft:item.armor.equip_diamond"
	case strings.HasPrefix(name, "netherite_"):
		return "minecraft:item.armor.equip_netherite"
	case strings.HasPrefix(name, "copper_"):
		return "minecraft:item.armor.equip_copper"
	default:
		return "minecraft:item.armor.equip_generic"
	}
}

func noteInstrumentSoundName(inst sound.Instrument) string {
	switch inst {
	case sound.BassDrum():
		return "minecraft:block.note_block.basedrum"
	case sound.Snare():
		return "minecraft:block.note_block.snare"
	case sound.ClicksAndSticks():
		return "minecraft:block.note_block.hat"
	case sound.Bass():
		return "minecraft:block.note_block.bass"
	case sound.Flute():
		return "minecraft:block.note_block.flute"
	case sound.Bell():
		return "minecraft:block.note_block.bell"
	case sound.Guitar():
		return "minecraft:block.note_block.guitar"
	case sound.Chimes():
		return "minecraft:block.note_block.chime"
	case sound.Xylophone():
		return "minecraft:block.note_block.xylophone"
	case sound.IronXylophone():
		return "minecraft:block.note_block.iron_xylophone"
	case sound.CowBell():
		return "minecraft:block.note_block.cow_bell"
	case sound.Didgeridoo():
		return "minecraft:block.note_block.didgeridoo"
	case sound.Bit():
		return "minecraft:block.note_block.bit"
	case sound.Banjo():
		return "minecraft:block.note_block.banjo"
	case sound.Pling():
		return "minecraft:block.note_block.pling"
	default:
		return "minecraft:block.note_block.harp"
	}
}

func notePitchMultiplier(pitch int) float32 {
	if pitch < 0 {
		pitch = 0
	} else if pitch > 24 {
		pitch = 24
	}
	// Vanilla formula: 2^((note - 12) / 12).
	const twelfthRootOfTwo = 1.0594630943592953
	val := 1.0
	for range pitch {
		val *= twelfthRootOfTwo
	}
	return float32(val / 2.0)
}
