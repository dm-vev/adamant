package entity

import (
	"maps"
	"reflect"
	"runtime"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// BenchmarkHostileTick measures a full entity tick, including AI, movement and
// effects. Use the same seed, enclosure and warm-up for every run. The roof
// keeps spiders in the pen and the stone floor leaves endermen nothing to take.
func BenchmarkHostileTick(b *testing.B) {
	world.DefaultBlockRegistry.Finalize()
	for _, tc := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Zombie", NewZombie}, {"Skeleton", NewSkeleton}, {"Creeper", NewCreeper},
		{"Enderman", NewEnderman}, {"Spider", NewSpider}, {"Pillager", NewPillager},
		{"Vindicator", NewVindicator},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.Config{
				Seed: 29, Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry,
				Generator: generator.NewFlat(biome.Plains{}, []world.Block{block.Stone{}, block.Stone{}, block.Stone{}, block.Bedrock{}}),
			}.New()
			defer w.Close()
			w.SetTime(18000)
			w.StopTime()
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{.5, float64(mobTickBenchGround), .5}
				loader := world.NewLoader(3, w, world.NopViewer{})
				defer loader.Close(tx)
				loader.Move(tx, pos)
				loader.Load(tx, 49)
				const r = mobTickBenchPen
				for x := -r; x <= r; x++ {
					for z := -r; z <= r; z++ {
						tx.SetBlock(cube.Pos{x, mobTickBenchGround + 4, z}, block.Stone{}, nil)
					}
					for y := mobTickBenchGround; y < mobTickBenchGround+4; y++ {
						for _, side := range []int{-r, r} {
							tx.SetBlock(cube.Pos{x, y, side}, block.Stone{}, nil)
							tx.SetBlock(cube.Pos{side, y, x}, block.Stone{}, nil)
						}
					}
				}
				random := vanilla.NewXoroshiroRandom(29)
				h := tc.spawn(world.EntitySpawnOpts{ID: uuid.UUID{15: 29}, Position: pos, EntityRandom: &random})
				e := tx.AddEntity(h).(world.TickerEntity)
				const warm = 100
				for tick := range int64(warm) {
					e.Tick(tx, tick)
				}
				// Sparse allocations otherwise round down to zero allocs/op.
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				b.ReportAllocs()
				b.ResetTimer()
				for tick := range b.N {
					e.Tick(tx, int64(warm+tick))
				}
				b.StopTimer()
				runtime.ReadMemStats(&after)
				b.ReportMetric(1000*float64(after.Mallocs-before.Mallocs)/float64(b.N), "allocs/ktick")
				if _, ok := h.Entity(tx); !ok || e.(Living).Dead() {
					b.Error("mob did not survive the benchmark")
				}
			})
		})
	}
}

// BenchmarkHostileLiving isolates the checks repeated by AI and collision
// detection from pathfinding and changes in the mob's random movement.
func BenchmarkHostileLiving(b *testing.B) {
	for _, kind := range []hostileType{zombieType, skeletonType, pillagerType} {
		b.Run(kind.id, func(b *testing.B) {
			var d world.EntityData
			kind.Apply(&d)
			m := kind.Open(nil, nil, &d).(Living)
			var typ world.EntityType = kind
			b.ReportAllocs()
			for b.Loop() {
				if m.Dead() || typ.BBox(m).Height() == 0 {
					b.Fatal("invalid living mob")
				}
			}
		})
	}
}

// binaryNBT runs nbt.Marshal and nbt.Unmarshal. Check the first decode
// as well as the reload into fresh data, so retained tags cannot conceal a
// missing field in the encoder.
func hostileBinary(t *testing.T, kind world.EntityType, src map[string]any, check func(*world.EntityData)) map[string]any {
	t.Helper()
	n := binaryNBT(t, src)
	var saved map[string]any
	for pass := range 2 {
		before := world.CloneNativeEntityNBT(n)
		var d world.EntityData
		kind.DecodeNBT(n, &d)
		check(&d)
		retained := world.CloneNativeEntityNBT(d.NativeNBT)
		saved = binaryNBT(t, kind.EncodeNBT(&d))
		if !reflect.DeepEqual(n, before) || !reflect.DeepEqual(d.NativeNBT, retained) {
			t.Fatalf("pass %d modified input or retained NBT", pass)
		}
		n = saved
	}
	return saved
}

