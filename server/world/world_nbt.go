package world

import (
	"fmt"
	"maps"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/parallel"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// columnTo converts a Column to a chunk.Column so that it can be written to
// a provider. The entities of the column are encoded on all cores
// (encodeEntities).
func (w *World) columnTo(col *Column, pos ChunkPos) *chunk.Column {
	return w.columnWith(col, pos, w.encodeEntities([]*Column{col})[0])
}

// columnWith converts a Column to a chunk.Column as columnTo does, with the
// entities passed, encoded already.
func (w *World) columnWith(col *Column, pos ChunkPos, entities []chunk.Entity) *chunk.Column {
	var scheduled []chunk.SavedScheduledTick
	scheduled = w.scheduledBlockTicks.appendFromChunk(scheduled, pos)
	scheduled = w.scheduledFluidTicks.appendFromChunk(scheduled, pos)
	for i := range scheduled {
		scheduled[i].NativeBlock = w.nativeScheduledTickState(col, scheduled[i].ScheduledTick)
	}
	c := &chunk.Column{
		Chunk:          col.Chunk,
		Entities:       entities,
		BlockEntities:  make([]chunk.BlockEntity, 0, len(col.BlockEntities)),
		ScheduledTicks: scheduled,
		InhabitedTime:  col.InhabitedTime,
		PostProcessing: col.postProcessing,
		Components:     col.components.EncodeNBT(),
	}
	for pos, be := range col.BlockEntities {
		data, ok := w.saveBlockEntityNBT(pos, be)
		if !ok {
			continue
		}
		if _, actor := data["id"]; !actor {
			// A placeholder state without block actor data, such as one a
			// world holds for a state Adamant does not implement.
			continue
		}
		c.BlockEntities = append(c.BlockEntities, chunk.BlockEntity{Pos: pos, Data: BlockActorNBT(data, pos)})
	}
	// Scheduled ticks are emitted above in per-queue insertion order. Their
	// positions, rather than the generated source column, determine ownership.
	return c
}

// encodeEntities returns the entities of each column passed, which is being
// saved, encoded as EntityNBT does, but for the players, which are saved
// apart: a player stored with a column would be read back stale.
//
// They are encoded on all cores while the world goroutine waits, as it
// does in a capture: nothing changes an entity meanwhile, and encoding one
// only reads it and the world, so that the encodings do not race. Encoding
// the NBT of entities is most of what a capture costs the world goroutine.
// A panic of encoding an entity leaves it out of the save of its column,
// which still saves: it is reported on the world goroutine as a fault of
// saving, once all were encoded.
func (w *World) encodeEntities(cols []*Column) [][]chunk.Entity {
	type encoding struct {
		col      int
		e        *EntityHandle
		data     map[string]any
		panicked any
	}
	var jobs []encoding
	for i, col := range cols {
		for _, e := range col.Entities {
			if e.t.EncodeEntity() != "minecraft:player" {
				jobs = append(jobs, encoding{col: i, e: e})
			}
		}
	}
	parallel.For(len(jobs), 8, func(i int) {
		job := &jobs[i]
		defer func() { job.panicked = recover() }()
		job.data = w.EntityNBT(job.e)
	})
	out := make([][]chunk.Entity, len(cols))
	for i, col := range cols {
		out[i] = make([]chunk.Entity, 0, len(col.Entities))
	}
	for _, job := range jobs {
		if job.panicked != nil {
			f := newFault(FaultSave, job.panicked)
			f.Type, f.Pos, f.Entity = job.e.t.EncodeEntity(), cube.PosFromVec3(job.e.data.Pos), job.e
			w.reportFault(f, quarantineKey{})
			continue
		}
		out[job.col] = append(out[job.col], chunk.Entity{ID: job.e.UniqueID(), Data: job.data})
	}
	return out
}

// saveBlockEntityNBT returns the NBT of the block entity be at pos. A panic
// of encoding it leaves the block entity out of the save of its column,
// which still saves: it is reported as a fault of saving, and false
// returned.
func (w *World) saveBlockEntityNBT(pos cube.Pos, be Block) (data map[string]any, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			f := newFault(FaultSave, r)
			f.Type, f.Pos = w.blockFaultType(be), pos
			w.reportFault(f, quarantineKey{})
		}
	}()
	return be.(NBTer).EncodeNBT(), true
}

