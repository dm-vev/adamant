package entity

import "maps"

// nativeMobStateAndHealth reads the flat scalar fields of a mob whose saved
// state may be split between the root and the extended compound. The returned
// view is read-only. A saved zero health is distinct from an absent value.
func nativeMobStateAndHealth(n map[string]any) (state map[string]any, health, maximum float64, set bool) {
	state = n
	extra := readNativeMobExtraState(n)
	if extra != nil {
		state = maps.Clone(n)
		maps.Copy(state, extra)
	}

	scalars := state
	if attr, ok := nativeMobAttribute(n, "minecraft:health"); ok {
		health, maximum, set = attr.Current, attr.Base, true
		// Saves with extended state can have stale scalars at the root.
		// Only explicit scalars in that state override the attribute.
		if extra != nil {
			scalars = extra
		}
	}
	if v, ok := scalars["Health"].(float32); ok {
		health, set = float64(v), true
	}
	if v, ok := scalars["MaxHealth"].(float32); ok {
		maximum = float64(v)
	}
	return
}
