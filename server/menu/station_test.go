package menu_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// stationOwner is the player of the batches of the tests of the enchanting
// table, the anvil, the grindstone and the smithing table: a game mode,
// levels and an enchantment seed, and a position with the eyes of a player.
type stationOwner struct {
	mode   world.GameMode
	level  int
	seed   int64
	resets int
	pos    mgl64.Vec3
}

func (o *stationOwner) Close() error                   { return nil }
func (o *stationOwner) H() *world.EntityHandle         { return nil }
func (o *stationOwner) Position() mgl64.Vec3           { return o.pos }
func (o *stationOwner) Rotation() cube.Rotation        { return cube.Rotation{} }
func (o *stationOwner) EyeHeight() float64             { return 1.62 }
func (o *stationOwner) Name() string                   { return "station" }
func (o *stationOwner) GameMode() world.GameMode       { return o.mode }
func (o *stationOwner) ExperienceLevel() int           { return o.level }
func (o *stationOwner) SetExperienceLevel(level int)   { o.level = level }
func (o *stationOwner) EnchantmentSeed() int64         { return o.seed }
func (o *stationOwner) ResetEnchantmentSeed()          { o.resets++; o.seed++ }
func (o *stationOwner) Drop(item.Stack) int            { return 0 }
func (o *stationOwner) UnlockedRecipeIDs() []string    { return nil }
func (o *stationOwner) Message(...any)                 {}
func (o *stationOwner) CloseMenu(clientRequested bool) {}

// stationBatch places b at pos, opens its menu and begins a batch of o
// over fresh inventories, whose UI slots are set to the stacks of ui.
func stationBatch(t *testing.T, tx *world.Tx, pos cube.Pos, b world.Block, o *stationOwner, ui map[int]item.Stack) (*menu.Tx, menu.Inventories) {
	t.Helper()
	tx.SetBlock(pos, b, nil)
	m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
	inv := menu.Inventories{
		Main:       inventory.New(36, nil),
		OffHand:    inventory.New(1, nil),
		EnderChest: inventory.New(27, nil),
		UI:         inventory.New(54, nil),
		Armour:     inventory.NewArmour(nil),
	}
	for slot, s := range ui {
		if err := inv.UI.SetItem(slot, s); err != nil {
			t.Fatal(err)
		}
	}
	return menu.Begin(menu.Opts{Tx: tx, Owner: o, Inv: inv, Menu: m, Name: testName}), inv
}

// uiSlot returns what a UI slot of inv holds.
func uiSlot(inv menu.Inventories, slot int) item.Stack {
	s, _ := inv.UI.Item(slot)
	return s
}

// names returns the names of the changes of a batch, in order.
func names(b *menu.Tx) []menu.Name {
	var n []menu.Name
	for _, c := range b.Changes() {
		n = append(n, c.Ref.Name)
	}
	return n
}

// roleName is the name testName gives a UI slot for a role.
func roleName(r menu.Role, slot int) menu.Name {
	return testName(menu.Slot{Index: slot}, r)
}

func TestEnchantAndBeaconRespectLocks(t *testing.T) {
	t.Run("enchant locked input and lapis", func(t *testing.T) {
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		lapis := item.NewStack(item.LapisLazuli{}, 3)
		for _, tc := range []struct {
			name         string
			input, lapis item.Stack
		}{
			{"locked input", sword.WithLockMode(item.LockInSlot), lapis},
			{"locked lapis", sword, lapis.WithLockMode(item.LockInInventory)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w, _ := newWorld(t)
				<-w.Exec(func(tx *world.Tx) {
					o := &stationOwner{mode: world.GameModeSurvival, level: 30, seed: 42}
					b, _ := stationBatch(t, tx, cube.Pos{}, block.EnchantingTable{}, o, map[int]item.Stack{
						menu.UIEnchantingInput: tc.input,
						menu.UIEnchantingLapis: tc.lapis,
					})
					if err := b.Enchant(0); err == nil {
						t.Fatalf("expected %s to be rejected", tc.name)
					}
					if len(b.Changes()) != 0 || o.level != 30 {
						t.Fatalf("refused enchant mutated state: level=%d changes=%d", o.level, len(b.Changes()))
					}
				})
			})
		}
	})

	t.Run("beacon locked payment", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			pos := cube.Pos{0, 64, 0}
			beaconOfLevel(tx, pos, 1)
			m := menu.OpenBlock(tx, pos, &fakeViewer{}, nil)
			b, inv := testBatch(tx, m, nil)
			_ = inv.UI.SetItem(menu.UIBeaconPayment, item.NewStack(item.IronIngot{}, 1).WithLockMode(item.LockInSlot))
			if err := b.PayBeacon(effect.Speed, nil); err == nil {
				t.Fatal("expected locked beacon payment to be rejected")
			}
			if len(b.Changes()) != 0 {
				t.Fatalf("refused beacon payment mutated %d slots", len(b.Changes()))
			}
		})
	})
}
