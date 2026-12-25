// Code generated from protocol/bedrock/internal/bedrockdata/testdata/v2259/crafting.json.zst; DO NOT EDIT.

package recipe

import (
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

type dfPotionDef struct {
	inName  string
	inMeta  int16
	rgName  string
	rgMeta  int16
	outName string
	outMeta int16
}

type dfShapedDef struct {
	block    string
	w, h     int
	input    []dfItemRef
	outName  string
	outMeta  int16
	outCount int
}

type dfItemRef struct {
	name  string
	meta  int16
	count int
}

func dfStack(name string, meta int16, count int) (item.Stack, bool) {
	if name == "" {
		return item.Stack{}, true
	}
	it, ok := world.ItemByName(name, meta)
	if !ok {
		return item.Stack{}, false
	}
	return item.NewStack(it, count), true
}

func registerDeepFreezeRecipes() {
	registerDeepFreezePotions()
	registerDeepFreezeShaped()
	registerDeepFreezeShapeless()
}

func registerDeepFreezePotions() {
	for _, p := range []dfPotionDef{
		{"minecraft:lingering_potion", 4, "minecraft:ice_ball", 0, "minecraft:lingering_potion", 47},
		{"minecraft:lingering_potion", 47, "minecraft:redstone", 0, "minecraft:lingering_potion", 48},
		{"minecraft:potion", 4, "minecraft:ice_ball", 0, "minecraft:potion", 47},
		{"minecraft:potion", 47, "minecraft:redstone", 0, "minecraft:potion", 48},
		{"minecraft:splash_potion", 4, "minecraft:ice_ball", 0, "minecraft:splash_potion", 47},
		{"minecraft:splash_potion", 47, "minecraft:redstone", 0, "minecraft:splash_potion", 48},
	} {
		in, ok1 := dfStack(p.inName, p.inMeta, 1)
		rg, ok2 := dfStack(p.rgName, p.rgMeta, 1)
		out, ok3 := dfStack(p.outName, p.outMeta, 1)
		if ok1 && ok2 && ok3 {
			Register(Potion{recipe{input: []Item{in, rg}, output: []item.Stack{out}, block: "brewing_stand"}})
		}
	}
}

func registerDeepFreezeShaped() {
	for _, s := range []dfShapedDef{
		{block: "crafting_table", w: 1, h: 2, outName: "minecraft:calcite_pillar", outMeta: 0, outCount: 2, input: []dfItemRef{{"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}}},
		{block: "crafting_table", w: 1, h: 2, outName: "minecraft:chiseled_packed_ice", outMeta: 0, outCount: 1, input: []dfItemRef{{"minecraft:packed_ice_brick_slab", 0, 1}, {"minecraft:packed_ice_brick_slab", 0, 1}}},
		{block: "crafting_table", w: 2, h: 2, outName: "minecraft:packed_ice_bricks", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:packed_ice", 0, 1}, {"minecraft:packed_ice", 0, 1}, {"minecraft:packed_ice", 0, 1}, {"minecraft:packed_ice", 0, 1}}},
		{block: "crafting_table", w: 2, h: 2, outName: "minecraft:polished_calcite", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}}},
		{block: "crafting_table", w: 2, h: 2, outName: "minecraft:polished_calcite_bricks", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}}},
		{block: "crafting_table", w: 2, h: 2, outName: "minecraft:snow_bricks", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:snow", 0, 1}, {"minecraft:snow", 0, 1}, {"minecraft:snow", 0, 1}, {"minecraft:snow", 0, 1}}},
		{block: "crafting_table", w: 3, h: 1, outName: "minecraft:calcite_slab", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 1, outName: "minecraft:packed_ice_brick_slab", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 1, outName: "minecraft:polished_calcite_brick_slab", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 1, outName: "minecraft:polished_calcite_slab", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 1, outName: "minecraft:snow_brick_slab", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 2, outName: "minecraft:calcite_wall", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 2, outName: "minecraft:packed_ice_brick_wall", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 2, outName: "minecraft:polished_calcite_brick_wall", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 2, outName: "minecraft:polished_calcite_wall", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 2, outName: "minecraft:snow_brick_wall", outMeta: 0, outCount: 6, input: []dfItemRef{{"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:calcite_stairs", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:calcite", 0, 1}, {}, {}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}, {"minecraft:calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:packed_ice_brick_stairs", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:packed_ice_bricks", 0, 1}, {}, {}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}, {"minecraft:packed_ice_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:polished_calcite_brick_stairs", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:polished_calcite_bricks", 0, 1}, {}, {}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}, {"minecraft:polished_calcite_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:polished_calcite_stairs", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:polished_calcite", 0, 1}, {}, {}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}, {"minecraft:polished_calcite", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:snow_brick_stairs", outMeta: 0, outCount: 4, input: []dfItemRef{{"minecraft:snow_bricks", 0, 1}, {}, {}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}, {"minecraft:snow_bricks", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:arrow", outMeta: 47, outCount: 8, input: []dfItemRef{{"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:lingering_potion:46", 46, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:arrow", outMeta: 48, outCount: 8, input: []dfItemRef{{"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:lingering_potion:47", 47, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}}},
		{block: "crafting_table", w: 3, h: 3, outName: "minecraft:arrow", outMeta: 49, outCount: 8, input: []dfItemRef{{"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:lingering_potion:48", 48, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}, {"minecraft:arrow:0", 0, 1}}},
	} {
		out, ok := dfStack(s.outName, s.outMeta, s.outCount)
		if !ok {
			continue
		}
		inputs := make([]Item, 0, len(s.input))
		allOK := true
		for _, ref := range s.input {
			if ref.name == "" {
				inputs = append(inputs, item.Stack{})
				continue
			}
			st, ok := dfStack(ref.name, ref.meta, ref.count)
			if !ok {
				allOK = false
				break
			}
			inputs = append(inputs, st)
		}
		if allOK {
			Register(Shaped{shape: Shape{s.w, s.h}, recipe: recipe{input: inputs, output: []item.Stack{out}, block: s.block}})
		}
	}
}

func registerDeepFreezeShapeless() {
	for _, sl := range []struct {
		block, inName string
		inMeta        int16
		outName       string
		outMeta       int16
		outCount      int
	}{
		{"stonecutter", "minecraft:calcite", 0, "minecraft:calcite_pillar", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:calcite_slab", 0, 2},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:calcite_stairs", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:calcite_wall", 0, 1},
		{"stonecutter", "minecraft:packed_ice", 0, "minecraft:chiseled_packed_ice", 0, 1},
		{"stonecutter", "minecraft:packed_ice_bricks", 0, "minecraft:chiseled_packed_ice", 0, 1},
		{"stonecutter", "minecraft:packed_ice", 0, "minecraft:packed_ice_brick_slab", 0, 2},
		{"stonecutter", "minecraft:packed_ice_bricks", 0, "minecraft:packed_ice_brick_slab", 0, 2},
		{"stonecutter", "minecraft:packed_ice", 0, "minecraft:packed_ice_brick_stairs", 0, 1},
		{"stonecutter", "minecraft:packed_ice_bricks", 0, "minecraft:packed_ice_brick_stairs", 0, 1},
		{"stonecutter", "minecraft:packed_ice", 0, "minecraft:packed_ice_brick_wall", 0, 1},
		{"stonecutter", "minecraft:packed_ice_bricks", 0, "minecraft:packed_ice_brick_wall", 0, 1},
		{"stonecutter", "minecraft:packed_ice", 0, "minecraft:packed_ice_bricks", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_brick_slab", 0, 2},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_brick_slab", 0, 2},
		{"stonecutter", "minecraft:polished_calcite_bricks", 0, "minecraft:polished_calcite_brick_slab", 0, 2},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_brick_stairs", 0, 1},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_brick_stairs", 0, 1},
		{"stonecutter", "minecraft:polished_calcite_bricks", 0, "minecraft:polished_calcite_brick_stairs", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_brick_wall", 0, 1},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_brick_wall", 0, 1},
		{"stonecutter", "minecraft:polished_calcite_bricks", 0, "minecraft:polished_calcite_brick_wall", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_bricks", 0, 1},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_bricks", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_slab", 0, 2},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_slab", 0, 2},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_stairs", 0, 1},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_stairs", 0, 1},
		{"stonecutter", "minecraft:calcite", 0, "minecraft:polished_calcite_wall", 0, 1},
		{"stonecutter", "minecraft:polished_calcite", 0, "minecraft:polished_calcite_wall", 0, 1},
	} {
		if in, ok1 := dfStack(sl.inName, sl.inMeta, 1); ok1 {
			if out, ok2 := dfStack(sl.outName, sl.outMeta, sl.outCount); ok2 {
				Register(Shapeless{recipe{input: []Item{in}, output: []item.Stack{out}, block: sl.block}})
			}
		}
	}
}