// EntityNBT encodes the native NBT an entity is saved with, in the world
// save and in structure templates.
func (w *World) EntityNBT(e *EntityHandle) map[string]any {
	// The NBT of the handle is built for this call: it takes the NBT of
	// the type without being copied again.
	data := mergeIntoNativeEntityNBT(e.encodeNBT(), e.t.EncodeNBT(&e.data))
	if encode := w.conf.Entities.Config().EncodeSharedNBT; encode != nil {
		maps.Copy(data, encode(&e.data))
	}
	data["identifier"] = BedrockEntityIdentifier(e.t.EncodeEntity())
	return data
}

// entityFromNBT decodes an entity of a type from the native NBT it was saved
// with, giving it the unique ID passed. It returns nil for NBT that Java
// Entity.load refuses, which drops the entity.
func (w *World) entityFromNBT(t EntityType, id int64, data map[string]any) *EntityHandle {
	return withBlockRegistryNBT(data, w.conf.Blocks, func() *EntityHandle {
		h := entityFromData(t, id, data)
		if h == nil {
			return nil
		}
		if decode := w.conf.Entities.Config().DecodeSharedNBT; decode != nil {
			decode(&h.data, data)
		}
		return h
	})
}

// nativeScheduledTickState keeps the actual native state when it still matches
// the queued Java type. A stale tick retains its old type rather than ticking a
// different block after the save is opened by BDS.
func (w *World) nativeScheduledTickState(col *Column, tick chunk.ScheduledTick) uint32 {
	withinHeight := !tick.Pos.OutOfBounds(w.Range())
	if withinHeight && tick.Kind == chunk.BlockTick {
		b := w.blockInChunk(col, tick.Pos)
		state := NativeStateAt(col.Chunk, uint8(tick.Pos[0]), int16(tick.Pos[1]), uint8(tick.Pos[2]))
		name, canonical := gamedata.BlockStateName(state.CanonicalID(w.conf.Blocks))
		if canonical && name == tick.Type || !canonical && scheduledTickType(w.conf.Blocks, b) == tick.Type {
			return w.conf.Blocks.BlockRuntimeID(b)
		}
	} else if withinHeight && tick.Kind == chunk.FluidTick {
		for layer := uint8(0); layer < 2; layer++ {
			rid := col.Block(uint8(tick.Pos[0]&15), int16(tick.Pos[1]), uint8(tick.Pos[2]&15), layer)
			b, ok := w.conf.Blocks.BlockByRuntimeID(rid)
			if liquid, isLiquid := b.(Liquid); ok && isLiquid && scheduledFluidTickMatches(liquid, tick.Type) {
				return rid
			}
		}
	}
	b, ok := w.resolveScheduledTickBlock(tick)
	if !ok {
		w.saveLog.Warn("save scheduled tick: unknown type", "kind", tick.Kind, "type", tick.Type, "pos", tick.Pos)
		return w.conf.Blocks.AirRuntimeID()
	}
	return w.conf.Blocks.BlockRuntimeID(b)
}

