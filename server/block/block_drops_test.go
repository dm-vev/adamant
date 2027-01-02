package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
)

func TestStatefulBlocksDropCleanItems(t *testing.T) {
	cases := []struct {
		name  string
		block block.Breakable
		check func(t *testing.T, dropped world.Item)
	}{
		{
			name:  "button clears pressed and facing",
			block: block.Button{Type: block.WoodButton(), Facing: cube.FaceNorth, Pressed: true},
			check: func(t *testing.T, dropped world.Item) {
				b, ok := dropped.(block.Button)
				if !ok || b.Pressed || b.Facing != 0 || b.Type != block.WoodButton() {
					t.Fatalf("dropped button = %#v, want clean wood button", dropped)
				}
			},
		},
		{
			name:  "target clears signal",
			block: block.Target{Signal: 12},
			check: func(t *testing.T, dropped world.Item) {
				tg, ok := dropped.(block.Target)
				if !ok || tg.Signal != 0 {
					t.Fatalf("dropped target = %#v, want Signal=0", dropped)
				}
			},
		},
		{
			name:  "comparator clears output, powered, lit, subtract, facing",
			block: block.RedstoneComparator{Facing: cube.East, Subtract: true, Powered: true, Lit: true, Output: 11},
			check: func(t *testing.T, dropped world.Item) {
				c, ok := dropped.(block.RedstoneComparator)
				if !ok || c != (block.RedstoneComparator{}) {
					t.Fatalf("dropped comparator = %#v, want zero RedstoneComparator", dropped)
				}
			},
		},
		{
			name:  "bell clears ringing and powered state",
			block: block.Bell{Attach: block.HangingBellAttachment(), Facing: cube.South, Powered: true},
			check: func(t *testing.T, dropped world.Item) {
				b, ok := dropped.(block.Bell)
				if !ok || b != (block.Bell{}) {
					t.Fatalf("dropped bell = %#v, want zero Bell", dropped)
				}
			},
		},
		{
			name:  "repeater clears powered, locked, delay, facing",
			block: block.RedstoneRepeater{Facing: cube.West, Delay: 3, Powered: true, Locked: true},
			check: func(t *testing.T, dropped world.Item) {
				r, ok := dropped.(block.RedstoneRepeater)
				if !ok || r != (block.RedstoneRepeater{}) {
					t.Fatalf("dropped repeater = %#v, want zero RedstoneRepeater", dropped)
				}
			},
		},
		{
			name:  "tripwire hook clears attached, powered, facing",
			block: block.TripwireHook{Facing: cube.North, Attached: true, Powered: true},
			check: func(t *testing.T, dropped world.Item) {
				h, ok := dropped.(block.TripwireHook)
				if !ok || h != (block.TripwireHook{}) {
					t.Fatalf("dropped tripwire hook = %#v, want zero TripwireHook", dropped)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drops := tc.block.BreakInfo().Drops(nil, nil)
			if len(drops) != 1 {
				t.Fatalf("got %d drops, want 1", len(drops))
			}
			tc.check(t, drops[0].Item())
		})
	}
}

func TestBlockDropsDiscardPlacedState(t *testing.T) {
	silk := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
		WithEnchantments(item.NewEnchantment(enchantment.SilkTouch, 1))
	silkTool := silk.Item().(item.Tool)
	cases := []struct {
		name  string
		bl    block.Breakable
		tool  item.Tool
		ench  []item.Enchantment
		check func(t *testing.T, got world.Item)
	}{
		{
			name: "bed head occupied",
			bl:   block.Bed{Colour: item.ColourRed(), Facing: cube.East, Head: true, Occupied: true},
			check: func(t *testing.T, got world.Item) {
				if b, ok := got.(block.Bed); !ok || b != (block.Bed{Colour: item.ColourRed()}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "double flower upper",
			bl:   block.DoubleFlower{Type: block.RoseBush(), UpperPart: true},
			check: func(t *testing.T, got world.Item) {
				if d, ok := got.(block.DoubleFlower); !ok || d != (block.DoubleFlower{Type: block.RoseBush()}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "wood door open top right",
			bl:   block.WoodDoor{Wood: block.SpruceWood(), Facing: cube.South, Open: true, Top: true, Right: true},
			check: func(t *testing.T, got world.Item) {
				if d, ok := got.(block.WoodDoor); !ok || d != (block.WoodDoor{Wood: block.SpruceWood()}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "copper door open top right",
			bl:   block.CopperDoor{Oxidation: block.ExposedOxidation(), Waxed: true, Facing: cube.West, Open: true, Top: true, Right: true},
			check: func(t *testing.T, got world.Item) {
				if d, ok := got.(block.CopperDoor); !ok || d != (block.CopperDoor{Oxidation: block.ExposedOxidation(), Waxed: true}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "respawn anchor charged",
			bl:   block.RespawnAnchor{Charge: 4},
			check: func(t *testing.T, got world.Item) {
				if r, ok := got.(block.RespawnAnchor); !ok || r != (block.RespawnAnchor{}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "chest",
			bl:   block.Chest{Facing: cube.South, CustomName: "Vault"},
			check: func(t *testing.T, got world.Item) {
				if c, ok := got.(block.Chest); !ok || c.Facing != 0 || c.CustomName != "" {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "copper chest",
			bl:   block.CopperChest{Chest: block.Chest{Facing: cube.North}, Oxidation: block.WeatheredOxidation(), Waxed: true},
			check: func(t *testing.T, got world.Item) {
				c, ok := got.(block.CopperChest)
				if !ok || c.Oxidation != block.WeatheredOxidation() || !c.Waxed || c.Facing != 0 {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "barrel",
			bl:   block.Barrel{Facing: cube.FaceUp, Open: true, CustomName: "Fish"},
			check: func(t *testing.T, got world.Item) {
				b, ok := got.(block.Barrel)
				if !ok || b.Facing != 0 || b.Open || b.CustomName != "" {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "piston sticky extended",
			bl:   block.Piston{Sticky: true, Facing: cube.FaceEast, Powered: true, State: 2},
			check: func(t *testing.T, got world.Item) {
				p, ok := got.(block.Piston)
				if !ok || !p.Sticky || p.Facing != 0 || p.Powered || p.State != 0 {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "copper bulb lit powered",
			bl:   block.CopperBulb{Oxidation: block.OxidisedOxidation(), Waxed: true, Lit: true, Powered: true},
			check: func(t *testing.T, got world.Item) {
				b, ok := got.(block.CopperBulb)
				if !ok || b != (block.CopperBulb{Oxidation: block.OxidisedOxidation(), Waxed: true}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "daylight detector inverted signal",
			bl:   block.DaylightDetector{Inverted: true, Signal: 12},
			check: func(t *testing.T, got world.Item) {
				d, ok := got.(block.DaylightDetector)
				if !ok || d != (block.DaylightDetector{}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "wood trapdoor open top",
			bl:   block.WoodTrapdoor{Wood: block.BirchWood(), Facing: cube.North, Open: true, Top: true},
			check: func(t *testing.T, got world.Item) {
				tr, ok := got.(block.WoodTrapdoor)
				if !ok || tr != (block.WoodTrapdoor{Wood: block.BirchWood()}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "copper trapdoor open top",
			bl:   block.CopperTrapdoor{Oxidation: block.WeatheredOxidation(), Waxed: true, Facing: cube.South, Open: true, Top: true},
			check: func(t *testing.T, got world.Item) {
				tr, ok := got.(block.CopperTrapdoor)
				if !ok || tr != (block.CopperTrapdoor{Oxidation: block.WeatheredOxidation(), Waxed: true}) {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "sculk sensor active silk",
			bl:   block.NewSculkSensorState(block.SculkSensorActive, 10, 5),
			tool: silkTool,
			ench: silk.Enchantments(),
			check: func(t *testing.T, got world.Item) {
				s, ok := got.(block.SculkSensor)
				if !ok || s.Phase != block.SculkSensorInactive || s.OutputPower() != 0 {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "calibrated sculk sensor active silk",
			bl:   block.NewCalibratedSculkSensorState(block.SculkSensorActive, cube.East, 10, 5),
			tool: silkTool,
			ench: silk.Enchantments(),
			check: func(t *testing.T, got world.Item) {
				s, ok := got.(block.CalibratedSculkSensor)
				if !ok || s.Phase != block.SculkSensorInactive || s.Facing != 0 || s.OutputPower() != 0 {
					t.Fatalf("got %#v", got)
				}
			},
		},
		{
			name: "sculk shrieker active can_summon silk",
			bl:   block.SculkShrieker{CanSummon: true, Shrieking: true, WarningLevel: 3},
			tool: silkTool,
			ench: silk.Enchantments(),
			check: func(t *testing.T, got world.Item) {
				s, ok := got.(block.SculkShrieker)
				if !ok || s.CanSummon || s.Shrieking || s.WarningLevel != 0 {
					t.Fatalf("got %#v", got)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drops := tc.bl.BreakInfo().Drops(tc.tool, tc.ench)
			if len(drops) != 1 {
				t.Fatalf("got %d drops, want 1", len(drops))
			}
			tc.check(t, drops[0].Item())
		})
	}
}
