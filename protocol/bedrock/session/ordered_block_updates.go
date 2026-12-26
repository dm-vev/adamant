package session

import (
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"time"
)

const (
	maxPendingBlockUpdates = 8192
	maxBlockUpdatesPerTick = 128
)

type blockUpdateKey struct {
	pos   cube.Pos
	layer uint8
}

type blockUpdateData struct {
	pos               mc.BlockPos
	runtimeID         uint32
	layer             uint32
	flags             uint32
	repeatBlockUpdate bool
	nbt               map[string]any
	actorOnly         bool
	actors            []map[string]any
	afterPackets      []proto.Packet
	after             *cube.Pos
	isBell            bool
	bellShape         uint8
	prior             []blockUpdateData
}

func (s *Session) enqueueBlockUpdate(pos cube.Pos, b world.Block, layer int) {
	flags := uint32(mc.BlockUpdateNetwork)
	if _, bell := b.(block.Bell); bell {
		flags |= mc.BlockUpdateNeighbours
	}
	s.enqueueBlockUpdateWithFlags(pos, b, layer, flags)
}

func (s *Session) enqueueBlockUpdateWithFlags(pos cube.Pos, b world.Block, layer int, flags uint32) {
	bell, isBell := b.(block.Bell)
	update := blockUpdateData{
		pos:       mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])},
		runtimeID: s.blockHash(b),
		layer:     uint32(layer),
		flags:     flags,
		isBell:    isBell,
	}
	if isBell {
		update.bellShape = bell.Attach.Uint8()<<2 | uint8(bell.Facing)
	}
	if v, ok := clientBlockActor(b); ok {
		if updater, ok := v.(world.UpdateNBTer); ok {
			update.nbt = s.clientUpdateNBT(updater.UpdateNBT())
			if isBell && update.nbt != nil {
				update.nbt = clientActorNBT(update.nbt, pos)
			}
		} else if nbtData := v.EncodeNBT(); nbtData["id"] != nil {
			update.nbt = clientActorNBT(nbtData, pos)
		}
	}

	s.blockUpdatesMu.Lock()
	if s.blockUpdates == nil {
		s.blockUpdates = make(map[blockUpdateKey]blockUpdateData, 64)
	}
	key := blockUpdateKey{pos: pos, layer: uint8(layer)}
	previous, exists := s.blockUpdates[key]
	if !exists && len(s.blockUpdates) >= maxPendingBlockUpdates {
		s.blockUpdatesMu.Unlock()
		s.logBlockUpdateDrop()
		return
	}
	// Preserve intermediate bell attachment changes and bell state/actor
	// updates before removal, while still coalescing repeated same-shape
	// bell ring toggles.
	if exists && !previous.actorOnly && previous.isBell && (!isBell || update.bellShape != previous.bellShape) && len(previous.prior) < maxBlockUpdatesPerTick {
		prior := previous.prior
		previous.prior = nil
		previous.afterPackets = nil
		update.prior = append(update.prior[:0], prior...)
		update.prior = append(update.prior, previous)
	}
	// The newer state supersedes actor data, but an already queued sound
	// still belongs to the earlier accepted interaction and must be heard.
	update.afterPackets = previous.afterPackets
	s.blockUpdates[key] = update
	s.blockUpdatesMu.Unlock()
}

