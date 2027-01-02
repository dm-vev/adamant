package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestShulkerBoxFreshPlacementAndZeroValueTick(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)

		src := NewShulkerBox()
		_ = src.inventory.SetItem(0, item.NewStack(item.Diamond{}, 3))

		p1 := cube.Pos{0, 65, 0}
		p2 := cube.Pos{1, 65, 0}
		tx.SetBlock(p2.Side(cube.FaceDown), Stone{}, nil)
		u := &placementTestUser{tx: tx}
		if !src.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("first shulker placement failed")
		}
		if !src.UseOnBlock(p2.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("second shulker placement failed")
		}
		b1 := tx.Block(p1).(ShulkerBox)
		b2 := tx.Block(p2).(ShulkerBox)
		if b1.inventory == src.inventory || b2.inventory == src.inventory || b1.inventory == b2.inventory {
			t.Fatal("shulker UseOnBlock aliased inventory pointer")
		}
		if b1.progress == src.progress || b1.animationStatus == src.animationStatus {
			t.Fatal("shulker UseOnBlock aliased animation state pointers")
		}
		got, _ := b1.inventory.Item(0)
		if got.Count() != 3 {
			t.Fatalf("placed shulker slot 0 = %#v, want 3 diamonds", got)
		}

		// A zero-value box can tick, open and close.
		var zero ShulkerBox
		zero.ScheduledTick(p1, tx, rand.New(rand.NewPCG(1, 2)))
		zero.open(tx, p1)
		zero.close(tx, p1)
	})
}

func TestBeehivePlacementCopiesOccupants(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)
		saveData := map[string]any{"adamant:state": map[string]any{"ticks_in_hive": int32(10)}}
		orig := Beehive{
			HoneyLevel: 3,
			Occupants: []any{
				map[string]any{
					"ActorIdentifier": "minecraft:bee",
					"TicksLeftToStay": int32(100),
					"SaveData":        saveData,
				},
			},
			FlowerPos: map[string]any{"X": int32(1), "Y": int32(64), "Z": int32(2)},
		}

		copied := orig.withContents()
		copiedOcc := copied.Occupants[0].(map[string]any)
		copiedOcc["TicksLeftToStay"] = int32(1)
		copiedOcc["SaveData"].(map[string]any)["adamant:state"].(map[string]any)["ticks_in_hive"] = int32(99)
		if orig.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(100) {
			t.Fatal("withContents shallow-copied occupant map")
		}
		if orig.Occupants[0].(map[string]any)["SaveData"].(map[string]any)["adamant:state"].(map[string]any)["ticks_in_hive"] != int32(10) {
			t.Fatal("withContents shallow-copied nested SaveData map")
		}

		u := &placementTestUser{tx: tx}
		if !orig.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Beehive placement failed")
		}
		placed := tx.Block(ground.Side(cube.FaceUp)).(Beehive)
		placed.Occupants[0].(map[string]any)["TicksLeftToStay"] = int32(5)
		placed.FlowerPos["X"] = int32(999)
		if orig.Occupants[0].(map[string]any)["TicksLeftToStay"] != int32(100) {
			t.Fatal("UseOnBlock shallow-copied occupant map")
		}
		if orig.FlowerPos["X"] != int32(1) {
			t.Fatal("UseOnBlock shallow-copied FlowerPos map")
		}
	})
}

func TestVaultAndDispensedShulkerBoxHaveIndependentState(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		tx.SetBlock(ground, Stone{}, nil)
		tx.SetBlock(cube.Pos{1, 64, 0}, Stone{}, nil)
		u := &placementTestUser{tx: tx}

		// Vault with populated data must deep-copy data and slices on UseOnBlock.
		srcVault := NewVault()
		srcVault.data.rewarded = []int64{10}
		srcVault.data.toEject = []item.Stack{item.NewStack(item.Diamond{}, 1)}
		srcVault.data.connected = []int64{20}
		if !srcVault.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("Vault placement failed")
		}
		placedVault := tx.Block(cube.Pos{0, 65, 0}).(Vault)
		if placedVault.data == srcVault.data {
			t.Fatal("Vault.UseOnBlock aliased data pointer")
		}
		placedVault.data.rewarded[0] = 99
		placedVault.data.toEject[0] = item.NewStack(item.Stick{}, 1)
		placedVault.data.connected[0] = 88
		if srcVault.data.rewarded[0] != 10 || srcVault.data.connected[0] != 20 {
			t.Fatal("Vault.UseOnBlock shallow-copied rewarded/connected slice")
		}
		if _, ok := srcVault.data.toEject[0].Item().(item.Diamond); !ok {
			t.Fatal("Vault.UseOnBlock shallow-copied toEject slice")
		}

		// Zero-value Vault initializes fresh vaultData on UseOnBlock.
		if !(Vault{}).UseOnBlock(cube.Pos{1, 64, 0}, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("zero Vault placement failed")
		}
		if tx.Block(cube.Pos{1, 65, 0}).(Vault).data == nil {
			t.Fatal("zero Vault.UseOnBlock left data nil")
		}

		// dispenseShulkerBox creates a fresh ShulkerBox without aliasing pointers.
		dispPos := cube.Pos{5, 65, 0}
		front := cube.Pos{6, 65, 0}
		tx.SetBlock(front.Side(cube.FaceDown), Stone{}, nil)
		srcBox := NewShulkerBox()
		srcBox.Type = CyanShulkerBox()
		srcBox.CustomName = "Stash"
		_ = srcBox.inventory.SetItem(2, item.NewStack(item.Emerald{}, 4))
		res := dispenseShulkerBox(dispenseSource{
			tx:    tx,
			pos:   dispPos,
			d:     Dispenser{Facing: cube.FaceEast},
			stack: item.NewStack(srcBox, 1),
		})
		if res.unchanged {
			t.Fatal("dispenseShulkerBox failed to place shulker box")
		}
		placedBox, ok := tx.Block(front).(ShulkerBox)
		if !ok {
			t.Fatalf("dispenseShulkerBox placed %T, want ShulkerBox", tx.Block(front))
		}
		if placedBox.inventory == srcBox.inventory || placedBox.progress == srcBox.progress || placedBox.animationStatus == srcBox.animationStatus {
			t.Fatal("dispenseShulkerBox aliased shulker box pointers")
		}
		if placedBox.Type != srcBox.Type || placedBox.CustomName != "Stash" || placedBox.Facing != cube.FaceUp {
			t.Fatalf("placed shulker metadata = (%v, %q, %v), want (%v, %q, %v)", placedBox.Type, placedBox.CustomName, placedBox.Facing, srcBox.Type, "Stash", cube.FaceUp)
		}
		got, _ := placedBox.inventory.Item(2)
		if got.Count() != 4 {
			t.Fatalf("placed shulker slot 2 = %#v, want 4 emeralds", got)
		}
	})
}