var hostileKinds = []world.EntityType{
	zombieType, huskType, zombieVillagerType, skeletonType, witherSkeletonType, strayType, boggedType, parchedType,
	pillagerType, vindicatorType, evokerType, vexType, ravagerType,
	entitySpiderType, entityCaveSpiderType, entityCreeperType, entityEndermanType,
	entitySlimeType, entitySilverfishType, entityEndermiteType,
	entityWardenType, entityShulkerType, entityCreakingType, entityPhantomType,
}

func TestHostileBinaryHealth(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for _, kind := range hostileKinds {
		t.Run(kind.EncodeEntity(), func(t *testing.T) {
			check := func(d *world.EntityData, hp, maxHP float64) {
				t.Helper()
				m := kind.Open(nil, nil, d).(Living)
				if m.Health() != hp || m.MaxHealth() != maxHP {
					t.Errorf("health %g/%g, want %g/%g", m.Health(), m.MaxHealth(), hp, maxHP)
				}
			}
			t.Run("Canonical", func(t *testing.T) {
				var d, reloaded world.EntityData
				kind.DecodeNBT(map[string]any{}, &d)
				m := kind.Open(nil, nil, &d).(Living)
				if m.Health() <= 0 || m.Health() != m.MaxHealth() {
					t.Fatalf("default health %g/%g", m.Health(), m.MaxHealth())
				}
				hp := m.Health()
				kind.DecodeNBT(binaryNBT(t, kind.EncodeNBT(&d)), &reloaded)
				check(&reloaded, hp, hp)
				m.SetMaxHealth(73)
				kind.DecodeNBT(binaryNBT(t, kind.EncodeNBT(&d)), &reloaded)
				check(&reloaded, min(hp, 73), 73)
			})
			for _, tc := range []struct {
				name string
				n    map[string]any
				want float64
			}{
				{"Partial", map[string]any{"Health": float32(51), "MaxHealth": float32(73), "adamant:state": map[string]any{"NoAI": byte(0)}}, 51},
				{"Override", map[string]any{"Health": float32(21), "MaxHealth": float32(73), "adamant:state": map[string]any{"Health": float32(0)}}, 0},
				{"MaxOnly", map[string]any{"adamant:state": map[string]any{"MaxHealth": float32(73)}}, 73},
				{"MissingCurrent", map[string]any{"Attributes": []any{map[string]any{"Name": "minecraft:health", "Base": float32(73)}}}, 73},
				{"ZeroCurrent", map[string]any{"Health": float32(19), "Attributes": []any{map[string]any{"Name": "minecraft:health", "Base": float32(73), "Current": float32(0)}}}, 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					saved := hostileBinary(t, kind, tc.n, func(d *world.EntityData) { check(d, tc.want, 73) })
					if a, ok := nativeMobAttribute(saved, "minecraft:health"); !ok || a.Base != 73 || a.Max != 73 || a.Current != tc.want {
						t.Errorf("saved health current=%g base=%g max=%g", a.Current, a.Base, a.Max)
					}
				})
			}
		})
	}
}

func TestHostileBinaryZombieAttributes(t *testing.T) {
	// Older leader saves have the species default in the Bedrock Base.
	// The Java attribute determines the maximum, even with no Current.
	for _, tc := range []struct {
		name          string
		current, root any
		want          float64
	}{
		{"Missing", nil, nil, 60},
		{"ZeroCurrent", float32(0), float32(9), 0},
		{"ZeroRoot", nil, float32(0), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			health := map[string]any{"Name": "minecraft:health", "Base": float32(20)}
			n := map[string]any{
				"Attributes": []any{health},
				"attributes": []any{map[string]any{
					"id": "minecraft:max_health", "base": float64(20),
					"modifiers": []any{map[string]any{
						"id": "minecraft:leader_zombie_bonus", "amount": float64(2), "operation": "add_multiplied_total",
					}},
				}},
			}
			if tc.current != nil {
				health["Current"] = tc.current
			}
			if tc.root != nil {
				n["Health"] = tc.root
			}
			hostileBinary(t, zombieType, n, func(d *world.EntityData) {
				b := d.Data.(*zombieState)
				if b.health.Health() != tc.want || b.health.MaxHealth() != 60 {
					t.Errorf("leader health %g/%g, want %g/60", b.health.Health(), b.health.MaxHealth(), tc.want)
				}
			})
		})
	}
}

