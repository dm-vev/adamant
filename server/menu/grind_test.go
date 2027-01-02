package menu_test

import (
	"math"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// orbs removes the experience orbs of tx and returns the experience they
// held and where they were spawned.
func orbs(tx *world.Tx) (experience int, at []mgl64.Vec3) {
	for e := range tx.Entities() {
		if orb, ok := e.(*entity.Ent); ok && e.H().Type() == entity.ExperienceOrbType {
			experience += orb.Behaviour().(*entity.ExperienceOrbBehaviour).Experience()
			at = append(at, e.Position())
			tx.RemoveEntity(e)
		}
	}
	return experience, at
}

// TestGrind grinds two damaged pickaxes, the first of efficiency V and the
// curse of vanishing: the result has the durability of both and 5% more,
// keeps the curse alone and was never worked, and the orbs at the eyes of
// the player hold between half the cost of efficiency V and all of it.
func TestGrind(t *testing.T) {
	pickaxe := item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1)
	cost, _ := enchantment.Efficiency.Cost(5)
	low, high := int(math.Ceil(float64(cost)/2)), cost
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		for range 50 {
			o := &stationOwner{mode: world.GameModeSurvival, pos: mgl64.Vec3{0.5, 1, 0.5}}
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, o, map[int]item.Stack{
				menu.UIGrindstoneFirst: pickaxe.Damage(200).WithAnvilCost(3).WithEnchantments(
					item.NewEnchantment(enchantment.Efficiency, 5), item.NewEnchantment(enchantment.CurseOfVanishing, 1)),
				menu.UIGrindstoneSecond: pickaxe.Damage(150),
			})
			if err := b.Grind(); err != nil {
				t.Fatal(err)
			}
			if _, at := orbs(tx); len(at) != 0 {
				t.Fatalf("grind spawned %d orbs before Commit", len(at))
			}
			b.Commit()
			res := uiSlot(inv, menu.UIResult)
			// 50 + 100 + 5% of 250.
			if res.Durability() != 162 || res.AnvilCost() != 0 {
				t.Errorf("durability %d and work %d, want 162 and 0", res.Durability(), res.AnvilCost())
			}
			if e := res.Enchantments(); len(e) != 1 || e[0].Type() != enchantment.CurseOfVanishing {
				t.Errorf("enchantments %v, want the curse of vanishing alone", e)
			}
			if !uiSlot(inv, menu.UIGrindstoneFirst).Empty() || !uiSlot(inv, menu.UIGrindstoneSecond).Empty() {
				t.Error("an input is left")
			}
			want := []menu.Name{
				roleName(menu.RoleGrindstoneFirst, menu.UIGrindstoneFirst),
				roleName(menu.RoleGrindstoneSecond, menu.UIGrindstoneSecond),
				roleName(menu.RoleResult, menu.UIResult),
			}
			if got := names(b); !slices.Equal(got, want) {
				t.Errorf("changes named %v, want %v", got, want)
			}
			xp, at := orbs(tx)
			if xp < low || xp > high {
				t.Errorf("%d experience dropped, want %d to %d", xp, low, high)
			}
			for _, pos := range at {
				if pos != o.pos.Add(mgl64.Vec3{0, 1.62}) {
					t.Errorf("an orb at %v, not at the eyes", pos)
				}
			}
		}
	})
}

// TestGrindOne grinds an input alone, in either slot: a curse and nothing
// else drops no experience.
func TestGrindOne(t *testing.T) {
	book := item.NewStack(item.EnchantedBook{}, 1).WithEnchantments(item.NewEnchantment(enchantment.CurseOfBinding, 1))
	for _, slot := range []int{menu.UIGrindstoneFirst, menu.UIGrindstoneSecond} {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{}, map[int]item.Stack{slot: book})
			if err := b.Grind(); err != nil {
				t.Fatal(err)
			}
			b.Commit()
			if res := uiSlot(inv, menu.UIResult); len(res.Enchantments()) != 1 {
				t.Errorf("the result is %v, want the book of the curse", res)
			}
			if xp, _ := orbs(tx); xp != 0 {
				t.Errorf("%d experience dropped for a curse", xp)
			}
		})
	}
}

