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
	s.dim = w.Dimension()
	s.blockReg = w.BlockRegistry()
	s.lastWorldSeed = w.Seed()
	s.hasWorldSeed = true
	s.resetClientWorldState()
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
		ex := s.extras()
		ex.mu.Lock()
		ex.lastFood = c.Food()
		ex.mu.Unlock()
		s.SendAbilities(c)
		s.SendHealth(c.Health(), c.MaxHealth(), c.Absorption())
		s.SendExperience(c.ExperienceLevel(), c.ExperienceProgress())
		s.SendSpeed(c.Speed())
		for _, ef := range c.Effects() {
			s.SendEffect(ef)
		}
		s.ViewEntityState(c)
		s.writePacket(&v777.PlayS2CSetHeldSlotPacket{Slot: int32(s.currentHeldSlotIndex())})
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

// ViewBlockUpdate enqueues or sends a single-block state update.
func (s *Session) ViewBlockUpdate(pos cube.Pos, b world.Block, layer int) {
	if s == nil || s.closing.Load() {
		return
	}
	bm := blockMapForProtocol(s.table(), s.blockRegistry())
	sid := s.resolveLayeredBlockState(bm, pos, b, layer)

	if s.isBatching() {
		s.blockUpdatesMu.Lock()
		if s.blockUpdates == nil {
			s.blockUpdates = make(map[cube.Pos]int32)
		}
		if s.blockEntityUpdates == nil {
			s.blockEntityUpdates = make(map[cube.Pos]world.Block)
		}
		s.blockUpdates[pos] = sid
		if layer == 0 {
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
		s.sendBlockEntityIfPresent(pos, b)
	}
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
	if liq := s.chunkLayerBlockRID(pos, 1, bm.airRID); liq != bm.airRID {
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
	packets := s.buildBlockUpdatePackets(bm, u.Updates)
	for _, pk := range packets {
		s.writePacket(pk)
	}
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
	if liq := s.chunkLayerBlockRIDCached(pos, 1, bm.airRID, lastCP, lastCol, hasLast); liq != bm.airRID {
		return bm.mapWaterloggedBlock(b, liq)
	}
	return bm.mapBlock(b)
}

func (s *Session) buildBlockUpdatePackets(bm *blockMap, updates []world.BlockUpdate) []v777.Packet {
	states := make(map[cube.Pos]int32, len(updates))
	beByPos := make(map[cube.Pos]world.Block)
	var lastCP world.ChunkPos
	var lastCol *world.Column
	var hasLast bool

	for _, u := range updates {
		states[u.Pos] = s.resolveLayeredBlockStateCached(bm, u.Pos, u.Block, u.Layer, &lastCP, &lastCol, &hasLast)
		if u.Layer == 0 {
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
		delete(s.blockEntityUpdates, pos)
	}
	s.blockUpdatesMu.Unlock()

	packets := groupBlockUpdatePackets(states)
	for pos, b := range beByPos {
		if info, ok := toJavaBlockEntityInfo(s.table(), pos, b); ok {
			packets = append(packets, blockEntityDataPacket(pos, info))
		}
	}
	return packets
}

func (s *Session) flushBlockUpdates() {
	if s == nil || s.closing.Load() {
		return
	}
	s.blockUpdatesMu.Lock()
	pending := s.blockUpdates
	pendingBE := s.blockEntityUpdates
	if len(pending) > 0 {
		s.blockUpdates = make(map[cube.Pos]int32)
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
	for pos, b := range pendingBE {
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
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: 2, BlockID: id})
	case block.DecoratedPotWobbleAction:
		id, _, _, _ := s.table().ResolveBlock("minecraft:decorated_pot")
		var b1 uint8
		if t.Success {
			b1 = 1
		}
		s.writePacket(&v777.PlayS2CBlockEventPacket{Pos: jPos, B0: 1, B1: b1, BlockID: id})
	case block.StartCrackAction:
		if t.BreakTime > 0 {
			s.writePacket(&v777.PlayS2CBlockDestructionPacket{EntityID: posBreakerID(pos), Pos: jPos, Progress: 0})
		}
	case block.ContinueCrackAction:
		if t.BreakTime > 0 {
			s.writePacket(&v777.PlayS2CBlockDestructionPacket{EntityID: posBreakerID(pos), Pos: jPos, Progress: 4})
		}
	case block.StopCrackAction:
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
	if pk, ok := s.particlePacket(pos, p); ok {
		s.writePacket(pk)
	}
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

func (s *Session) particlePacket(pos mgl64.Vec3, p world.Particle) (*v777.PlayS2CLevelParticlesPacket, bool) {
	data := s.table()
	pk := &v777.PlayS2CLevelParticlesPacket{X: pos[0], Y: pos[1], Z: pos[2], Count: 1}
	switch pa := p.(type) {
	case particle.BlockBreak:
		id, _, _, ok := data.ResolveParticleType("minecraft:block")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, BlockState: blockMapForProtocol(data, s.blockRegistry()).mapBlock(pa.Block)}
		pk.Count = 16
	case particle.PunchBlock:
		id, _, _, ok := data.ResolveParticleType("minecraft:block")
		if !ok {
			return nil, false
		}
		pk.Particle = v777.ParticleOptions{TypeID: id, BlockState: blockMapForProtocol(data, s.blockRegistry()).mapBlock(pa.Block)}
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

func (s *Session) emitSoundPacket(t world.Sound, pos mgl64.Vec3) {
	if _, ok := t.(sound.MusicDiscEnd); ok {
		s.writePacket(&v777.PlayS2CStopSoundPacket{Source: java.Some(v777.SoundSourceRecords)})
		return
	}
	if _, ok := t.(sound.BlockBreaking); ok && s.breaking && cube.PosFromVec3(pos) == s.breakingPos {
		// Suppress self-echo: the Java client already plays block hit audio locally while mining.
		return
	}
	holder, source, vol, pitch, ok := mapJavaSound(s.table(), t)
	if !ok {
		return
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
		return soundHolderByName(data, so.Name), v777.SoundSourceMaster, volume, pitch, true
	case sound.Note:
		return soundHolderByName(data, noteInstrumentSoundName(so.Instrument)), v777.SoundSourceRecords, 3.0, notePitchMultiplier(so.Pitch), true
	case sound.MusicDiscPlay:
		return soundHolderByName(data, "minecraft:music_disc."+so.DiscType.String()), v777.SoundSourceRecords, 4.0, 1.0, true
	case sound.Event:
		name := so.Name
		if name == "" {
			return v777.SoundEventHolder{}, 0, 0, 0, false
		}
		return soundHolderByName(data, name), v777.SoundSourceBlocks, volume, pitch, true
	}

	name, src := mapTypedSoundName(t)
	if name == "" {
		return v777.SoundEventHolder{}, 0, 0, 0, false
	}
	return soundHolderByName(data, name), src, volume, pitch, true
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
		return "minecraft:block.wooden_door.open", v777.SoundSourceBlocks
	case sound.DoorClose:
		return "minecraft:block.wooden_door.close", v777.SoundSourceBlocks
	case sound.TrapdoorOpen:
		return "minecraft:block.wooden_trapdoor.open", v777.SoundSourceBlocks
	case sound.TrapdoorClose:
		return "minecraft:block.wooden_trapdoor.close", v777.SoundSourceBlocks
	case sound.FenceGateOpen:
		return "minecraft:block.fence_gate.open", v777.SoundSourceBlocks
	case sound.FenceGateClose:
		return "minecraft:block.fence_gate.close", v777.SoundSourceBlocks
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
	case sound.BlockPlace:
		return "minecraft:block.stone.place", v777.SoundSourceBlocks
	case sound.BlockBreaking:
		return blockHitSoundName(so.Block), v777.SoundSourceBlocks
	}
	return "", 0
}

func blockHitSoundName(b world.Block) string {
	if b == nil {
		return "minecraft:block.stone.hit"
	}
	name, _ := b.EncodeBlock()
	name = strings.TrimPrefix(name, "minecraft:")
	switch {
	case strings.Contains(name, "leaves"):
		return "minecraft:block.grass.hit"
	case strings.Contains(name, "glass") || strings.Contains(name, "lantern") || strings.Contains(name, "ice"):
		return "minecraft:block.glass.hit"
	case strings.Contains(name, "wool") || strings.Contains(name, "carpet") || strings.HasSuffix(name, "_bed") || name == "bed":
		return "minecraft:block.wool.hit"
	case strings.Contains(name, "snow"):
		return "minecraft:block.snow.hit"
	case strings.Contains(name, "sand") && !strings.Contains(name, "sandstone"):
		if strings.Contains(name, "soul") {
			return "minecraft:block.soul_sand.hit"
		}
		return "minecraft:block.sand.hit"
	case strings.Contains(name, "gravel") || strings.Contains(name, "clay"):
		return "minecraft:block.gravel.hit"
	case strings.Contains(name, "dirt") || strings.Contains(name, "podzol") || strings.Contains(name, "mycelium") || strings.Contains(name, "farmland") || strings.Contains(name, "roots"):
		return "minecraft:block.gravel.hit"
	case strings.Contains(name, "grass") || strings.Contains(name, "moss") || strings.Contains(name, "fern") || strings.Contains(name, "flower") || strings.Contains(name, "sapling") || strings.Contains(name, "vine"):
		return "minecraft:block.grass.hit"
	case strings.Contains(name, "copper"):
		return "minecraft:block.copper.hit"
	case strings.Contains(name, "iron") || strings.Contains(name, "gold") || strings.Contains(name, "chain") || strings.Contains(name, "anvil"):
		return "minecraft:block.metal.hit"
	case strings.Contains(name, "nether_brick"):
		return "minecraft:block.nether_bricks.hit"
	case strings.Contains(name, "planks") || strings.Contains(name, "log") || strings.Contains(name, "wood") || strings.Contains(name, "stem") || strings.Contains(name, "hyphae") || strings.Contains(name, "chest") || strings.Contains(name, "barrel") || strings.Contains(name, "fence") || strings.Contains(name, "door") || strings.Contains(name, "trapdoor") || strings.Contains(name, "sign") || strings.Contains(name, "bookshelf") || strings.Contains(name, "crafting_table"):
		return "minecraft:block.wood.hit"
	case strings.Contains(name, "deepslate"):
		return "minecraft:block.deepslate.hit"
	case strings.Contains(name, "netherrack"):
		return "minecraft:block.netherrack.hit"
	case strings.Contains(name, "basalt"):
		return "minecraft:block.basalt.hit"
	case strings.Contains(name, "amethyst"):
		return "minecraft:block.amethyst_block.hit"
	case strings.Contains(name, "tuff"):
		return "minecraft:block.tuff.hit"
	case strings.Contains(name, "mud"):
		return "minecraft:block.mud.hit"
	case strings.Contains(name, "bamboo"):
		return "minecraft:block.bamboo.hit"
	case strings.Contains(name, "coral"):
		return "minecraft:block.coral_block.hit"
	case strings.Contains(name, "slime"):
		return "minecraft:block.slime_block.hit"
	case strings.Contains(name, "honey"):
		return "minecraft:block.honey_block.hit"
	case strings.Contains(name, "scaffolding"):
		return "minecraft:block.scaffolding.hit"
	default:
		return "minecraft:block.stone.hit"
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
		return "minecraft:entity.enderman.teleport", v777.SoundSourcePlayers
	case sound.Burp:
		return "minecraft:entity.player.burp", v777.SoundSourcePlayers
	case sound.BowShoot:
		return "minecraft:entity.arrow.shoot", v777.SoundSourcePlayers
	case sound.ArrowHit:
		return "minecraft:entity.arrow.hit", v777.SoundSourceNeutral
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
	}
	return "", 0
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
