package block

import (
	"slices"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
)

func (h Beehive) EncodeNBT() map[string]any { return encodeBeehiveNBT("Beehive", h) }
func (h BeeNest) EncodeNBT() map[string]any { return encodeBeehiveNBT("Beehive", h.Beehive) }

func encodeBeehiveNBT(id string, h Beehive) map[string]any {
	// The honey level is the honey_level block state, as in Bedrock. Bees are
	// spawned when the hive is placed or generated, so BDS loading the world
	// must not spawn more.
	n := map[string]any{"id": id, "BlockEntityVersion": int32(0), "ShouldSpawnBees": uint8(0)}
	if len(h.Occupants) != 0 {
		n["Occupants"] = cloneHiveOccupants(h.Occupants)
	}
	if h.FlowerPos != nil {
		n["FlowerPos"] = cloneHiveMap(h.FlowerPos)
	}
	return n
}

func (h Beehive) DecodeNBT(n map[string]any) any { return decodeBeehiveNBT(h, n) }

func (h BeeNest) DecodeNBT(n map[string]any) any {
	h.Beehive = decodeBeehiveNBT(h.Beehive, n)
	return h
}

func decodeBeehiveNBT(h Beehive, n map[string]any) Beehive {
	// Earlier versions saved the honey level here too; BDS only keeps the
	// block state, which the hive already holds.
	level, ok := nbtconv.Integer(n, "HoneyLevel")
	if !ok {
		level = int64(h.HoneyLevel)
	}
	h.HoneyLevel = int(min(max(level, 0), 5))
	rawOccupants := nbtconv.Slice(n, "Occupants")
	h.Occupants = nil
	for _, raw := range rawOccupants {
		if len(h.Occupants) >= maxBeehiveOccupants {
			break
		}
		o, ok := raw.(map[string]any)
		if !ok || o == nil {
			continue
		}
		if id, ok := o["ActorIdentifier"].(string); ok && id != "" && id != "minecraft:bee" {
			continue
		}
		o = cloneHiveMap(o)
		if _, hasState := o["adamant:state"]; !hasState {
			if legacy, hasLegacy := o["adamant:java"]; hasLegacy {
				o["adamant:state"] = legacy
				delete(o, "adamant:java")
			}
		}
		h.Occupants = append(h.Occupants, o)
	}
	p, _ := n["FlowerPos"].(map[string]any)
	h.FlowerPos = cloneHiveMap(p)
	return h
}

func cloneHiveOccupants(occupants []any) []any {
	if occupants == nil {
		return nil
	}
	cloned := make([]any, len(occupants))
	for i, raw := range occupants {
		cloned[i] = cloneHiveValue(raw)
	}
	return cloned
}

func cloneHiveMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	cloned := make(map[string]any, len(m))
	for k, v := range m {
		cloned[k] = cloneHiveValue(v)
	}
	return cloned
}

// Lists can be typed before encoding and generic after loading. Preserve
// the concrete type, including the codec's slice-backed array tags.
func cloneHiveValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneHiveMap(x)
	case []any:
		return cloneHiveOccupants(x)
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, m := range x {
			out[i] = cloneHiveMap(m)
		}
		return out
	case []byte:
		return slices.Clone(x)
	case []bool:
		return slices.Clone(x)
	case []int16:
		return slices.Clone(x)
	case []int32:
		return slices.Clone(x)
	case []int64:
		return slices.Clone(x)
	case []float32:
		return slices.Clone(x)
	case []float64:
		return slices.Clone(x)
	case []string:
		return slices.Clone(x)
	case nbt.ByteArray:
		return slices.Clone(x)
	case nbt.Int32Array:
		return slices.Clone(x)
	case nbt.Int64Array:
		return slices.Clone(x)
	default:
		return v
	}
}

func (h Beehive) AddBeeOccupant(n map[string]any) (world.Block, bool) {
	if len(h.Occupants) >= maxBeehiveOccupants {
		return h, false
	}
	duration := int32(600)
	if hiveBeeHasNectar(n) {
		duration = 2400
	}
	h.Occupants = append(cloneHiveOccupants(h.Occupants), map[string]any{
		"ActorIdentifier": "minecraft:bee", "SaveData": cloneHiveMap(n), "TicksLeftToStay": duration,
	})
	if state := hiveBeeState(n); state != nil {
		if flower, ok := state["flower_pos"].(map[string]any); ok {
			h.FlowerPos = flower
		}
	}
	h.FlowerPos = cloneHiveMap(h.FlowerPos)
	return h, true
}

func (h Beehive) IsFull() bool { return len(h.Occupants) >= maxBeehiveOccupants }

// HasBees reports if bees occupy the hive, which makes it weigh as much as a
// full bundle, as BundleContents.BEEHIVE_WEIGHT.
func (h Beehive) HasBees() bool { return len(h.Occupants) > 0 }
func (h BeeNest) AddBeeOccupant(n map[string]any) (world.Block, bool) {
	hive, ok := h.Beehive.AddBeeOccupant(n)
	if !ok {
		return h, false
	}
	return BeeNest{Beehive: hive.(Beehive)}, true
}

func (h BeeNest) IsFull() bool { return h.Beehive.IsFull() }

func hiveBeeState(data map[string]any) map[string]any {
	state, ok := data["adamant:state"].(map[string]any)
	if !ok {
		state, _ = data["adamant:java"].(map[string]any)
	}
	return state
}

func hiveFlowerPos(block world.Block) map[string]any {
	switch h := block.(type) {
	case Beehive:
		return h.FlowerPos
	case BeeNest:
		return h.FlowerPos
	}
	return nil
}

func hiveBeeHasNectar(data map[string]any) bool {
	return nbtconv.Bool(hiveBeeState(data), "HasNectar")
}

func hiveBeeClearNectar(data map[string]any) {
	if state := hiveBeeState(data); state != nil {
		state["HasNectar"] = byte(0)
		state["CropsGrownSincePollination"] = int32(0)
	}
}

func hiveBeeHasNectarFromOccupant(occupant map[string]any) bool {
	data, _ := occupant["SaveData"].(map[string]any)
	return hiveBeeHasNectar(data)
}
