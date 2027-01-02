package world

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

// controlPlayers has the controllers of the players in the world act. A
// controller may take its player out of the world, or others in.
func (w *World) controlPlayers(tx *Tx) {
	list := w.playerList
	for i := 0; i >= 0; {
		i = w.controlPlayersFrom(tx, list, i)
	}
}

// controlPlayersFrom has the controllers of the players of list from i on
// act and returns -1 once done. A panic ends it early: it is blamed on the
// player, and the index after it returned.
func (w *World) controlPlayersFrom(tx *Tx, list []*EntityHandle, i int) (next int) {
	defer func() {
		if r := recover(); r != nil {
			if i < 0 || i >= len(list) || list[i] == nil {
				f := newFault(FaultPlayer, r)
				f.Type = panicSite()
				w.reportFault(f, quarantineKey{})
				next = i + 1
				return
			}
			h := list[i]
			f := newFault(FaultPlayer, r)
			if h.t != nil {
				f.Type = h.t.EncodeEntity()
			}
			f.Pos, f.Entity = cube.PosFromVec3(h.data.Pos), h
			w.blameEntity(tx, tx.CurrentTick(), h, f)
			next = i + 1
		}
	}()
	for ; i < len(list); i++ {
		h := list[i]
		if h == nil {
			continue
		}
		c := h.controller.Load()
		if c == nil {
			continue
		}
		if s := h.state; s != nil && s.quarantined {
			continue
		}
		if e, ok := h.Entity(tx); ok {
			(*c).Control(tx, e)
		}
	}
	return -1
}

// tickFrozenPlayers preserves player-side processing while suppressing world simulation.
func (t ticker) tickFrozenPlayers(tx *Tx, tick int64) {
	w := tx.World()
	for _, ref := range w.entityColumns {
		col := ref.col
		if col == nil || !col.Ready() {
			continue
		}
		for index := 0; index >= 0; {
			index = t.tickFrozenPlayersFrom(tx, tick, ref.pos, col, index)
		}
	}
}

// tickFrozenPlayersFrom ticks the players of col from index on, as
// tickEntityColumnFrom ticks entities.
func (t ticker) tickFrozenPlayersFrom(tx *Tx, tick int64, pos ChunkPos, col *Column, index int) (next int) {
	var handle *EntityHandle
	defer func() {
		if r := recover(); r != nil {
			next = t.entityPanicked(tx, tick, col, index, handle, r)
		}
	}()
	for index < len(col.Entities) {
		handle = col.Entities[index]
		if handle.Type().EncodeEntity() == "minecraft:player" {
			t.tickEntityHandle(tx, tick, handle, entityChunkRef{col: col, pos: pos}, true)
		}
		if index < len(col.Entities) && col.Entities[index] == handle {
			index++
		}
	}
	return -1
}

type inhabitedTimePlayer struct {
	pos  mgl64.Vec3
	area loaderActiveArea
}

// tickInhabitedTime follows the server's player-based chunk ticking rules:
// only real, non-spectator player viewers can age a nearby chunk, and chunks
// outside a loader's simulation area or the 128-block player radius do not age.
func (t ticker) tickInhabitedTime(w *World, loaders []*Loader) {
	if len(w.activeColumns) == 0 {
		return
	}
	simRadius := int32(w.tickRange())
	w.inhabitedStamp++
	stamp := w.inhabitedStamp
	for _, loader := range loaders {
		player, ok := loader.viewer.(interface {
			GameMode() GameMode
			Position() mgl64.Vec3
			H() *EntityHandle
		})
		if !ok || player.H() == nil || player.GameMode() == GameModeSpectator {
			continue
		}
		area := loader.activeArea(simRadius)
		if area.radius == 0 {
			continue
		}
		ppos := player.Position()
		pc := chunkPosFromVec3(ppos)
		minCX, maxCX := max(pc[0]-8, area.pos[0]-area.radius), min(pc[0]+8, area.pos[0]+area.radius)
		minCZ, maxCZ := max(pc[1]-8, area.pos[1]-area.radius), min(pc[1]+8, area.pos[1]+area.radius)
		for cx := minCX; cx <= maxCX; cx++ {
			dx := int64(cx) - int64(area.pos[0])
			dxSq := dx * dx
			if dxSq > area.radiusSq {
				continue
			}
			chunkX := float64(cx)*16 + 8
			px := ppos[0] - chunkX
			pxSq := px * px
			if pxSq >= 128*128 {
				continue
			}
			for cz := minCZ; cz <= maxCZ; cz++ {
				dz := int64(cz) - int64(area.pos[1])
				if dxSq+dz*dz > area.radiusSq {
					continue
				}
				idx, ok := w.activeColumnIndex[ChunkPos{cx, cz}]
				if !ok {
					continue
				}
				col := w.activeColumns[idx].col
				if col.inhabitedStamp == stamp {
					continue
				}
				chunkZ := float64(cz)*16 + 8
				pz := ppos[2] - chunkZ
				if pxSq+pz*pz < 128*128 {
					col.inhabitedStamp = stamp
					col.InhabitedTime++
					col.touch()
				}
			}
		}
	}
}
