package block

import (
	"maps"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
)

func (h Beehive) ScheduledTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	tickBeehive(pos, h, tx, r)
}

func (h BeeNest) ScheduledTick(pos cube.Pos, tx *world.Tx, r *rand.Rand) {
	tickBeehive(pos, h.Beehive, tx, r)
}

func (h Beehive) RandomTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if len(h.Occupants) != 0 {
		tx.ScheduleBlockUpdate(pos, h, time.Second/20)
	}
}

func (h BeeNest) RandomTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if len(h.Occupants) != 0 {
		tx.ScheduleBlockUpdate(pos, h, time.Second/20)
	}
}

func tickBeehive(pos cube.Pos, h Beehive, tx *world.Tx, r *rand.Rand) {
	current := tx.Block(pos)
	released := false
	if h.hasNearbyFire(pos, tx) {
		h.Occupants = emergencyReleaseHiveOccupants(pos, h.Occupants, tx, nil, false)
		tx.SetBlock(pos, currentWithBeehive(current, h), nil)
		return
	}
	// Only the residence counters change while bees stay inside. Leave the
	// larger SaveData payload untouched until a bee actually tries to leave.
	h.Occupants = slices.Clone(h.Occupants)
	for i := 0; i < len(h.Occupants); {
		o, ok := h.Occupants[i].(map[string]any)
		if !ok || o == nil {
			i++
			continue
		}
		o = maps.Clone(o)
		h.Occupants[i] = o
		left := int(nbtconv.Int32(o, "TicksLeftToStay")) - 1
		ready := left <= 0
		extra := hiveBeeState(o)
		if extra != nil {
			extra = maps.Clone(extra)
			if _, current := o["adamant:state"].(map[string]any); !current {
				delete(o, "adamant:java")
			}
			o["adamant:state"] = extra
			ticks, minimum := nbtconv.Int32(extra, "ticks_in_hive"), nbtconv.Int32(extra, "min_ticks_in_hive")
			ready = ticks > minimum
			ticks++
			extra["ticks_in_hive"] = ticks
			left = int(max(int64(0), min(int64(2147483647), int64(minimum)-int64(ticks)+2)))
		}
		if ready {
			hadNectar := hiveBeeHasNectarFromOccupant(o)
			if releaseHiveOccupant(pos, o, tx, false, false) != nil {
				if hadNectar && h.HoneyLevel < 5 {
					increase := 1
					if r.IntN(100) == 0 {
						increase = 2
					}
					if h.HoneyLevel+increase > 5 {
						increase--
					}
					h.HoneyLevel += increase
				}
				h.Occupants = slices.Delete(h.Occupants, i, i+1)
				released = true
				continue
			}
			if extra == nil {
				left = 20
			}
		}
		o["TicksLeftToStay"] = int32(left)
		i++
	}
	if released {
		tx.SetBlock(pos, currentWithBeehive(current, h), nil)
	} else {
		// BeehiveBlockEntity.serverTick calls setChanged only for a bee it
		// released: the time the bees stayed counts on without a word to
		// the viewers, who were sent the hive again every tick.
		tx.SetBlockEntity(pos, currentWithBeehive(current, h))
	}
	if len(h.Occupants) > 0 {
		tx.ScheduleBlockUpdate(pos, currentWithBeehive(current, h), time.Second/20)
	}
}

func currentWithBeehive(current world.Block, h Beehive) world.Block {
	if _, ok := current.(BeeNest); ok {
		return BeeNest{Beehive: h}
	}
	return h
}

// EmergencyRelease lets bees escape even when the entrance is blocked.
func (h Beehive) EmergencyRelease(pos cube.Pos, tx *world.Tx) {
	h.Occupants = emergencyReleaseHiveOccupants(pos, h.Occupants, tx, nil, true)
	tx.SetBlock(pos, currentWithBeehive(tx.Block(pos), h), nil)
}

// EmergencyRelease lets bees escape even when the entrance is blocked.
func (h BeeNest) EmergencyRelease(pos cube.Pos, tx *world.Tx) {
	h.Beehive.EmergencyRelease(pos, tx)
}

func (h Beehive) hasNearbyFire(pos cube.Pos, tx *world.Tx) bool {
	for x := -1; x <= 1; x++ {
		for y := -1; y <= 1; y++ {
			for z := -1; z <= 1; z++ {
				name, _ := tx.Block(pos.Add(cube.Pos{x, y, z})).EncodeBlock()
				if name == "minecraft:fire" || name == "minecraft:soul_fire" {
					return true
				}
			}
		}
	}
	return false
}

