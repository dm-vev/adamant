package entity

import (
	"maps"
	"runtime"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// roundTripComplexMobNBT decodes the binary save into fresh data so retained
// native tags cannot hide a field missing from the mob's encoder.
func roundTripComplexMobNBT(t *testing.T, kind world.EntityType, before *world.EntityData) (*world.EntityData, map[string]any) {
	t.Helper()
	raw, err := nbt.MarshalEncoding(kind.EncodeNBT(before), nbt.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := nbt.UnmarshalEncoding(raw, &saved, nbt.LittleEndian); err != nil {
		t.Fatal(err)
	}
	var after world.EntityData
	kind.DecodeNBT(saved, &after)
	return &after, saved
}

func TestComplexMobsNBTRoundTrip(t *testing.T) {
	t.Run("Warden", func(t *testing.T) {
		// Both a tracked handle and an unloaded suspect reload as UUIDs.
		tracked := NewCow(world.EntitySpawnOpts{ID: uuid.UUID{0: 0x92, 7: 3, 15: 5}})
		defer tracked.Close()
		unloaded := uuid.UUID{0: 0x17, 8: 0xff, 15: 9}
		var data world.EntityData
		wardenConfig{anger: []wardenSavedAnger{{unloaded, 27}}}.Apply(&data)
		s := data.Data.(*wardenState)
		s.anger.suspects = []*angerSuspect{{h: tracked, anger: 113}}
		s.anger.conversionDelay = 2
		cooldowns := [...]memoryType{memDigCooldown, memSniffCooldown, memTouchCooldown, memVibrationCooldown, memSonicBoomCooldown}
		for _, mem := range cooldowns {
			s.br.setWithExpiry(mem, true, 20)
			if !s.br.has(mem) {
				t.Fatalf("could not set cooldown %d", mem)
			}
		}

		restored, _ := roundTripComplexMobNBT(t, entityWardenType, &data)
		got := restored.Data.(*wardenState)
		want := map[uuid.UUID]int{tracked.UUID(): 113, unloaded: 27}
		if !maps.Equal(got.anger.byUUID, want) || len(got.anger.suspects) != 0 {
			t.Errorf("restored anger = %v with %d handles, want %v with no handles", got.anger.byUUID, len(got.anger.suspects), want)
		}
		// The conversion delay and brain cooldowns are runtime state.
		if got.anger.conversionDelay != -1 {
			t.Errorf("conversion delay = %d, want -1", got.anger.conversionDelay)
		}
		for _, mem := range cooldowns {
			if !got.br.check(mem, memAbsent) {
				t.Errorf("cooldown %d should be registered and empty after reload", mem)
			}
		}
	})

	t.Run("Shulker", func(t *testing.T) {
		var data world.EntityData
		ShulkerBehaviourConfig{Color: 4, AttachFace: cube.FaceWest, Peek: 65}.Apply(&data)
		restored, saved := roundTripComplexMobNBT(t, entityShulkerType, &data)
		// The native variant and Java colour number the dyes in reverse.
		if color := readNativeMobExtraState(saved)["Color"]; color != byte(11) || saved["Variant"] != int32(4) {
			t.Errorf("saved Color = %v, Variant = %v, want 11 and 4", color, saved["Variant"])
		}
		got := entityShulkerType.Open(nil, nil, restored).(*Shulker)
		if got.Color() != 4 || got.AttachFace() != cube.FaceWest || got.Peek() != 65 {
			t.Errorf("restored colour, attachment and peek = %d, %v, %d", got.Color(), got.AttachFace(), got.Peek())
		}
	})

	t.Run("HappyGhast", func(t *testing.T) {
		home := mobHome{pos: cube.Pos{-37, 112, 15}, radius: happyGhastSmallRadius}
		var adult world.EntityData
		happyGhastConfig{harness: true, harnessName: "minecraft:blue_harness"}.Apply(&adult)
		ai := &adult.Data.(*happyGhastBehaviour).ai
		ai.started, ai.home = true, home
		restored, _ := roundTripComplexMobNBT(t, entityHappyGhastType, &adult)
		got := entityHappyGhastType.Open(nil, nil, restored).(*HappyGhast)
		body := got.BodyItem()
		if got.Baby() || !got.Harnessed() || body.Count() != 1 || body.Item() != (item.Harness{Colour: item.ColourBlue()}) {
			t.Errorf("restored adult should wear one blue harness, got %v", body)
		}
		if h := got.state().currentHome(); h != home {
			t.Errorf("restored active home = %v, want %v", h, home)
		}

		var baby world.EntityData
		happyGhastConfig{age: -7200, home: home}.Apply(&baby)
		restored, _ = roundTripComplexMobNBT(t, entityHappyGhastType, &baby)
		got = entityHappyGhastType.Open(nil, nil, restored).(*HappyGhast)
		if !got.Baby() || got.AgeTicks() != -7200 || got.Harnessed() || !got.BodyItem().Empty() {
			t.Errorf("restored ghastling age = %d, harnessed = %t", got.AgeTicks(), got.Harnessed())
		}
		if h := got.state().currentHome(); h != home {
			t.Errorf("restored ghastling home = %v, want %v", h, home)
		}
	})

	t.Run("Creaking", func(t *testing.T) {
		// A heart link makes the creaking transient independently of the
		// persistence flag used for a named mob.
		for _, cfg := range []creakingConfig{
			{bound: true, home: cube.Pos{19, 74, -53}, homeDimensionSet: true, homeDimension: 1},
			{},
		} {
			s := cfg.New()
			s.persistenceRequired = !cfg.bound
			s.active, s.canMove, s.swayTicks = true, false, 6
			restored, saved := roundTripComplexMobNBT(t, entityCreakingType, &world.EntityData{Data: s})
			got := restored.Data.(*creakingState)
			_, hasHome := saved["HomePos"]
			if hasHome != cfg.bound || got.bound != cfg.bound || got.home != cfg.home || got.homeDimensionSet != cfg.homeDimensionSet || got.homeDimension != cfg.homeDimension {
				t.Errorf("restored bound = %t, home = %v, dimension = %d, want %+v", got.bound, got.home, got.homeDimension, cfg)
			}
			if got.persistenceRequired != s.persistenceRequired || got.active || !got.canMove || got.swayTicks != 0 {
				t.Errorf("restored persistence = %t, active = %t, mobile = %t, sway = %d", got.persistenceRequired, got.active, got.canMove, got.swayTicks)
			}
		}
	})
}

// BenchmarkWardenTick measures one full tick with the Warden stationary and
// its AI running. Only the Warden ticks, as in BenchmarkMobTick.
func BenchmarkWardenTick(b *testing.B) {
	world.DefaultBlockRegistry.Finalize()
	for _, crowded := range []bool{false, true} {
		name := "Idle"
		if crowded {
			name = "Suspects"
		}
		b.Run(name, func(b *testing.B) {
			w := world.Config{
				Synchronous:     true,
				RandomTickSpeed: -1,
				Entities:        DefaultRegistry,
				Generator:       generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}}),
			}.New()
			b.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{.5, float64(mobTickBenchGround), .5}
				loader := world.NewLoader(3, w, world.NopViewer{})
				defer loader.Close(tx)
				loader.Move(tx, pos)
				loader.Load(tx, 49)
				random := vanilla.NewXoroshiroRandom(11)
				wd := tx.AddEntity(NewWarden(world.EntitySpawnOpts{Position: pos, ID: uuid.UUID{1}, EntityRandom: &random})).(*warden)
				wd.SetSpeed(0)
				wd.state().br.set(memDigCooldown, true)
				unloaded := wd.state().anger.byUUID
				if crowded {
					// Nearby living targets for the sensor, plus suspects still
					// absent when the Warden tries to resolve their saved UUIDs.
					for i := range 16 {
						tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{8, 0, float64(i - 8)})}))
					}
					for i := range maxWardenSuspects {
						unloaded[uuid.UUID{2, byte(i)}] = 150
					}
				}
				const warm = 120
				for i := range int64(warm) {
					wd.Tick(tx, i)
				}
				// Report fractional allocations too, since anger and sensors
				// run only once every 20 or 40 ticks.
				var before, after runtime.MemStats
				b.ReportAllocs()
				runtime.ReadMemStats(&before)
				b.ResetTimer()
				for i := range b.N {
					if crowded && i > 0 && i%2400 == 0 {
						// Refresh before the saved anger decays to zero.
						b.StopTimer()
						for id := range unloaded {
							unloaded[id] = 150
						}
						b.StartTimer()
					}
					wd.Tick(tx, int64(warm+i))
				}
				b.StopTimer()
				runtime.ReadMemStats(&after)
				b.ReportMetric(float64(after.Mallocs-before.Mallocs)/float64(b.N), "allocs/tick")
				if wd.H().Closed() || wd.state().ai.tickCount != warm+b.N || crowded && len(unloaded) != maxWardenSuspects {
					b.Error("Warden did not maintain the steady-state workload")
				}
			})
		})
	}
}