func (s *Session) flushBlockUpdates() {
	s.blockUpdatesMu.Lock()
	updates := s.blockUpdates
	origLen := len(updates)
	if origLen == 0 {
		s.blockUpdatesMu.Unlock()
		return
	}
	s.blockUpdates = nil
	s.blockUpdatesMu.Unlock()

	sent := 0
	var visiting map[blockUpdateKey]bool
	var send func(blockUpdateKey) bool
	send = func(key blockUpdateKey) bool {
		update, ok := updates[key]
		if !ok || sent >= maxBlockUpdatesPerTick {
			return false
		}
		if visiting != nil && visiting[key] {
			return true
		}
		if update.after != nil {
			if visiting == nil {
				visiting = make(map[blockUpdateKey]bool)
			}
			visiting[key] = true
			parent := blockUpdateKey{pos: *update.after}
			cycled := send(parent)
			delete(visiting, key)
			if cycled {
				update.after = nil
				updates[key] = update
			} else if _, pending := updates[parent]; pending {
				return false
			}
		}
		cost := blockUpdateEntryPacketCount(&update)
		if sent > 0 && sent+cost > maxBlockUpdatesPerTick {
			return false
		}
		for _, prev := range update.prior {
			s.writeBlockUpdateData(&prev)
		}
		s.writeBlockUpdateData(&update)
		sent += cost
		delete(updates, key)
		return false
	}
	for key := range updates {
		send(key)
	}
	if len(updates) == 0 {
		if origLen <= 256 {
			s.blockUpdatesMu.Lock()
			if s.blockUpdates == nil {
				s.blockUpdates = updates
			}
			s.blockUpdatesMu.Unlock()
		}
		return
	}

	s.blockUpdatesMu.Lock()
	if len(s.blockUpdates) == 0 {
		s.blockUpdates = updates
	} else {
		for key, update := range updates {
			// Updates enqueued during this flush describe newer world state.
			if _, newer := s.blockUpdates[key]; !newer {
				if len(s.blockUpdates) >= maxPendingBlockUpdates {
					s.logBlockUpdateDrop()
					continue
				}
				s.blockUpdates[key] = update
			}
		}
	}
	s.blockUpdatesMu.Unlock()
}

// enqueuePacketAfterBlock retains an effect behind a pending state/actor update.
// An already flushed state needs only the effect; queue limits still apply.
func (s *Session) enqueuePacketAfterBlock(pos cube.Pos, p proto.Packet) {
	s.blockUpdatesMu.Lock()
	defer s.blockUpdatesMu.Unlock()
	if s.blockUpdates == nil {
		s.blockUpdates = make(map[blockUpdateKey]blockUpdateData, 64)
	}
	key := blockUpdateKey{pos: pos}
	update, exists := s.blockUpdates[key]
	if !exists {
		if len(s.blockUpdates) >= maxPendingBlockUpdates {
			s.logBlockUpdateDrop()
			return
		}
		update = blockUpdateData{pos: mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])}, actorOnly: true}
	}
	if len(update.afterPackets) >= maxBlockUpdatesPerTick {
		s.logBlockUpdateDrop()
		return
	}
	update.afterPackets = append(update.afterPackets, p)
	s.blockUpdates[key] = update
}

// enqueueBellRingUpdate preserves the repeated state and actor notification
// observed on BDS, without bypassing the existing block queue/backlog limits.
func (s *Session) enqueueBellRingUpdate(pos cube.Pos, bell block.Bell) {
	data := clientActorNBT(bell.EncodeNBT(), pos)
	s.blockUpdatesMu.Lock()
	defer s.blockUpdatesMu.Unlock()
	if s.blockUpdates == nil {
		s.blockUpdates = make(map[blockUpdateKey]blockUpdateData, 64)
	}
	key := blockUpdateKey{pos: pos}
	update, exists := s.blockUpdates[key]
	if !exists {
		if len(s.blockUpdates) >= maxPendingBlockUpdates {
			s.logBlockUpdateDrop()
			return
		}
		// The ordinary network update was already flushed. Only the second,
		// neighbour-only update remains, followed by the actor pair.
		update = blockUpdateData{pos: mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])}, runtimeID: s.blockHash(bell), flags: mc.BlockUpdateNeighbours}
	} else {
		if update.actorOnly {
			update.actorOnly = false
			update.runtimeID = s.blockHash(bell)
		}
		update.flags = mc.BlockUpdateNetwork | mc.BlockUpdateNeighbours
		update.repeatBlockUpdate = true
	}
	if len(update.actors)+2 > maxBlockUpdatesPerTick {
		s.logBlockUpdateDrop()
		return
	}
	update.nbt = nil
	update.actors = append(update.actors, data, data)
	s.blockUpdates[key] = update
}