// emergencyReleaseHiveOccupants ports BeehiveBlockEntity.emptyAllLivingFromHive:
// the released bees within four blocks of the player attack it, or stay out
// of the hive for 20 seconds while smoke calms them. Bees that could not
// spawn stay in the hive.
func emergencyReleaseHiveOccupants(pos cube.Pos, occupants []any, tx *world.Tx, player world.Entity, hiveFlowerChance bool) []any {
	sedated := player != nil && campfireSmokes(pos, tx)
	var remaining []any
	for _, raw := range occupants {
		o, ok := raw.(map[string]any)
		if !ok || o == nil {
			remaining = append(remaining, raw)
			continue
		}
		released := releaseHiveOccupant(pos, o, tx, true, hiveFlowerChance)
		if released == nil {
			remaining = append(remaining, raw)
			continue
		}
		if player == nil {
			continue
		}
		bee, ok := released.Entity(tx)
		if !ok || bee.Position().Sub(player.Position()).LenSqr() > 16 {
			continue
		}
		if b, ok := bee.(hiveBee); ok {
			if sedated {
				b.SetStayOutOfHive(400)
			} else {
				b.SetTarget(player)
			}
		}
	}
	return remaining
}

func releaseHiveOccupant(pos cube.Pos, occupant map[string]any, tx *world.Tx, emergency, hiveFlowerChance bool) *world.EntityHandle {
	id, _ := occupant["ActorIdentifier"].(string)
	if id == "" {
		id = "minecraft:bee"
	} else if id != "minecraft:bee" {
		return nil
	}
	face := cube.FaceNorth
	switch hive := tx.Block(pos).(type) {
	case Beehive:
		face = hive.Facing.Face()
	case BeeNest:
		face = hive.Facing.Face()
	}
	front := pos.Side(face)
	frontBlocked := len(tx.Block(front).Model().BBox(front, tx)) != 0
	if stateID, err := tx.BlockStateID(front); err == nil {
		shape, err := gamedata.BlockGenerationShapeID(stateID)
		if err != nil {
			tx.World().Log().Warn("bee_hive: failed to look up generation shape", "stateID", stateID, "err", err)
		} else {
			frontBlocked = !shape.CollisionEmpty
		}
	}
	if !emergency && (frontBlocked || BeesStayInHive(tx)) {
		return nil
	}
	reg := tx.World().EntityRegistry()
	spawn := reg.Config().SpawnMobFromNBT
	if spawn == nil {
		return nil
	}
	// A failed spawn must not consume nectar or reset the stored bee.
	data, _ := occupant["SaveData"].(map[string]any)
	data = cloneHiveMap(data)
	if state := hiveBeeState(data); state != nil {
		// BeehiveBlockEntity.Occupant.createEntity: the bee forgets its
		// counters, hovers and knows this hive as its home.
		for _, key := range [...]string{"CannotEnterHiveTicks", "TicksSincePollination", "CropsGrownSincePollination"} {
			delete(state, key)
		}
		state["hive_pos"] = map[string]any{"X": int32(pos[0]), "Y": int32(pos[1]), "Z": int32(pos[2])}
		state["NoGravity"] = byte(1)
		if flower := hiveFlowerPos(tx.Block(pos)); flower != nil {
			if _, exists := state["flower_pos"]; !exists {
				if !hiveFlowerChance || tx.RegionRandom().NextFloat() < 0.9 {
					state["flower_pos"] = cloneHiveMap(flower)
				}
			}
		}
	}
	if !emergency {
		hiveBeeClearNectar(data)
	}
	opts := world.EntitySpawnOpts{Position: pos.Vec3Centre(), SpawnReason: "bee_hive"}
	handle := spawn(reg, id, opts, data)
	if handle == nil {
		return nil
	}
	spawned := handle.WorldlessEntity(tx)
	if id == "minecraft:bee" {
		box := handle.Type().BBox(spawned)
		delta := 0.0
		if !frontBlocked {
			delta = .55 + float64(float32(box.Width())/2)
		}
		spawnPos := pos.Vec3Centre().Add(front.Sub(pos).Vec3().Mul(delta))
		spawnPos[1] -= float64(float32(box.Height()) / 2)
		handle.SetPosition(spawnPos)
	}
	tx.PlaySound(pos.Vec3Centre(), sound.Event{Name: "block.beehive.exit"})
	tx.EmitGameEvent(world.GameEventBlockChange, pos.Vec3Centre(), world.GameEventContext{Source: spawned, AffectedState: tx.Block(pos)})
	if tx.AddEntity(handle) == nil {
		return nil
	}
	return handle
}