func TestHostileBinaryRetainedAttributes(t *testing.T) {
	for _, typed := range []bool{false, true} {
		name := "Any"
		if typed {
			name = "Typed"
		}
		t.Run(name, func(t *testing.T) {
			// Build independent references even for typed lists, which a
			// generic NBT clone may leave sharing their original entries.
			fixture := func() map[string]any {
				entry := map[string]any{"id": "minecraft:max_health", "base": float64(37), "marker": "keep"}
				if typed {
					return map[string]any{"attributes": []map[string]any{entry}}
				}
				return map[string]any{"attributes": []any{entry}}
			}
			before, n := fixture(), fixture()
			d := world.EntityData{NativeNBT: fixture()}
			zombieType.DecodeNBT(n, &d)
			zombieType.Open(nil, nil, &d).(Living).SetMaxHealth(51)
			out := zombieType.EncodeNBT(&d)
			if !reflect.DeepEqual(before, d.NativeNBT) || !reflect.DeepEqual(before, n) {
				t.Fatal("SetMaxHealth or EncodeNBT modified retained or caller attributes")
			}
			wire := binaryNBT(t, world.MergeNativeEntityNBT(d.NativeNBT, out))
			var restored world.EntityData
			zombieType.DecodeNBT(wire, &restored)
			if got := restored.Data.(*zombieState).health.MaxHealth(); got != 51 {
				t.Errorf("retained Java attribute restored maximum %g, want 51", got)
			}
			if wire["attributes"].([]any)[0].(map[string]any)["marker"] != "keep" {
				t.Error("lost an unknown Java attribute tag")
			}

			// Exercise sharing directly even if EncodeNBT already detached the list.
			shared := maps.Clone(d.NativeNBT)
			d.Data.(*zombieState).syncRetainedMaxHealth(shared)
			if !reflect.DeepEqual(before, d.NativeNBT) {
				t.Error("updating a shared attribute list mutated the original")
			}
		})
	}
}

func TestHostileBinaryTimers(t *testing.T) {
	for _, tc := range []struct {
		kind         hostileType
		key, elapsed string
	}{
		{zombieType, "DrownedConversionTime", "InWaterTime"},
		{huskType, "DrownedConversionTime", "InWaterTime"},
		{skeletonType, "StrayConversionTime", "FreezingTime"},
	} {
		t.Run(tc.kind.id, func(t *testing.T) {
			for _, ticks := range []int32{-1, 0, 37} {
				n := map[string]any{tc.elapsed: int32(98), tc.key: int32(17), "adamant:state": map[string]any{tc.key: ticks}}
				hostileBinary(t, tc.kind, n, func(d *world.EntityData) {
					var active bool
					var left, elapsed int
					switch b := d.Data.(type) {
					case *zombieState:
						active, left, elapsed = b.drownedConverting, b.drownedConversionTime, b.conversionTime
					case *skeletonState:
						active, left, elapsed = b.strayConverting, b.strayConversionTime, b.freezingTime
					}
					if active != (ticks >= 0) || active && left != int(ticks) || elapsed != 98 {
						t.Errorf("%s=%d restored active=%t left=%d elapsed=%d", tc.key, ticks, active, left, elapsed)
					}
				})
			}
			for _, present := range []bool{true, false} {
				n := map[string]any{"adamant:state": map[string]any{tc.elapsed: int32(0)}}
				if present {
					n[tc.key] = int32(0)
				}
				hostileBinary(t, tc.kind, n, func(d *world.EntityData) {
					if tc.kind.Open(nil, nil, d).(interface{ Shaking() bool }).Shaking() != present {
						t.Errorf("zero timer present=%t did not survive", present)
					}
				})
			}
		})
	}
	hostileBinary(t, zombieVillagerType, map[string]any{
		"ConversionTime": int32(250), "adamant:state": map[string]any{"ConversionPlayer": "00000000-0000-4000-8000-000000000001"},
	}, func(d *world.EntityData) {
		s := d.Data.(*zombieState)
		if s.cureTicks != 250 || s.cureStarter != "00000000-0000-4000-8000-000000000001" {
			t.Error("lost cure progress or starter")
		}
	})
}

