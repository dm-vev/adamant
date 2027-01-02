package entity

import (
	"slices"
	"testing"
	"unsafe"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestGolemDeunionStateSizes(t *testing.T) {
	// Measured with unsafe.Sizeof(golemState{}) at 45a5debf on linux/amd64.
	const legacyBytes = 2784
	for name, size := range map[string]uintptr{
		"ironGolemState": unsafe.Sizeof(ironGolemState{}),
		"snowGolemState": unsafe.Sizeof(snowGolemState{}),
	} {
		if size >= legacyBytes {
			t.Errorf("%s occupies %d bytes, want less than %d", name, size, legacyBytes)
		}
	}
}

// Decode the saved bytes into fresh data so retained tags cannot hide missing writes.
func roundTripGolemPiglinNBT(t *testing.T, typ world.EntityType, before *world.EntityData) (world.Entity, map[string]any) {
	t.Helper()
	raw, err := nbt.MarshalEncoding(typ.EncodeNBT(before), nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := nbt.UnmarshalEncoding(raw, &saved, nbt.LittleEndian); err != nil {
		t.Fatal(err)
	}
	var after world.EntityData
	typ.DecodeNBT(saved, &after)
	return typ.Open(nil, nil, &after), saved
}

func TestIronGolemNBTRoundTrip(t *testing.T) {
	target := uuid.MustParse("01234567-89ab-4cde-8123-456789abcdef")
	// Crack levels follow health. The flower offer only lasts until the mob unloads.
	for _, health := range []float64{100, 74.5, 49.5, 24.5} {
		var data world.EntityData
		g := entityIronGolemType.Open(nil, nil, &data).(*ironGolem)
		g.SetPlayerCreated(true)
		g.b().health.AddHealth(health - g.MaxHealth())
		g.b().angerTarget, g.b().angerTicks = target, 347
		g.b().offerFlowerTick = 400
		if !g.OfferFlower() {
			t.Fatal("active flower offer was not visible before saving")
		}

		mob, saved := roundTripGolemPiglinNBT(t, entityIronGolemType, &data)
		got := mob.(*ironGolem)
		if got.Health() != health || got.MaxHealth() != 100 || saved["Health"] != float32(health) {
			t.Errorf("saved health %v, restored %g/%g, want %g/100", saved["Health"], got.Health(), got.MaxHealth(), health)
		}
		if !got.PlayerCreated() || saved["PlayerCreated"] != byte(1) {
			t.Errorf("saved PlayerCreated = %v, restored = %t", saved["PlayerCreated"], got.PlayerCreated())
		}
		if got.b().angerTarget != target || got.b().angerTicks != 347 || saved["IsAngry"] != byte(1) {
			t.Errorf("restored target %v, anger ticks %d, saved IsAngry = %v", got.b().angerTarget, got.b().angerTicks, saved["IsAngry"])
		}
		if got.OfferFlower() {
			t.Error("transient flower offer survived reload")
		}
	}
}

func TestSnowGolemNBTRoundTrip(t *testing.T) {
	var data world.EntityData
	g := entitySnowGolemType.Open(nil, nil, &data).(*snowGolem)
	if !g.HasPumpkin() {
		t.Fatal("new snow golem has no pumpkin")
	}
	for _, pumpkin := range []bool{true, false} {
		g.SetPumpkin(pumpkin)
		mob, saved := roundTripGolemPiglinNBT(t, entitySnowGolemType, &data)
		got := mob.(*snowGolem)
		if got.HasPumpkin() != pumpkin || saved["Pumpkin"] != boolByte(pumpkin) || readNativeMobExtraState(saved)["Pumpkin"] != boolByte(pumpkin) {
			t.Errorf("saved Pumpkin = %v, restored = %t, want %t", saved["Pumpkin"], got.HasPumpkin(), pumpkin)
		}
	}
}

func TestPiglinBarterNBTRoundTrip(t *testing.T) {
	ingot := item.NewStack(item.GoldIngot{}, 1)
	inventory := []item.Stack{item.NewStack(item.GoldNugget{}, 7), item.NewStack(item.EnderPearl{}, 3)}
	for _, tc := range []struct {
		name                     string
		baby, cannotHunt, immune bool
	}{
		{"Baby", true, false, false},
		{"CannotHunt", false, true, false},
		{"Immune", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data world.EntityData
			piglinConfig{
				baby: tc.baby, cannotHunt: tc.cannotHunt, immune: tc.immune,
				off: ingot, inventory: inventory,
			}.Apply(&data)
			mob, saved := roundTripGolemPiglinNBT(t, piglinType{}, &data)
			p := mob.(*Piglin)
			s := p.p()
			state := readNativeMobExtraState(saved)
			for key, want := range map[string]bool{
				"IsBaby": tc.baby, "CannotHunt": tc.cannotHunt, "IsImmuneToZombification": tc.immune,
			} {
				if state[key] != boolByte(want) {
					t.Errorf("saved %s = %v, want %t", key, state[key], want)
				}
			}
			if s.baby != tc.baby || s.cannotHunt != tc.cannotHunt || s.immune != tc.immune {
				t.Errorf("restored baby=%t cannotHunt=%t immune=%t", s.baby, s.cannotHunt, s.immune)
			}
			if !s.off.Equal(ingot) || !p.Admiring() {
				t.Errorf("restored offhand %v, admiring=%t, want one admired gold ingot", s.off, p.Admiring())
			}
			for i, got := range s.inventory {
				var want item.Stack
				if i < len(inventory) {
					want = inventory[i]
				}
				if !got.Equal(want) {
					t.Errorf("inventory slot %d = %v, want %v", i, got, want)
				}
			}
		})
	}
}

func TestGolemConstructionOrientations(t *testing.T) {
	// Build each pattern from adjacent faces independently of the matcher's
	// cross product. Placing the carved pumpkin last invokes the registry hook.
	base := cube.Pos{8, 70, 8}
	check := func(t *testing.T, up cube.Face, material world.Block, arms ...cube.Face) {
		t.Helper()
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		mustDo(t, w, func(tx *world.Tx) {
			centre := base.Side(up)
			head := centre.Side(up)
			body := []cube.Pos{base, centre}
			for _, arm := range arms {
				body = append(body, centre.Side(arm))
			}
			for _, pos := range body {
				tx.SetBlock(pos, material, nil)
			}
			tx.SetBlock(head, block.Pumpkin{Carved: true, Facing: cube.North}, nil)
			for _, pos := range append(body, head) {
				if _, ok := tx.Block(pos).(block.Air); !ok {
					t.Errorf("pattern block at %v was not consumed", pos)
				}
			}
			spawned := slices.Collect(tx.Entities())
			if len(spawned) != 1 {
				t.Errorf("spawned %d entities, want one golem", len(spawned))
				return
			}
			e := spawned[0]
			if want := (mgl64.Vec3{8.5, 70.05, 8.5}); e.Position() != want {
				t.Errorf("spawn position %v, want %v", e.Position(), want)
			}
			switch material.(type) {
			case block.Iron:
				if g, ok := e.(*ironGolem); !ok || !g.PlayerCreated() {
					t.Errorf("iron pattern spawned %T, want a player-created iron golem", e)
				}
			case block.Snow:
				if g, ok := e.(*snowGolem); !ok || !g.HasPumpkin() {
					t.Errorf("snow pattern spawned %T, want a snow golem with a pumpkin", e)
				}
			}
		})
	}
	for _, up := range cube.Faces() {
		t.Run("Snow/"+up.String(), func(t *testing.T) {
			check(t, up, block.Snow{})
		})
		for _, right := range cube.Faces() {
			if right.Axis() == up.Axis() {
				continue
			}
			t.Run("Iron/"+up.String()+"/"+right.String(), func(t *testing.T) {
				check(t, up, block.Iron{}, right, right.Opposite())
			})
		}
	}
}

func BenchmarkGolemSpawn(b *testing.B) {
	b.Run("IronGolem", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			NewIronGolem(world.EntitySpawnOpts{})
		}
	})
	b.Run("SnowGolem", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			NewSnowGolem(world.EntitySpawnOpts{})
		}
	})
}

func BenchmarkPiglinSpawn(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		NewPiglin(world.EntitySpawnOpts{})
	}
}