// columnFrom converts a chunk.Column to a Column after reading it from a
// provider. The Column is marked ready if ready is set.
func (w *World) columnFrom(c *chunk.Column, pos ChunkPos, ready bool) *Column {
	col := newColumn(c.Chunk)
	col.InhabitedTime = c.InhabitedTime
	col.postProcessing = c.PostProcessing
	if len(c.Components) > 0 {
		col.components.DecodeNBT(c.Components)
	}
	states := c.Chunk.MissingBlockStates()
	if len(states) != 0 {
		col.missingBlockStates = make(map[cube.Pos]pendingMissingBlockState, len(states))
	}
	for _, state := range states {
		if state.Layer != 0 {
			continue
		}
		state.Position[0] += int(pos[0]) * 16
		state.Position[2] += int(pos[1]) * 16
		col.missingBlockStates[state.Position] = pendingMissingBlockState{properties: state.Properties}
	}
	col.Entities = make([]*EntityHandle, 0, len(c.Entities))
	if len(c.Entities) > 0 {
		col.entityIndices = make(map[*EntityHandle]int, len(c.Entities))
	}
	col.BlockEntities = make(map[cube.Pos]Block, len(c.BlockEntities))
	for _, e := range c.Entities {
		eid, ok := e.Data["identifier"].(string)
		if !ok {
			w.log.Error("read column: entity without identifier field", "ID", e.ID)
			continue
		}
		if eid == "minecraft:player" {
			// Players are managed separately from chunk entities, so ignore persisted player entries that
			// may have been saved by older versions.
			continue
		}
		t, ok := w.conf.Entities.Lookup(eid)
		if !ok {
			w.log.Error("read column: unknown entity type", "ID", e.ID, "type", eid)
			continue
		}
		h := w.entityFromNBT(t, e.ID, e.Data)
		if h == nil {
			w.log.Error("read column: entity has an invalid position or rotation", "ID", e.ID, "type", eid)
			continue
		}
		col.addEntity(h)
	}
	w.decodeBlockEntitiesAt(col, pos, w.dropStaleBlockEntities(col, pos, c.BlockEntities))
	w.loadColumnScheduledTicks(pos, c.ScheduledTicks)
	if ready {
		col.markReady()
	}
	return col
}

func (w *World) loadColumnScheduledTicks(pos ChunkPos, savedTicks []chunk.SavedScheduledTick) {
	blockTicks := make([]scheduledTick, 0, len(savedTicks))
	fluidTicks := make([]scheduledTick, 0, len(savedTicks))
	r := w.Range()
	for _, saved := range savedTicks {
		update := saved.ScheduledTick
		if update.Pos.OutOfBounds(r) || chunkPosFromBlockPos(update.Pos) != pos {
			w.log.Debug("read column: skipping out-of-bounds scheduled tick", "position", update.Pos, "chunk", pos)
			continue
		}
		var b Block
		var ok bool
		if update.Type == "" {
			b, ok = w.conf.Blocks.BlockByRuntimeID(saved.NativeBlock)
		} else {
			b, ok = w.resolveScheduledTickBlock(update)
		}
		if !ok {
			w.log.Error("read column: cannot resolve scheduled tick type", "type", update.Type, "kind", update.Kind, "position", update.Pos)
			continue
		}
		typeName := update.Type
		if typeName == "" {
			if liquid, fluid := b.(Liquid); fluid {
				update.Kind = chunk.FluidTick
				typeName = scheduledFluidTickType(liquid)
			} else {
				update.Kind = chunk.BlockTick
				typeName = scheduledTickType(w.conf.Blocks, b)
			}
		}
		tick := scheduledTick{
			pos:      update.Pos,
			btype:    typeName,
			t:        int64(saved.Delay),
			deferred: true,
			priority: update.Priority,
		}
		switch update.Kind {
		case chunk.BlockTick:
			if !w.blockTickHasHandler(typeName) {
				// Saves of earlier versions hold the generated ticks of leaves.
				continue
			}
			blockTicks = append(blockTicks, tick)
		case chunk.FluidTick:
			fluidTicks = append(fluidTicks, tick)
		default:
			w.log.Error("read column: invalid scheduled tick kind", "kind", update.Kind, "position", update.Pos)
		}
	}
	w.scheduledBlockTicks.add(blockTicks)
	w.scheduledFluidTicks.add(fluidTicks)
}

