package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type testReleaser struct{ held item.Stack }

func (r *testReleaser) Close() error                        { return nil }
func (r *testReleaser) H() *world.EntityHandle              { return nil }
func (r *testReleaser) Position() mgl64.Vec3                { return mgl64.Vec3{} }
func (r *testReleaser) Rotation() cube.Rotation             { return cube.Rotation{} }
func (r *testReleaser) GameMode() world.GameMode            { return world.GameModeSurvival }
func (r *testReleaser) HeldItems() (item.Stack, item.Stack) { return r.held, item.Stack{} }
func (r *testReleaser) SetHeldItems(main, _ item.Stack)     { r.held = main }
func (r *testReleaser) PlaySound(world.Sound)               {}
func (r *testReleaser) EyeHeight() float64                  { return 1.62 }
func (r *testReleaser) SetCooldown(world.Item, int)         {}
func (r *testReleaser) UsingItem() bool                     { return false }
func (r *testReleaser) ReleaseItem()                        {}
func (r *testReleaser) UseItem()                            {}

func TestCrossbowInvalidChargedItemNoPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		cb := item.Crossbow{Item: item.NewStack(item.Apple{}, 1)}
		r := &testReleaser{held: item.NewStack(cb, 1)}
		ctx := &item.UseContext{}
		defer func() {
			if rec := recover(); rec != nil {
				t.Fatalf("Crossbow.ReleaseCharge panicked on non-arrow charged item: %v", rec)
			}
		}()
		if !cb.ReleaseCharge(r, tx, ctx) {
			t.Fatal("expected ReleaseCharge to clear invalid charged item")
		}
	})
}

func TestStackUnbreakableAndForcedEnchantments(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
	unbreakable := sword.AsUnbreakable()
	if sword.Comparable(unbreakable) {
		t.Fatal("Comparable ignored unbreakable flag")
	}
	if !unbreakable.Comparable(sword.AsUnbreakable()) {
		t.Fatal("identical unbreakable stacks should be comparable")
	}

	// WithItem preserves forced enchantments and unbreakable even when damage >= new max durability.
	forced := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).
		Damage(1000).
		AsUnbreakable().
		WithForcedEnchantments(item.NewEnchantment(enchantment.Protection, 2))
	iron := forced.WithItem(item.Sword{Tier: item.ToolTierIron})
	if !iron.Unbreakable() || iron.Empty() {
		t.Fatalf("WithItem lost unbreakable item: %v", iron)
	}
	if e, ok := iron.Enchantment(enchantment.Protection); !ok || e.Level() != 2 {
		t.Fatalf("WithItem dropped forced enchantment: %v", iron.Enchantments())
	}

	// ReadTag reads Unbreakable before Damage so high damage does not destroy an unbreakable item.
	tag := map[string]any{"Damage": int32(50000), "Unbreakable": uint8(1)}
	decoded := item.ReadTag(tag, item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1))
	if decoded.Empty() || !decoded.Unbreakable() {
		t.Fatalf("ReadTag destroyed unbreakable item: %v", decoded)
	}
}

func TestReadDamageInt32(t *testing.T) {
	// Custom high-durability item via NBT round-trip check using int32 Damage value > MaxInt16.
	base := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1)
	decoded := item.ReadTag(map[string]any{"Damage": int32(40000)}, base)
	// Diamond pickaxe has 1561 durability; damage 40000 must break it (not wrap/reset to 0!).
	if !decoded.Empty() {
		t.Fatalf("ReadTag ignored int32 Damage=40000, got durability %d", decoded.Durability())
	}
}

func TestCanonicalAndLegacyNBTUint8(t *testing.T) {
	s, err := item.StackFromStructureNBT(map[string]any{
		"id":    "minecraft:diamond_sword",
		"count": uint8(1),
		"components": map[string]any{
			"minecraft:damage":      uint8(10),
			"minecraft:unbreakable": uint8(1),
			"minecraft:enchantments": map[string]any{
				"minecraft:sharpness": uint8(3),
			},
		},
	})
	if err != nil {
		t.Fatalf("StackFromStructureNBT failed on uint8 values: %v", err)
	}
	if !s.Unbreakable() {
		t.Fatal("lost uint8 unbreakable component")
	}
	if s.MaxDurability()-s.Durability() != 10 {
		t.Fatalf("damage = %d, want 10", s.MaxDurability()-s.Durability())
	}
	if e, ok := s.Enchantment(enchantment.Sharpness); !ok || e.Level() != 3 {
		t.Fatalf("enchantments = %v, want sharpness 3", s.Enchantments())
	}

	legacy, err := item.StackFromStructureNBT(map[string]any{
		"id":    "minecraft:iron_pickaxe",
		"Count": uint8(1),
		"tag": map[string]any{
			"Damage":      uint8(5),
			"Unbreakable": uint8(1),
			"Enchantments": []any{
				map[string]any{"id": "minecraft:efficiency", "lvl": uint8(2)},
			},
		},
	})
	if err != nil {
		t.Fatalf("StackFromStructureNBT failed on legacy uint8 tag: %v", err)
	}
	if !legacy.Unbreakable() || legacy.MaxDurability()-legacy.Durability() != 5 {
		t.Fatalf("legacy unbreakable=%v damage=%d", legacy.Unbreakable(), legacy.MaxDurability()-legacy.Durability())
	}
	if e, ok := legacy.Enchantment(enchantment.Efficiency); !ok || e.Level() != 2 {
		t.Fatalf("legacy enchantments = %v, want efficiency 2", legacy.Enchantments())
	}
}

func TestUnbreakingReduceNonPositiveLevel(t *testing.T) {
	pick := item.Pickaxe{Tier: item.ToolTierIron}
	for _, lvl := range []int{0, -1, -5} {
		if got := enchantment.Unbreaking.Reduce(pick, lvl, 10); got != 10 {
			t.Fatalf("Reduce(level=%d, amount=10) = %d, want 10", lvl, got)
		}
	}
}
