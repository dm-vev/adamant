package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFixesRound3CleanDrops(t *testing.T) {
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

func TestFixesRound3ZeroValueContainers(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		var br block.Barrel
		if br.Inventory(tx, pos) != nil {
			t.Fatal("zero-value barrel inventory should be nil")
		}
		br.AddViewer(nil, tx, pos)
		br.RemoveViewer(nil, tx, pos)
		br.BreakInfo().BreakHandler(pos, tx, nil)

		var bs block.BrewingStand
		bs.Tick(0, pos, tx)
		bs.BreakInfo().BreakHandler(pos, tx, nil)
		bs.AddViewer(nil, tx, pos)
		bs.RemoveViewer(nil, tx, pos)

		var f block.Furnace
		f.Tick(0, pos, tx)
		f.BreakInfo().BreakHandler(pos, tx, nil)

		var bf block.BlastFurnace
		bf.Tick(0, pos, tx)
		bf.BreakInfo().BreakHandler(pos, tx, nil)

		var sm block.Smoker
		sm.Tick(0, pos, tx)
		sm.BreakInfo().BreakHandler(pos, tx, nil)
	})
}

func TestFixesRound3BambooConsumesAndBoundsGrowth(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos.Side(cube.FaceDown), block.Grass{}, nil)
		tx.SetBlock(pos, block.Bamboo{}, nil)
		var ctx item.UseContext
		if !(block.Bamboo{}).UseOnBlock(pos, cube.FaceUp, mgl64.Vec3{}, tx, nil, &ctx) {
			t.Fatal("expected UseOnBlock on bamboo to grow")
		}
		if ctx.CountSub != 1 {
			t.Fatalf("UseOnBlock CountSub = %d, want 1", ctx.CountSub)
		}

		// Placing stone 2 blocks above the top must not be destroyed by bone meal growth.
		ceiling := pos.Add(cube.Pos{0, 3, 0})
		tx.SetBlock(ceiling, block.Stone{}, nil)
		for range 10 {
			(block.Bamboo{}).BoneMeal(pos, tx)
		}
		if _, ok := tx.Block(ceiling).(block.Stone); !ok {
			t.Fatalf("bamboo growth destroyed ceiling block: %T", tx.Block(ceiling))
		}
	})
}

func TestFixesRound3DoubleFlowerBoneMealClean(t *testing.T) {
	var dropped []item.Stack
	cfg := entity.DefaultRegistry.Config()
	origItem := cfg.Item
	cfg.Item = func(opts world.EntitySpawnOpts, it any) *world.EntityHandle {
		if s, ok := it.(item.Stack); ok {
			dropped = append(dropped, s)
		}
		return origItem(opts, it)
	}
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Entities:        cfg.New(entity.DefaultRegistry.Types()),
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	<-w.Exec(func(tx *world.Tx) {
		upper := block.DoubleFlower{Type: block.Peony(), UpperPart: true}
		upper.BoneMeal(pos, tx)
		if len(dropped) != 1 {
			t.Fatalf("got %d dropped items, want 1", len(dropped))
		}
		if df, ok := dropped[0].Item().(block.DoubleFlower); !ok || df.UpperPart || df.Type != block.Peony() {
			t.Fatalf("bone meal dropped %#v, want clean peony", dropped[0].Item())
		}
	})
}
