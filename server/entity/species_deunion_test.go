package entity

import (
	"maps"
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

var speciesSpawns = []struct {
	name  string
	size  uintptr
	spawn func(world.EntitySpawnOpts) *world.EntityHandle
}{
	{"Spider", unsafe.Sizeof(spiderState{}), NewSpider},
	{"CaveSpider", unsafe.Sizeof(caveSpiderState{}), NewCaveSpider},
	{"Creeper", unsafe.Sizeof(creeperState{}), NewCreeper},
	{"Enderman", unsafe.Sizeof(endermanState{}), NewEnderman},
	{"Silverfish", unsafe.Sizeof(silverfishState{}), NewSilverfish},
	{"Endermite", unsafe.Sizeof(endermiteState{}), NewEndermite},
	{"Slime", unsafe.Sizeof(slimeState{}), NewSlime},
}

func TestSpeciesDeunionSizes(t *testing.T) {
	// unsafe.Sizeof(speciesState{}) at b9121aad on linux/amd64.
	const legacySize = 3000
	for _, species := range speciesSpawns {
		if species.size >= legacySize {
			t.Errorf("%s state occupies %d bytes, want less than %d", species.name, species.size, legacySize)
		}
	}
}

func BenchmarkSpeciesSpawn(b *testing.B) {
	for _, species := range speciesSpawns {
		b.Run(species.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				species.spawn(world.EntitySpawnOpts{})
			}
			b.ReportMetric(float64(species.size), "state-B")
		})
	}
}

func TestSpeciesDeunionNBT(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for _, species := range speciesSpawns {
		t.Run(species.name, func(t *testing.T) {
			h := species.spawn(world.EntitySpawnOpts{})
			mob := h.WorldlessEntity(nil).(interface{ Behaviour() Behaviour })
			src := &world.EntityData{Data: mob.Behaviour()}
			base := src.Data.(interface{ common() *monsterState }).common()
			base.health.AddHealth(-2.5)
			base.effects.restore(effect.NewAmbient(effect.Speed, 2, 15*time.Second).WithoutParticles())
			switch s := src.Data.(type) {
			case *spiderState:
				s.climbing = true
			case *caveSpiderState:
				s.climbing = true
			case *creeperState:
				s.charged, s.ignited, s.fuse, s.swell = true, true, 47, 9
			case *endermanState:
				s.carried = block.Pumpkin{Facing: cube.East}
				s.angerTicks, s.creepy = 123, true
				s.angerTarget = uuid.MustParse("12345678-9abc-4def-8123-456789abcdef")
			}
			checkSpeciesRoundTrip(t, h.Type(), src)
		})
	}
}

func checkSpeciesRoundTrip(t *testing.T, typ world.EntityType, src *world.EntityData) {
	t.Helper()
	// Match World.EntityNBT and entityFromNBT. Effects are saved by
	// the shared codec after the species has saved its own state.
	encode := func(d *world.EntityData) map[string]any {
		n := typ.EncodeNBT(d)
		maps.Copy(n, encodeSharedNBT(d))
		return n
	}
	saved := encode(src)
	if typ == entitySlimeType && saved["Size"] != byte(1) {
		t.Fatalf("Size = %v (%T), want byte(1) for a size-2 slime", saved["Size"], saved["Size"])
	}
	if typ == entityCreeperType && (saved["powered"] != byte(1) || saved["ignited"] != byte(1) || saved["Fuse"] != int32(47)) {
		t.Fatalf("creeper powered=%v ignited=%v Fuse=%v", saved["powered"], saved["ignited"], saved["Fuse"])
	}
	check := func(t *testing.T, n map[string]any) {
		var dst world.EntityData
		typ.DecodeNBT(n, &dst)
		decodeSharedNBT(&dst, n)
		checkSpeciesState(t, src, &dst)
		again := encode(&dst)
		if len(again) != len(saved) {
			t.Errorf("re-encoded %d tags, want %d", len(again), len(saved))
		}
		for k, want := range saved {
			if !reflect.DeepEqual(again[k], want) {
				t.Errorf("re-encoded %s = %v, want %v", k, again[k], want)
			}
		}
	}
	t.Run("map", func(t *testing.T) { check(t, saved) })
	t.Run("little-endian", func(t *testing.T) { check(t, speciesWireNBT(t, saved)) })
}

