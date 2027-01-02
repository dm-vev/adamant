package entity

import (
	"testing"
	"unsafe"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestNetherBossDeunionStateSizes(t *testing.T) {
	// Legacy unsafe.Sizeof measurements on linux/amd64.
	const elementalBytes, beastBytes = 2936, 2856
	for _, tc := range []struct {
		name         string
		size, legacy uintptr
	}{
		{"ghastState", unsafe.Sizeof(ghastState{}), elementalBytes},
		{"blazeState", unsafe.Sizeof(blazeState{}), elementalBytes},
		{"magmaCubeState", unsafe.Sizeof(magmaCubeState{}), elementalBytes},
		{"hoglinState", unsafe.Sizeof(hoglinState{}), beastBytes},
		{"zoglinState", unsafe.Sizeof(zoglinState{}), beastBytes},
	} {
		if tc.size >= tc.legacy {
			t.Errorf("%s is %d bytes, want strictly less than %d", tc.name, tc.size, tc.legacy)
		}
	}
}

func TestNetherBossDeunionNBTRoundTrip(t *testing.T) {
	roundTrip := func(t *testing.T, typ world.EntityType, n map[string]any) (Living, map[string]any) {
		t.Helper()
		const health = 6.5
		n["Attributes"] = []any{map[string]any{"Name": "minecraft:health", "Current": float32(health)}}
		// Decode into fresh data so retained input tags cannot mask a missing write.
		var initial, restored world.EntityData
		typ.DecodeNBT(n, &initial)
		saved := typ.EncodeNBT(&initial)
		typ.DecodeNBT(saved, &restored)
		mob := typ.Open(nil, nil, &restored).(Living)
		if got := mob.Health(); got != health {
			t.Errorf("restored health = %g, want %g", got, health)
		}
		return mob, saved
	}

	t.Run("Ghast", func(t *testing.T) {
		mob, saved := roundTrip(t, entityGhastType, map[string]any{"ExplosionPower": int32(4)})
		power := mob.(*ghast).state().explosionPower
		if power != 4 || saved["ExplosionPower"] != int32(4) || readNativeMobExtraState(saved)["Charge"] != int32(4) {
			t.Fatalf("restored power = %d, saved ExplosionPower = %v, state = %v", power, saved["ExplosionPower"], saved["adamant:state"])
		}
	})
	t.Run("Blaze", func(t *testing.T) {
		mob, saved := roundTrip(t, entityBlazeType, map[string]any{
			"adamant:state": map[string]any{"Size": int32(2), "Charge": int32(3), "JumpDelay": int32(4)},
		})
		extra := readNativeMobExtraState(saved)
		if extra["Size"] != int32(2) || extra["Charge"] != int32(3) || extra["JumpDelay"] != int32(4) {
			t.Errorf("legacy blaze tags changed to %v", extra)
		}
		if mob.MaxHealth() != 20 || mob.Speed() != .23 {
			t.Errorf("restored blaze max health and speed = %g, %g", mob.MaxHealth(), mob.Speed())
		}
	})
	t.Run("MagmaCube", func(t *testing.T) {
		mob, saved := roundTrip(t, entityMagmaCubeType, map[string]any{
			"Size": byte(3), "adamant:state": map[string]any{"JumpDelay": int32(27)},
		})
		m := mob.(*MagmaCube)
		if m.Size() != 4 || m.MaxHealth() != 16 || saved["Size"] != byte(3) || m.state().cubeAI.move.jumpDelay != 27 {
			t.Errorf("restored size = %d, max health = %g, native size = %v, jump delay = %d", m.Size(), m.MaxHealth(), saved["Size"], m.state().cubeAI.move.jumpDelay)
		}
	})
	t.Run("Hoglin", func(t *testing.T) {
		mob, saved := roundTrip(t, hoglinType, map[string]any{
			"IsImmuneToZombification": byte(1), "TimeInOverworld": int32(197),
			"adamant:state": map[string]any{"Age": int32(-63), "CannotBeHunted": byte(1), "ForcedAge": int32(18)},
		})
		s := mob.(*hoglin).beast()
		if !s.immune || s.conversion != 197 || saved["IsImmuneToZombification"] != byte(1) || saved["TimeInOverworld"] != int32(197) {
			t.Errorf("restored immunity = %t, conversion ticks = %d", s.immune, s.conversion)
		}
		if s.age != -63 || !s.cannotBeHunted || s.breeding.forcedAge != 18 {
			t.Errorf("restored age = %d, cannot be hunted = %t, forced age = %d", s.age, s.cannotBeHunted, s.breeding.forcedAge)
		}
	})
	t.Run("Zoglin", func(t *testing.T) {
		mob, saved := roundTrip(t, zoglinType, map[string]any{"IsBaby": byte(1)})
		if age := mob.(*zoglin).Age(); age != -24000 || saved["IsBaby"] != byte(1) {
			t.Errorf("restored age = %d, saved IsBaby = %v", age, saved["IsBaby"])
		}
		if _, ok := saved["TimeInOverworld"]; ok {
			t.Error("zoglin saved hoglin conversion ticks")
		}
	})
	t.Run("Phantom", func(t *testing.T) {
		mob, _ := roundTrip(t, entityPhantomType, map[string]any{
			"Size": int32(5), "Attack": int32(11), "Target": int64(1 << 40),
			"AnchorX": 1.25, "AnchorY": 72.5, "AnchorZ": -4.75,
			"adamant:state": map[string]any{"NoAI": byte(1)},
		})
		s := mob.(*phantom).state()
		if s.size != 5 || s.attack != 11 || s.target != 1<<40 {
			t.Errorf("restored size = %d, attack = %d, target = %d", s.size, s.attack, s.target)
		}
		if !s.anchorSet || s.anchor != (mgl64.Vec3{1.25, 72.5, -4.75}) {
			t.Errorf("restored anchor = %v, set = %t", s.anchor, s.anchorSet)
		}
	})
	t.Run("Wither", func(t *testing.T) {
		mob, saved := roundTrip(t, entityWitherType, map[string]any{
			"Invul": int32(145), "Charge": int32(8),
			"adamant:state": map[string]any{"NoAI": byte(1)},
		})
		s := mob.(*wither).state()
		if s.invulnerable != 145 || s.charge != 8 || readNativeMobExtraState(saved)["Invulnerability"] != int32(145) {
			t.Errorf("restored invulnerability = %d, charge = %d, saved state = %v", s.invulnerable, s.charge, saved["adamant:state"])
		}
	})
}

func TestNetherBossDeunionPartialState(t *testing.T) {
	var d world.EntityData
	entityWitherType.DecodeNBT(map[string]any{
		"Invul": int32(90), "Charge": int32(12), "Death": int32(15),
		"adamant:state": map[string]any{"Charge": int32(0)},
	}, &d)
	if s := d.Data.(*witherState); s.invulnerable != 90 || s.charge != 0 || s.death != 15 || !s.dead {
		t.Errorf("partial wither state gave invulnerability %d, charge %d, death %d, dead %t", s.invulnerable, s.charge, s.death, s.dead)
	}
	entityWitherType.DecodeNBT(map[string]any{
		"Invul": int32(90), "Charge": int32(12), "Death": int32(15),
		"adamant:state": map[string]any{"Invulnerability": int32(0), "Death": int32(0)},
	}, &d)
	if s := d.Data.(*witherState); s.invulnerable != 0 || s.charge != 12 || s.death != 0 || s.dead {
		t.Errorf("explicit wither zeros gave invulnerability %d, charge %d, death %d, dead %t", s.invulnerable, s.charge, s.death, s.dead)
	}
	entityPhantomType.DecodeNBT(map[string]any{
		"Size": int32(4), "Attack": int32(6), "Target": int64(10),
		"adamant:state": map[string]any{"Size": int32(0), "Target": int64(0)},
	}, &d)
	if s := d.Data.(*phantomState); s.size != 0 || s.attack != 6 || s.target != 0 {
		t.Errorf("partial phantom state gave size %d, attack %d, target %d", s.size, s.attack, s.target)
	}
}

func TestNetherBossDeunionWitherPattern(t *testing.T) {
	// Build the T directly from its up and right faces, independently of
	// the matcher's forward direction and cross product.
	head := cube.Pos{8, 70, 8}
	check := func(t *testing.T, up, right cube.Face, difficulty world.Difficulty, missingSkull bool) {
		t.Helper()
		w := world.Config{Synchronous: true}.New()
		t.Cleanup(func() { _ = w.Close() })
		w.SetDifficulty(difficulty)
		mustDo(t, w, func(tx *world.Tx) {
			centre := head.Side(up.Opposite())
			base := centre.Side(up.Opposite())
			left := right.Opposite()
			skull := block.Skull{Type: block.WitherSkeletonSkull()}
			pattern := map[cube.Pos]world.Block{
				base: block.SoulSand{}, centre: block.SoulSoil{},
				centre.Side(left): block.SoulSand{}, centre.Side(right): block.SoulSoil{},
				head: skull, head.Side(left): skull, head.Side(right): skull,
			}
			if missingSkull {
				delete(pattern, head.Side(right))
			}
			for pos, b := range pattern {
				tx.SetBlock(pos, b, nil)
			}
			wantSpawn := difficulty != world.DifficultyPeaceful && !missingSkull
			if got := trySpawnWitherPattern(tx, head); got != wantSpawn {
				t.Errorf("trySpawnWitherPattern = %t, want %t", got, wantSpawn)
			}
			for pos, want := range pattern {
				if wantSpawn {
					want = block.Air{}
				}
				if got := tx.Block(pos); got != want {
					t.Errorf("block at %v = %#v, want %#v", pos, got, want)
				}
			}
			count := 0
			for e := range tx.Entities() {
				wi, ok := e.(*wither)
				if !ok {
					t.Errorf("unexpected entity %T", e)
					continue
				}
				count++
				wantPos := base.Vec3().Add(mgl64.Vec3{.5, .55, .5})
				wantYaw := 0.0
				if right.Axis() == cube.X {
					wantYaw = 90
				}
				if wi.Position() != wantPos || wi.Rotation() != (cube.Rotation{wantYaw, 0}) {
					t.Errorf("wither at %v facing %v, want %v with yaw %g", wi.Position(), wi.Rotation(), wantPos, wantYaw)
				}
				if wi.Health() != 100 || wi.InvulnerableTicks() != 220 {
					t.Errorf("wither health = %g, invulnerable ticks = %d, want 100 and 220", wi.Health(), wi.InvulnerableTicks())
				}
			}
			if (wantSpawn && count != 1) || (!wantSpawn && count != 0) {
				t.Errorf("spawned %d withers, wantSpawn = %t", count, wantSpawn)
			}
		})
	}

	orientations := 0
	for _, up := range cube.Faces() {
		for _, right := range cube.Faces() {
			if right.Axis() == up.Axis() {
				continue
			}
			orientations++
			t.Run("up_"+up.String()+"_right_"+right.String(), func(t *testing.T) {
				check(t, up, right, world.DifficultyNormal, false)
			})
		}
	}
	if orientations != 24 {
		t.Errorf("tested %d orientations, want 24", orientations)
	}
	t.Run("Peaceful", func(t *testing.T) {
		check(t, cube.FaceUp, cube.FaceEast, world.DifficultyPeaceful, false)
	})
	t.Run("MissingSkull", func(t *testing.T) {
		check(t, cube.FaceUp, cube.FaceEast, world.DifficultyNormal, true)
	})
}

func BenchmarkNetherBossDeunionSpawn(b *testing.B) {
	for _, tc := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Ghast", NewGhast},
		{"Blaze", NewBlaze},
		{"MagmaCube", NewMagmaCube},
		{"Hoglin", NewHoglin},
		{"Zoglin", NewZoglin},
	} {
		b.Run(tc.name, func(b *testing.B) {
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 64, 8.5}}
			b.ReportAllocs()
			for b.Loop() {
				tc.spawn(opts)
			}
		})
	}
}
