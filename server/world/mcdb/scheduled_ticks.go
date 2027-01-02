package mcdb

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (db *DB) scheduledUpdates(g getter, k dbKey) ([]chunk.SavedScheduledTick, error) {
	data, err := g.get(k.Sum(keyPendingScheduledTicks))
	if err != nil {
		return nil, err
	}
	var saved scheduledUpdatesData
	if err := nbt.UnmarshalEncoding(data, &saved, nbt.LittleEndian); err != nil {
		return nil, fmt.Errorf("read nbt: %w", err)
	}

	updates := make([]chunk.SavedScheduledTick, 0, len(saved.TickList))
	bpe := chunk.BlockPaletteEncoding{Blocks: db.conf.Blocks}
	for _, entry := range saved.TickList {
		pos, err := scheduledTickPosition(entry)
		if err != nil {
			return nil, err
		}
		trigger, ok := entry["time"].(int64)
		if !ok {
			return nil, fmt.Errorf("read scheduled tick at %v: invalid time field", pos)
		}
		current := int64(saved.CurrentTick)
		if trigger < current+math.MinInt32 || trigger > current+math.MaxInt32 {
			return nil, fmt.Errorf("read scheduled tick at %v: delay out of range", pos)
		}
		state, ok := entry["blockState"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("read scheduled tick at %v: invalid blockState field", pos)
		}
		block, err := bpe.DecodeBlockState(state)
		if err != nil {
			return nil, fmt.Errorf("read scheduled tick at %v: decode block state: %w", pos, err)
		}
		tick := chunk.ScheduledTick{Pos: pos}
		switch state["name"] {
		case "minecraft:water", "minecraft:flowing_water", "minecraft:lava", "minecraft:flowing_lava":
			tick.Kind = chunk.FluidTick
		}
		extra, ok := entry["adamant:state"].(map[string]any)
		if !ok {
			extra, ok = entry["adamant:java"].(map[string]any)
		}
		if ok && len(extra) != 0 {
			var typeOK, kindOK, priorityOK bool
			tick.Type, typeOK = extra["type"].(string)
			kind, validKind := extra["kind"].(uint8)
			tick.Kind = chunk.ScheduledTickKind(kind)
			kindOK = validKind && (tick.Kind == chunk.BlockTick || tick.Kind == chunk.FluidTick)
			tick.Priority, priorityOK = extra["priority"].(int32)
			if !typeOK || tick.Type == "" || !kindOK || !priorityOK {
				return nil, fmt.Errorf("read scheduled tick at %v: invalid tick metadata", pos)
			}
		}
		updates = append(updates, chunk.SavedScheduledTick{
			ScheduledTick: tick,
			Delay:         int32(trigger - current),
			NativeBlock:   block,
		})
	}
	return updates, nil
}

func (db *DB) encodeScheduledUpdates(updates []chunk.SavedScheduledTick) ([]byte, error) {
	if len(updates) == 0 {
		return nil, nil
	}
	entries := make([]scheduledTickNBT, len(updates))
	palette := chunk.BlockPaletteEncoding{Blocks: db.conf.Blocks}
	for i, tick := range updates {
		if tick.Kind != chunk.BlockTick && tick.Kind != chunk.FluidTick {
			return nil, fmt.Errorf("store scheduled updates: invalid tick kind %d", tick.Kind)
		}
		var extra map[string]any
		if tick.Type != "" {
			extra = map[string]any{
				"type": tick.Type, "kind": uint8(tick.Kind), "priority": tick.Priority,
			}
		}
		state := palette.EncodeBlockState(tick.NativeBlock)
		if state.Name == "" {
			return nil, fmt.Errorf("store scheduled updates: unknown native block %d at %v", tick.NativeBlock, tick.Pos)
		}
		entries[i] = scheduledTickNBT{
			BlockState: state,
			Time:       int64(tick.Delay),
			X:          int32(tick.Pos[0]), Y: int32(tick.Pos[1]), Z: int32(tick.Pos[2]),
			Extra: extra,
		}
	}
	// BDS stores currentTick as an int and time as a long. Rebasing both to
	// zero retains paused delays; extra queue identity stays outside states.
	data, err := nbt.MarshalEncoding(scheduledUpdatesNBT{TickList: entries}, nbt.LittleEndian)
	if err != nil {
		return nil, fmt.Errorf("store scheduled updates: encode nbt: %w", err)
	}
	return data, nil
}

type scheduledTickNBT struct {
	BlockState any            `nbt:"blockState"`
	Time       int64          `nbt:"time"`
	X          int32          `nbt:"x"`
	Y          int32          `nbt:"y"`
	Z          int32          `nbt:"z"`
	Extra      map[string]any `nbt:"adamant:state,omitempty"`
}

type scheduledUpdatesNBT struct {
	CurrentTick int32              `nbt:"currentTick"`
	TickList    []scheduledTickNBT `nbt:"tickList"`
}

type scheduledUpdatesData struct {
	CurrentTick int32            `nbt:"currentTick"`
	TickList    []map[string]any `nbt:"tickList"`
}

func scheduledTickPosition(data map[string]any) (cube.Pos, error) {
	x, xOK := data["x"].(int32)
	y, yOK := data["y"].(int32)
	z, zOK := data["z"].(int32)
	if !xOK || !yOK || !zOK {
		return cube.Pos{}, fmt.Errorf("read scheduled tick: invalid position fields")
	}
	return cube.Pos{int(x), int(y), int(z)}, nil
}
