package world

import (
	"sync"

	"github.com/dm-vev/adamant/server/internal/gamedata"
)

const (
	vibrationListenable uint8 = 1 << iota
	vibrationSneakingIgnored
	vibrationShriekerListenable
	vibrationWardenListenable
)

const (
	vibrationOccluding uint8 = 1 << iota
	vibrationDampening
	movementClimbable
	movementHighSupport
)

var gameEventTags = sync.OnceValue(func() struct {
	events map[GameEvent]uint8
	blocks map[string]uint8
} {
	tags := struct {
		events map[GameEvent]uint8
		blocks map[string]uint8
	}{make(map[GameEvent]uint8), make(map[string]uint8)}
	for _, tag := range [...]struct {
		name string
		flag uint8
	}{
		{"vibrations", vibrationListenable},
		{"ignore_vibrations_sneaking", vibrationSneakingIgnored},
		{"shrieker_can_listen", vibrationShriekerListenable},
		{"warden_can_listen", vibrationWardenListenable},
	} {
		names, err := gamedata.GameEventTagMembers(tag.name)
		if err != nil {
			panic(err)
		}
		for _, name := range names {
			tags.events[GameEvent(name)] |= tag.flag
		}
	}
	// Bedrock gives piston transitions their own names. They use the
	// corresponding block-transition listener categories, absent from the
	// Java event-tag source used to initialize the common event set.
	tags.events[GameEventPistonContract] = tags.events[GameEventBlockDeactivate]
	tags.events[GameEventPistonExtend] = tags.events[GameEventBlockActivate]
	for _, tag := range [...]struct {
		name string
		flag uint8
	}{
		{"occludes_vibration_signals", vibrationOccluding},
		{"dampens_vibrations", vibrationDampening},
		{"climbable", movementClimbable},
		{"fences", movementHighSupport},
		{"walls", movementHighSupport},
		{"fence_gates", movementHighSupport},
	} {
		names, err := gamedata.BlockTagMembers(tag.name)
		if err != nil {
			panic(err)
		}
		for _, name := range names {
			tags.blocks[name] |= tag.flag
		}
	}
	tags.blocks["minecraft:powder_snow"] |= movementClimbable
	return tags
})

func isSneakingIgnored(event GameEvent) bool {
	return gameEventTags().events[event]&vibrationSneakingIgnored != 0
}

func isVibrationEvent(event GameEvent) bool {
	return gameEventTags().events[event]&vibrationListenable != 0
}

// GameEventShriekerCanListen uses the source SHRIEKER_CAN_LISTEN tag.
func GameEventShriekerCanListen(event GameEvent) bool {
	return gameEventTags().events[event]&vibrationShriekerListenable != 0
}

// GameEventWardenCanListen uses the source WARDEN_CAN_LISTEN tag.
func GameEventWardenCanListen(event GameEvent) bool {
	return gameEventTags().events[event]&vibrationWardenListenable != 0
}

// MovementBlockProperties returns the source movement-emission properties:
// climbable blocks count vertical travel, and tall supports retain their own
// position for legacy step effects rather than the block at feet minus 0.2.
func (tx *Tx) MovementBlockProperties(block Block) (climbable, highSupport bool) {
	flags := tx.World().gameEventBlockFlags(block)
	return flags&movementClimbable != 0, flags&movementHighSupport != 0
}

func (w *World) gameEventBlockFlags(block Block) uint8 {
	if block == nil {
		return 0
	}
	rid := w.conf.Blocks.BlockRuntimeID(block)
	if flags, ok := w.gameEventBlocks.load(rid); ok {
		return flags
	}
	name, _, _ := w.conf.Blocks.RuntimeIDToState(rid)
	if state, err := CanonicalState(w.conf.Blocks, NativeState{Block: rid, Liquid: w.conf.Blocks.AirRuntimeID()}); err == nil {
		name = state.Name
	}
	flags := gameEventTags().blocks[name]
	w.gameEventBlocks.store(rid, flags)
	return flags
}