func checkSpeciesState(t *testing.T, src, dst *world.EntityData) {
	t.Helper()
	type monster interface{ common() *monsterState }
	want, got := src.Data.(monster).common(), dst.Data.(monster).common()
	if got.health.Health() != want.health.Health() || got.health.MaxHealth() != want.health.MaxHealth() {
		t.Errorf("health = %v/%v, want %v/%v", got.health.Health(), got.health.MaxHealth(), want.health.Health(), want.health.MaxHealth())
	}
	if effects := got.effects.Effects(); !reflect.DeepEqual(effects, want.effects.Effects()) {
		t.Errorf("effects = %v, want %v", effects, want.effects.Effects())
	}
	switch s := dst.Data.(type) {
	case *spiderState:
		if !s.climbing {
			t.Error("spider lost climbing")
		}
	case *caveSpiderState:
		if !s.climbing {
			t.Error("cave spider lost climbing")
		}
	case *creeperState:
		if !s.charged || !s.ignited || s.fuse != 47 || s.swell != 9 {
			t.Errorf("creeper charged=%t ignited=%t fuse=%d swell=%d", s.charged, s.ignited, s.fuse, s.swell)
		}
	case *endermanState:
		before := src.Data.(*endermanState)
		if s.carried != before.carried || s.angerTicks != before.angerTicks || s.angerTarget != before.angerTarget || !s.creepy {
			t.Errorf("enderman carried=%v angerTicks=%d angerTarget=%v angry=%t", s.carried, s.angerTicks, s.angerTarget, s.creepy)
		}
	case *slimeState:
		if s.size != src.Data.(*slimeState).size {
			t.Errorf("slime size = %d, want %d", s.size, src.Data.(*slimeState).size)
		}
	}
}