func TestHostileBinaryRaid(t *testing.T) {
	const id = int64(1<<46 + 19)
	for _, kind := range []hostileType{pillagerType, vindicatorType, evokerType, ravagerType} {
		t.Run(kind.id, func(t *testing.T) {
			for _, leader := range []bool{false, true} {
				n := map[string]any{
					"RaidID": id, "RaidWave": int32(5), "RaidLeader": !leader, "SpellTicks": int32(21),
					"AttackTick": int32(8), "Johnny": true, "patrol_target": []int32{-19, 64, 2},
					"adamant:state": map[string]any{"RaidLeader": leader, "RaidWave": int32(0)},
				}
				hostileBinary(t, kind, n, func(d *world.EntityData) {
					s := d.Data.(*illagerState)
					if s.raidID != id || s.raidWave != 0 || s.raidLeader != leader || !s.hasPatrolTarget || s.patrolTarget != (cube.Pos{-19, 64, 2}) {
						t.Errorf("raid %d wave %d leader %t patrol %v", s.raidID, s.raidWave, s.raidLeader, s.patrolTarget)
					}
					if kind == evokerType && s.spellTicks != 21 || kind == ravagerType && s.ravagerAttack != 8 || kind == vindicatorType && !s.johnny {
						t.Error("lost species state")
					}
				})
			}
		})
	}
	hostileBinary(t, evokerType, map[string]any{
		"RaidID": id, "RaidWave": int32(4), "RaidLeader": true, "SpellTicks": int32(58),
		"adamant:state": map[string]any{"SpellTicks": int32(0), "RaidID": int64(0)},
	}, func(d *world.EntityData) {
		s := d.Data.(*illagerState)
		if s.raidID != 0 || s.raidWave != 4 || !s.raidLeader || s.spellTicks != 0 {
			t.Error("incorrect raid or spell override")
		}
	})
	hostileBinary(t, vexType, map[string]any{
		"life_ticks": int32(21), "bound_pos": []int32{7, -1, 2}, "adamant:state": map[string]any{"life_ticks": int32(0)},
	}, func(d *world.EntityData) {
		s := d.Data.(*illagerState)
		if !s.vexLimitedLife || s.vexLifeTicks != 0 || !s.vexHasBound || s.vexBound != (cube.Pos{7, -1, 2}) {
			t.Error("lost vex lifetime or bound position")
		}
	})
}

