package entity

import (
	"github.com/dm-vev/adamant/server/world"
)

// mobPersistence exposes the state shared by mob saves. Species with their
// own air supply handle the Air tag separately.
type mobPersistence interface {
	persistenceFlags() (persistent, noAI bool)
	restoreFlags(persistent, noAI bool)
	airSupply() int
	restoreAir(air int)
}

func persistenceOf(data *world.EntityData) mobPersistence {
	if b, ok := data.Data.(mobAIBehaviour); ok {
		return b.mobAI()
	}
	return nil
}

// encodePersistence writes the persistence of a mob as the Persistent flag
// Bedrock saves actors with, its NoAI flag, and the Air it has left if it
// breathes as LivingEntity does.
func encodePersistence(data *world.EntityData) map[string]any {
	state := persistenceOf(data)
	if state == nil {
		return nil
	}
	persistent, noAI := state.persistenceFlags()
	out := map[string]any{"Persistent": boolByte(persistent)}
	if noAI {
		out["NoAI"] = byte(1)
	}
	if _, own := data.Data.(ownAirSupply); !own {
		out["Air"] = int16(state.airSupply())
	}
	return out
}

// decodePersistence reads the persistence of a mob from Bedrock's Persistent
// flag or Java's PersistenceRequired, its NoAI flag and its Air.
func decodePersistence(data *world.EntityData, m map[string]any) {
	state := persistenceOf(data)
	if state == nil {
		return
	}
	persistent := nbtBool(m, "Persistent") || nbtBool(m, "PersistenceRequired")
	if extra := readNativeMobExtraState(m); extra != nil {
		persistent = persistent || nbtBool(extra, "PersistenceRequired")
	}
	state.restoreFlags(persistent, nbtBool(m, "NoAI"))
	if air, ok := m["Air"].(int16); ok {
		if _, own := data.Data.(ownAirSupply); !own {
			state.restoreAir(int(air))
		}
	}
}

// nbtBool reads a flag Java may save as a byte or a bool.
func nbtBool(m map[string]any, key string) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case byte:
		return v != 0
	case int32:
		return v != 0
	}
	return false
}

// encodeSharedNBT writes the NBT many entity types share: their effects and
// whether they persist.
func encodeSharedNBT(data *world.EntityData) map[string]any {
	out := encodeMobEffects(data)
	if p := encodePersistence(data); p != nil {
		if out == nil {
			out = map[string]any{}
		}
		for k, v := range p {
			out[k] = v
		}
	}
	return out
}

// decodeSharedNBT reads what encodeSharedNBT writes.
func decodeSharedNBT(data *world.EntityData, m map[string]any) {
	decodeMobEffects(data, m)
	decodePersistence(data, m)
}