// TestGrindRefused checks the requests of a grindstone refused before
// anything changes or drops.
func TestGrindRefused(t *testing.T) {
	pickaxe := item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Efficiency, 1))
	for _, tc := range []struct {
		name          string
		b             world.Block
		first, second item.Stack
	}{
		{"no grindstone", block.Stone{}, pickaxe, item.Stack{}},
		{"nothing", block.Grindstone{}, item.Stack{}, item.Stack{}},
		{"two sticks in a slot", block.Grindstone{}, item.NewStack(item.Stick{}, 2), item.Stack{}},
		{"a pickaxe and a sword", block.Grindstone{}, pickaxe, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)},
		{"two books", block.Grindstone{}, item.NewStack(item.Book{}, 1), item.NewStack(item.Book{}, 1)},
		{"a locked first input", block.Grindstone{}, pickaxe.WithLockMode(item.LockInSlot), item.Stack{}},
		{"a locked second input", block.Grindstone{}, pickaxe, pickaxe.WithLockMode(item.LockInInventory)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := newWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				b, _ := stationBatch(t, tx, cube.Pos{}, tc.b, &stationOwner{}, map[int]item.Stack{
					menu.UIGrindstoneFirst: tc.first, menu.UIGrindstoneSecond: tc.second,
				})
				if err := b.Grind(); err == nil {
					t.Fatal("the grind was not refused")
				}
				if xp, at := orbs(tx); len(b.Changes()) != 0 || len(at) != 0 {
					t.Errorf("the refusal changed %d slots and dropped %d experience", len(b.Changes()), xp)
				}
			})
		})
	}
	t.Run("rollback drops no orbs", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			b, inv := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{mode: world.GameModeSurvival, pos: mgl64.Vec3{0.5, 1, 0.5}}, map[int]item.Stack{
				menu.UIGrindstoneFirst: pickaxe,
			})
			if err := b.Grind(); err != nil {
				t.Fatal(err)
			}
			b.Rollback()
			b.Commit()
			if xp, at := orbs(tx); len(at) != 0 || xp != 0 {
				t.Errorf("rollback spawned %d orbs (%d xp)", len(at), xp)
			}
			if uiSlot(inv, menu.UIGrindstoneFirst).Empty() || !uiSlot(inv, menu.UIResult).Empty() {
				t.Errorf("rollback failed to restore slots")
			}
		})
	})
	t.Run("no menu", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			b := menu.Begin(menu.Opts{Tx: tx, Owner: &stationOwner{}, Name: testName})
			if err := b.Grind(); err == nil {
				t.Fatal("a grind with no menu open was not refused")
			}
		})
	})
}

func TestGrindSumsExperienceFromBothInputs(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		first := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 1))
		second := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithEnchantments(item.NewEnchantment(enchantment.Smite, 5))
		c1, _ := enchantment.Sharpness.Cost(1)
		c2, _ := enchantment.Smite.Cost(5)
		total := c1 + c2
		minXP := (total + 1) / 2

		b, _ := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{}, map[int]item.Stack{
			menu.UIGrindstoneFirst:  first,
			menu.UIGrindstoneSecond: second,
		})
		if err := b.Grind(); err != nil {
			t.Fatal(err)
		}
		b.Commit()
		got, _ := orbs(tx)
		if got < minXP || got > total {
			t.Fatalf("grind XP = %d, want in [%d, %d] (costs %d + %d)", got, minXP, total, c1, c2)
		}
	})
}

func TestGrindPreservesAnvilCostOnSingleUnenchanted(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		worked := item.NewStack(item.Pickaxe{Tier: item.ToolTierIron}, 1).WithAnvilCost(7)
		b, inv := stationBatch(t, tx, cube.Pos{}, block.Grindstone{}, &stationOwner{}, map[int]item.Stack{
			menu.UIGrindstoneFirst: worked,
		})
		if err := b.Grind(); err != nil {
			t.Fatalf("single unenchanted item should match BDS grind behavior: %v", err)
		}
		if got := uiSlot(inv, menu.UIResult).AnvilCost(); got != 7 {
			t.Fatalf("result AnvilCost = %d, want 7 (must not wipe penalty without disenchant/merge)", got)
		}
	})
}