func TestHostileBinarySpecies(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	t.Run("Spider", func(t *testing.T) {
		for _, kind := range []world.EntityType{entitySpiderType, entityCaveSpiderType} {
			hostileBinary(t, kind, map[string]any{"Climbing": true, "adamant:state": map[string]any{"AttackCooldown": int32(9)}}, func(d *world.EntityData) {
				if !d.Data.(interface{ climbingWall() bool }).climbingWall() {
					t.Errorf("%s lost climbing", kind.EncodeEntity())
				}
			})
		}
	})
	t.Run("Creeper", func(t *testing.T) {
		hostileBinary(t, entityCreeperType, map[string]any{
			"Fuse": int16(43), "Swell": int32(15), "powered": true, "ignited": true,
			"adamant:state": map[string]any{"Swell": int32(0), "Charged": false},
		}, func(d *world.EntityData) {
			s := d.Data.(*creeperState)
			if s.fuse != 43 || s.swell != 0 || s.charged || !s.ignited {
				t.Errorf("fuse=%d swell=%d charged=%t ignited=%t", s.fuse, s.swell, s.charged, s.ignited)
			}
		})
	})
	id := uuid.UUID{0: 0xff, 7: 1, 15: 8}
	t.Run("Enderman", func(t *testing.T) {
		carried := map[string]any{"Name": "minecraft:grass_block", "Properties": map[string]any{}}
		for _, angry := range []bool{true, false} {
			saved := hostileBinary(t, entityEndermanType, map[string]any{
				"IsAngry": !angry, "CarriedBlock": carried, "AngryAt": uuidIntArray(id.String()), "AngerTime": int32(56),
				"adamant:state": map[string]any{"Angry": angry},
			}, func(d *world.EntityData) {
				s := d.Data.(*endermanState)
				if s.carried != (block.Grass{}) || s.creepy != angry || s.angerTarget != id || s.angerTicks != 56 {
					t.Errorf("carried=%T angry=%t target=%v time=%d", s.carried, s.creepy, s.angerTarget, s.angerTicks)
				}
			})
			if saved["carriedBlock"] == nil || saved["IsAngry"] != boolByte(angry) {
				t.Error("missing canonical carried block or IsAngry")
			}
		}
	})
	t.Run("Slime", func(t *testing.T) {
		for _, size := range []int32{0, 3} {
			hostileBinary(t, entitySlimeType, map[string]any{"Size": byte(1), "adamant:state": map[string]any{"Size": size}}, func(d *world.EntityData) {
				if got := d.Data.(*slimeState).size; got != int(size)+1 {
					t.Errorf("size=%d, want %d", got, size+1)
				}
			})
		}
	})
	t.Run("Warden", func(t *testing.T) {
		suspects := []any{map[string]any{"uuid": uuidIntArray(id.String()), "anger": int32(123)}}
		for _, tag := range []string{"anger", "Anger"} {
			hostileBinary(t, entityWardenType, map[string]any{tag: map[string]any{"suspects": suspects}, "adamant:state": map[string]any{"NoAI": byte(0)}}, func(d *world.EntityData) {
				if got := d.Data.(*wardenState).anger.byUUID[id]; got != 123 {
					t.Errorf("%s=%d, want 123", tag, got)
				}
			})
		}
	})
	t.Run("Shulker", func(t *testing.T) {
		hostileBinary(t, entityShulkerType, map[string]any{
			"AttachFace": "east", "Color": byte(5), "Peek": byte(50), "adamant:state": map[string]any{"Peek": byte(0)},
		}, func(d *world.EntityData) {
			s := d.Data.(*shulkerBehaviour)
			if s.attachFace != cube.FaceEast || s.peek != 0 || s.color != 10 {
				t.Errorf("face=%v peek=%d color=%d", s.attachFace, s.peek, s.color)
			}
		})
	})
	t.Run("Creaking", func(t *testing.T) {
		hostileBinary(t, entityCreakingType, map[string]any{
			"home_pos": []int32{-6, 59, 12}, "HomeDimensionId": int32(0), "PersistenceRequired": true,
			"last_hurt_by_player": uuidIntArray(id.String()), "adamant:state": map[string]any{"last_hurt_by_player_memory_time": int32(24)},
		}, func(d *world.EntityData) {
			s := d.Data.(*creakingState)
			if !s.bound || !s.homeDimensionSet || s.home != (cube.Pos{-6, 59, 12}) || !s.persistenceRequired || s.lastHurtByPlayer != id || s.lastHurtByPlayerMemoryTime != 24 {
				t.Error("lost home, persistence or damage memory")
			}
		})
	})
	t.Run("Phantom", func(t *testing.T) {
		hostileBinary(t, entityPhantomType, map[string]any{
			"Size": int32(9), "Attack": int32(7), "Target": int64(8), "AnchorX": float64(-2), "AnchorZ": float64(4),
			"adamant:state": map[string]any{"Size": int32(0), "Target": int64(0), "AnchorY": float64(88)},
		}, func(d *world.EntityData) {
			s := d.Data.(*phantomState)
			if s.size != 0 || s.target != 0 || s.attack != 7 || !s.anchorSet || s.anchor != (mgl64.Vec3{-2, 88, 4}) {
				t.Error("lost phantom counters or anchor")
			}
		})
	})
}