func (s *Session) enqueueBellUseRejection(pos cube.Pos, bell block.Bell) {
	s.blockUpdatesMu.Lock()
	defer s.blockUpdatesMu.Unlock()
	if s.blockUpdates == nil {
		s.blockUpdates = make(map[blockUpdateKey]blockUpdateData, 64)
	}
	key := blockUpdateKey{pos: pos}
	update, exists := s.blockUpdates[key]
	if !exists && len(s.blockUpdates) >= maxPendingBlockUpdates {
		s.logBlockUpdateDrop()
		return
	}
	// A rejected use confirms the state only; it must not restart client
	// animation by sending another idle actor compound.
	// Preserve animation/effects from an earlier accepted ring that has
	// not yet passed the backlog; this rejection adds no new actor data.
	update.pos = mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])}
	update.runtimeID = s.blockHash(bell)
	update.flags = mc.BlockUpdateNetwork | mc.BlockUpdateNeighbours
	update.actorOnly = false
	s.blockUpdates[key] = update
}

// enqueueBlockActorUpdate retains actor notifications without coalescing native
// duplicates. The containing block and its parent are flushed first. A later
// block replacement supersedes these notifications through enqueueBlockUpdate.
func (s *Session) enqueueBlockActorUpdate(pos, parent cube.Pos, data map[string]any) {
	s.blockUpdatesMu.Lock()
	defer s.blockUpdatesMu.Unlock()
	if s.blockUpdates == nil {
		s.blockUpdates = make(map[blockUpdateKey]blockUpdateData, 64)
	}
	key := blockUpdateKey{pos: pos}
	update, exists := s.blockUpdates[key]
	if !exists {
		if len(s.blockUpdates) >= maxPendingBlockUpdates {
			s.logBlockUpdateDrop()
			return
		}
		update = blockUpdateData{pos: mc.BlockPos{int32(pos[0]), int32(pos[1]), int32(pos[2])}, actorOnly: true}
	}
	if len(update.actors) >= maxBlockUpdatesPerTick {
		s.logBlockUpdateDrop()
		return
	}
	if pos != parent {
		update.after = &parent
	} else {
		update.after = nil
	}
	update.actors = append(update.actors, data)
	s.blockUpdates[key] = update
}

func blockUpdateEntryPacketCount(update *blockUpdateData) int {
	n := blockUpdateDataPacketCount(update)
	for i := range update.prior {
		n += blockUpdateDataPacketCount(&update.prior[i])
	}
	return n
}

func blockUpdateDataPacketCount(update *blockUpdateData) int {
	n := 0
	if !update.actorOnly {
		n++
		if update.repeatBlockUpdate {
			n++
		}
		if update.nbt != nil {
			n++
		}
	}
	return n + len(update.actors) + len(update.afterPackets)
}

func (s *Session) writeBlockUpdateData(update *blockUpdateData) {
	if !update.actorOnly {
		s.writePacket(&mc.UpdateBlockPacket{
			Position:          update.pos,
			NewBlockRuntimeID: update.runtimeID,
			Flags:             update.flags,
			Layer:             update.layer,
		})
		if update.repeatBlockUpdate {
			s.writePacket(&mc.UpdateBlockPacket{Position: update.pos, NewBlockRuntimeID: update.runtimeID, Flags: mc.BlockUpdateNeighbours, Layer: update.layer})
		}
		if update.nbt != nil {
			s.writePacket(&mc.BlockActorDataPacket{
				Position: update.pos,
				NBTData:  update.nbt,
			})
		}
	}
	for _, data := range update.actors {
		s.writePacket(&mc.BlockActorDataPacket{Position: update.pos, NBTData: data})
	}
	for _, p := range update.afterPackets {
		s.writePacket(p)
	}
}

func (s *Session) logBlockUpdateDrop() {
	drops := s.blockUpdateDrops.Add(1)
	now := time.Now().UnixNano()
	last := s.blockUpdateLastLog.Load()
	if now-last > int64(time.Second) && s.blockUpdateLastLog.CompareAndSwap(last, now) {
		s.conf.Log.Warn("dropping block updates due to backlog", "dropped", drops)
	}
}