func speciesWireNBT(t *testing.T, n map[string]any) map[string]any {
	t.Helper()
	raw, err := nbt.MarshalEncoding(n, nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := nbt.UnmarshalEncoding(raw, &decoded, nbt.LittleEndian); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestSpeciesDeunionSlimeSizeTags(t *testing.T) {
	for _, tc := range []struct {
		tag  any
		want int
	}{
		{byte(0), 1}, {byte(1), 2}, {byte(126), 127}, {byte(255), 127},
		{int32(-1), 1}, {int32(3), 4}, {int32(126), 127}, {int32(1<<31 - 1), 127},
	} {
		var d world.EntityData
		entitySlimeType.DecodeNBT(speciesWireNBT(t, map[string]any{"Size": tc.tag}), &d)
		if got := d.Data.(*slimeState).size; got != tc.want {
			t.Errorf("Size %T(%v) decoded to %d, want %d", tc.tag, tc.tag, got, tc.want)
		}
	}
}

func TestSpeciesDeunionExtraFlags(t *testing.T) {
	for _, flag := range []any{true, byte(1), int32(1)} {
		n := map[string]any{"adamant:state": map[string]any{
			"Charged": flag, "Ignited": flag, "Climbing": flag, "AttackCooldown": int32(7),
		}}
		if _, direct := flag.(bool); !direct {
			n = speciesWireNBT(t, n)
		}
		var d world.EntityData
		entityCreeperType.DecodeNBT(n, &d)
		if s := d.Data.(*creeperState); !s.charged || !s.ignited {
			t.Errorf("%T flags decoded to charged=%t ignited=%t", flag, s.charged, s.ignited)
		}
		entitySpiderType.DecodeNBT(n, &d)
		if !d.Data.(*spiderState).climbing {
			t.Errorf("lost %T Climbing flag", flag)
		}
		// Inactive fields must survive on species without matching live fields.
		entitySilverfishType.DecodeNBT(n, &d)
		extra := readNativeMobExtraState(entitySilverfishType.EncodeNBT(&d))
		if extra["Charged"] != true || extra["Ignited"] != true || extra["Climbing"] != true || extra["AttackCooldown"] != int32(7) {
			t.Errorf("lost %T extra state: %v", flag, extra)
		}
	}
}

func TestSpeciesDeunionCreeperPartialState(t *testing.T) {
	// An explicit false overrides its native flag. Absent fields retain
	// their native values even when another extra field is present.
	n := map[string]any{
		"powered": byte(1), "ignited": byte(1), "Fuse": int32(42), "Swell": int32(5),
		"adamant:state": map[string]any{"Charged": false},
	}
	for _, input := range []map[string]any{n, speciesWireNBT(t, n)} {
		var d world.EntityData
		entityCreeperType.DecodeNBT(input, &d)
		if s := d.Data.(*creeperState); s.charged || !s.ignited || s.fuse != 42 || s.swell != 5 {
			t.Errorf("creeper charged=%t ignited=%t fuse=%d swell=%d", s.charged, s.ignited, s.fuse, s.swell)
		}
	}
}

func TestSpeciesDeunionDeath(t *testing.T) {
	inWorld := func(t *testing.T, f func(tx *world.Tx)) {
		t.Helper()
		w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		mustDo(t, w, f)
	}

	t.Run("SlimeSplit", func(t *testing.T) {
		inWorld(t, func(tx *world.Tx) {
			parent := tx.AddEntity(NewSlimeWithSize(world.EntitySpawnOpts{Position: mgl64.Vec3{8, 65, 8}}, 4)).(*Slime)
			if parent.Size() != 4 || parent.Health() != 16 {
				t.Errorf("parent size=%d health=%v, want 4 and 16", parent.Size(), parent.Health())
			}
			parent.Hurt(100, VoidDamageSource{})
			if !parent.Dead() || !parent.H().Closed() {
				t.Error("lethal damage did not remove the parent slime")
			}
			children := 0
			wantBox := cube.Box(-.51, 0, -.51, .51, 1.02, .51)
			for e := range tx.Entities() {
				if _, ok := e.(Living); !ok {
					continue
				}
				child, ok := e.(*Slime)
				if !ok || child.SpeciesType() != entitySlimeType || e.H().Type() != entitySlimeType {
					t.Errorf("split produced %T with type %v, want Slime", e, e.H().Type())
					continue
				}
				children++
				if child.Size() != 2 || child.CubeSize() != 2 || child.Health() != 4 || child.MaxHealth() != 4 {
					t.Errorf("child size=%d cube size=%d health=%v/%v, want 2, 2 and 4/4", child.Size(), child.CubeSize(), child.Health(), child.MaxHealth())
				}
				if box := e.H().Type().BBox(child); box != wantBox {
					t.Errorf("child hitbox = %v, want %v", box, wantBox)
				}
			}
			if children < 2 || children > 4 {
				t.Errorf("size-4 slime produced %d children, want 2 to 4", children)
			}
		})
	})

	// The registered Creeper implements chargedSkullDropper. As before the
	// split, a fuse explosion uses only the living body as its source.
	for _, tc := range []struct {
		name          string
		charged, fuse bool
		wantHeads     int
	}{
		{"CreeperChargedSource", true, false, 1},
		{"CreeperUnchargedSource", false, false, 0},
		{"CreeperChargedFuse", true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inWorld(t, func(tx *world.Tx) {
				spawn := func(x float64) *creeper {
					return tx.AddEntity(NewCreeper(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 65, 8}})).(*creeper)
				}
				source, left, right := spawn(8), spawn(7), spawn(9)
				if tc.charged {
					source.Hurt(1, LightningDamageSource{})
				}
				s := source.s()
				if source.Powered() != tc.charged || s.droppedSkull {
					t.Errorf("before explosion powered=%t droppedSkull=%t", source.Powered(), s.droppedSkull)
				}
				if tc.fuse {
					s.ignited, s.swell = true, s.fuse-1
					source.Tick(tx, 1)
					if !source.Dead() {
						t.Error("creeper survived its fuse explosion")
					}
				} else {
					block.ExplosionConfig{NoBlockDamage: true}.Explode(tx, world.NewEntityExplosionSource(source, 6))
				}
				if !left.Dead() || !right.Dead() {
					t.Error("blast did not kill both eligible victims")
				}
				heads := droppedItems(tx)["minecraft:creeper_head"]
				if heads != tc.wantHeads || s.droppedSkull != (tc.wantHeads == 1) {
					t.Errorf("heads=%d droppedSkull=%t, want %d and %t", heads, s.droppedSkull, tc.wantHeads, tc.wantHeads == 1)
				}
			})
		})
	}
}