// World saves overlay the type's output on retained data. Exercise that path
// separately from fresh saves, including detached unknown extensions.
func TestHostileBinaryRetained(t *testing.T) {
	for _, kind := range hostileKinds {
		t.Run(kind.EncodeEntity(), func(t *testing.T) {
			n := binaryNBT(t, map[string]any{
				"Health": float32(9), "MaxHealth": float32(22), "marker": "root",
				"adamant:state": map[string]any{"Health": float32(13), "MaxHealth": float32(25), "marker": []int32{1, 2, 3}},
				"Attributes":    []any{map[string]any{"Name": "minecraft:health", "Base": float32(21), "Current": float32(7), "marker": "attribute"}},
			})
			before := world.CloneNativeEntityNBT(n)
			d := world.EntityData{NativeNBT: world.CloneNativeEntityNBT(n)}
			kind.DecodeNBT(n, &d)
			m := kind.Open(nil, nil, &d).(Living)
			if m.Health() != 13 || m.MaxHealth() != 25 {
				t.Errorf("state overrides yielded %g/%g", m.Health(), m.MaxHealth())
			}
			m.SetMaxHealth(5)
			out := kind.EncodeNBT(&d)
			wire := binaryNBT(t, world.MergeNativeEntityNBT(d.NativeNBT, out))
			for _, tags := range []map[string]any{wire, readNativeMobExtraState(wire)} {
				if tags["Health"] != float32(5) || tags["MaxHealth"] != float32(5) {
					t.Errorf("stale health %v/%v", tags["Health"], tags["MaxHealth"])
				}
			}
			a, ok := nativeMobAttribute(wire, "minecraft:health")
			if !ok || a.Raw["marker"] != "attribute" || wire["marker"] != "root" || !reflect.DeepEqual(readNativeMobExtraState(wire)["marker"], []int32{1, 2, 3}) {
				t.Error("lost an unknown tag")
			}
			var restored world.EntityData
			kind.DecodeNBT(wire, &restored)
			got := kind.Open(nil, nil, &restored).(Living)
			if got.Health() != 5 || got.MaxHealth() != 5 {
				t.Errorf("reloaded health %g/%g", got.Health(), got.MaxHealth())
			}
			out["adamant:state"].(map[string]any)["marker"].([]int32)[0] = -1
			if !reflect.DeepEqual(n, before) || !reflect.DeepEqual(d.NativeNBT, before) {
				t.Error("changed the caller's data or retained NBT")
			}
		})
	}
}

func TestHostileBinaryClearedState(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	blockTag := map[string]any{"Name": "minecraft:grass_block", "Properties": map[string]any{}}
	n := binaryNBT(t, map[string]any{
		"adamant:state": map[string]any{"Angry": true, "CarriedBlock": blockTag, "AngryAt": []int32{1, 2, 3, 4}},
	})
	d := world.EntityData{NativeNBT: world.CloneNativeEntityNBT(n)}
	entityEndermanType.DecodeNBT(n, &d)
	s := d.Data.(*endermanState)
	if !s.creepy || s.carried == nil || s.angerTarget == uuid.Nil {
		t.Fatal("missing initial enderman state")
	}
	s.creepy, s.carried, s.angerTarget = false, nil, uuid.Nil
	saved := binaryNBT(t, world.MergeNativeEntityNBT(d.NativeNBT, entityEndermanType.EncodeNBT(&d)))
	var restored world.EntityData
	entityEndermanType.DecodeNBT(saved, &restored)
	s = restored.Data.(*endermanState)
	if s.creepy || s.carried != nil || s.angerTarget != uuid.Nil {
		t.Error("old anger or carried block returned")
	}
}