// dropStaleBlockEntities removes saved block entities whose position is out
// of bounds for the column or whose block has no block entity, as BDS discards
// block actors without a matching block. Worlds saved while such a block was
// still unimplemented hold these records. The column is marked modified so it
// is saved again without them.
func (w *World) dropStaleBlockEntities(col *Column, pos ChunkPos, entities []chunk.BlockEntity) []chunk.BlockEntity {
	var kept []chunk.BlockEntity
	r := w.Range()
	for i, be := range entities {
		if !be.Pos.OutOfBounds(r) && chunkPosFromBlockPos(be.Pos) == pos {
			rid := col.Chunk.Block(uint8(be.Pos[0]), int16(be.Pos[1]), uint8(be.Pos[2]), 0) //nolint:staticcheck // QF1008: the chunk of the column is read, not the column.
			if w.conf.Blocks.NBTBlock(rid) {
				if kept != nil {
					kept = append(kept, be)
				}
				continue
			}
		}
		if kept == nil {
			kept = append(make([]chunk.BlockEntity, 0, len(entities)), entities[:i]...)
		}
	}
	if kept == nil {
		return entities
	}
	col.setModified()
	w.log.Debug("read column: dropped block entities of blocks without one", "count", len(entities)-len(kept))
	return kept
}

// decodeBlockEntities uses the same registry and position tracking for saved
// and generated block entities.
func (w *World) decodeBlockEntities(c *Column, entities []chunk.BlockEntity) {
	w.decodeBlockEntitiesFiltered(c, c.pos, c.dirty != nil, entities, false)
}

func (w *World) decodeBlockEntitiesAt(c *Column, pos ChunkPos, entities []chunk.BlockEntity) {
	w.decodeBlockEntitiesFiltered(c, pos, true, entities, false)
}

func (w *World) decodeGeneratedBlockEntities(c *Column, entities []chunk.BlockEntity) {
	w.decodeBlockEntitiesFiltered(c, c.pos, c.dirty != nil, entities, true)
}

func (w *World) decodeBlockEntitiesFiltered(c *Column, pos ChunkPos, checkPos bool, entities []chunk.BlockEntity, notify bool) {
	r := w.Range()
	updated := false
	for _, be := range entities {
		if be.Pos.OutOfBounds(r) || (checkPos && chunkPosFromBlockPos(be.Pos) != pos) {
			w.log.Debug("read column: skipping out-of-bounds block entity", "position", be.Pos, "chunk", pos)
			continue
		}
		rid := c.Chunk.Block(uint8(be.Pos[0]), int16(be.Pos[1]), uint8(be.Pos[2]), 0) //nolint:staticcheck // QF1008: the chunk of the column is read, not the column.
		b, ok := w.conf.Blocks.BlockByRuntimeID(rid)
		if !ok {
			w.log.Error("read column: no block with runtime ID", "ID", rid)
			continue
		}
		nb, ok := b.(NBTer)
		if !ok {
			w.log.Error("read column: block with nbt does not implement NBTer", "block", fmt.Sprintf("%#v", b))
			continue
		}
		decoded, ok := DecodeNBT(nb, be.Data, w.conf.Blocks).(Block)
		if !ok {
			w.log.Error("read column: decoded block entity does not implement Block", "block", fmt.Sprintf("%#v", b))
			continue
		}
		decoded = restoreCanonicalBlockActor(c.Chunk, be.Pos, decoded)
		if tracked, ok := decoded.(PositionTrackingBlock); ok && tracked.TrackingHandle() != 0 {
			decoded = tracked.WithTrackingHandle(w.TrackPosition(be.Pos, tracked.TrackingHandle()))
		}
		c.updateBlockEntity(be.Pos, decoded)
		if notify {
			updated = true
			c.invalidateSubChunk(c.SubIndex(int16(be.Pos.Y())))
			if len(c.viewers) > 0 {
				w.viewBlockUpdate(c, be.Pos, decoded, 0)
			}
		}
	}
	if updated {
		c.invalidateBlockEntityPayloads()
	}
}
