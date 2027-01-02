package world

import "errors"

// NBT returns a detached native NBT representation of the entity in tx.
func (h *EntityHandle) NBT(tx *Tx) map[string]any {
	if h == nil || tx == nil || tx.World() == nil || h.w != tx.World() {
		return nil
	}
	return h.encodeNBT()
}

// MergeNBT merges patch into the entity's native NBT and refreshes its live
// entity view. Fields omitted from patch, including identity and position, are
// retained from the current handle state.
func (h *EntityHandle) MergeNBT(tx *Tx, patch map[string]any) error {
	if h == nil || tx == nil || tx.World() == nil || h.w != tx.World() {
		return errors.New("entity is not in the transaction world")
	}
	if len(patch) == 0 {
		return nil
	}
	merged := h.encodeNBT()
	_, hadID := merged["UniqueID"]
	mergeNBTMaps(merged, patch)
	// The snapshot contains both aliases. A change to just one must not
	// be shadowed by the previous value of the other.
	_, nameTag := patch["NameTag"]
	_, customName := patch["CustomName"]
	if nameTag && !customName {
		delete(merged, "CustomName")
	} else if customName && !nameTag {
		delete(merged, "NameTag")
	}
	_, yaw := patch["Yaw"]
	_, pitch := patch["Pitch"]
	if _, rotation := patch["Rotation"]; !rotation && (yaw || pitch) {
		delete(merged, "Rotation")
	}
	if !entityNBTLoadable(merged) {
		return errors.New("entity has an invalid position or rotation")
	}
	// The Bedrock actor identifier belongs to the engine, even on an
	// entity that has not yet been saved by MCDB.
	if hadID {
		merged["UniqueID"] = h.UniqueID()
	} else {
		delete(merged, "UniqueID")
	}
	h.applyNBT(merged, patch)
	h.t.DecodeNBT(merged, &h.data)
	if state := h.state; state != nil {
		// Entity.Close is a removal operation for most entity types, so replace
		// the cached view without closing it.
		state.ent, state.binds, state.binder = nil, false, nil
		state.isTicker, state.tickerChecked, state.ticker = false, false, nil
	}
	return nil
}

func mergeNBTMaps(destination, patch map[string]any) {
	for key, value := range patch {
		if value == nil {
			delete(destination, key)
			continue
		}
		patchMap, patchIsMap := value.(map[string]any)
		if patchIsMap {
			current, ok := destination[key].(map[string]any)
			if !ok {
				current = make(map[string]any)
			}
			mergeNBTMaps(current, patchMap)
			destination[key] = current
			continue
		}
		destination[key] = cloneNativeEntityNBTValue(value, false)
	}
}
