package entity

import (
	"fmt"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// The same triangle fits in one 4x4 cell or straddles three cells. Every
// non-zero component has separation 1/4, giving 0.025 per directed push.
func TestPushExactCellImpulses(t *testing.T) {
	for _, n := range []int{4, 64, pushParallelThreshold} {
		for _, scene := range []struct {
			name string
			base float64
		}{
			{"SingleCell", 5.875},
			{"MultiCell", 7.875},
		} {
			t.Run(fmt.Sprintf("%s/%d", scene.name, n), func(t *testing.T) {
				w := newPushWorld(t, 0)
				<-w.Exec(func(tx *world.Tx) {
					base := mgl64.Vec3{scene.base, 64, scene.base}
					initial := mgl64.Vec3{0, .125, 0}
					spawn := func(offset mgl64.Vec3) *Cow {
						return tx.AddEntity(NewCow(world.EntitySpawnOpts{
							Position: base.Add(offset), Velocity: initial,
						})).(*Cow)
					}
					cows := []*Cow{
						spawn(mgl64.Vec3{}), spawn(mgl64.Vec3{.25, 0, 0}),
						spawn(mgl64.Vec3{0, 0, .25}), spawn(mgl64.Vec3{.125, 1.5, .125}),
					}
					// Reach the packed and worker scans without adding contacts to the triangle.
					for i := len(cows); i < n; i++ {
						spawn(mgl64.Vec3{0, 10, 0})
					}
					tickEntityCollisions(tx)
					want := [...]mgl64.Vec3{
						{-.05, .125, -.05}, {.1, .125, -.05}, {-.05, .125, .1}, initial,
					}
					for i, c := range cows {
						if got := c.Velocity(); got != want[i] {
							t.Errorf("cow %d velocity = %v, want %v", i, got, want[i])
						}
					}
				})
			})
		}
	}
}

func TestPushCrammingThreshold(t *testing.T) {
	// Start each cow on a first draw that passes the one-in-four damage check.
	var seed int64
	for seed = 1; seed <= 1000; seed++ {
		r := vanilla.NewXoroshiroRandom(seed)
		if randInt(&r, 4) == 0 {
			break
		}
	}
	if seed > 1000 {
		t.Fatal("no cramming trigger seed found")
	}
	for _, tc := range []struct {
		limit, nearby int
		damage        float64
	}{
		{24, 23, 0}, {24, 24, 6}, {24, 25, 6},
		{2, 1, 0}, {2, 2, 6}, {0, 25, 0},
	} {
		t.Run(fmt.Sprintf("Limit%d/Nearby%d", tc.limit, tc.nearby), func(t *testing.T) {
			w := newPushWorld(t, tc.limit)
			<-w.Exec(func(tx *world.Tx) {
				cows := make([]*Cow, tc.nearby+1)
				for i := range cows {
					pos := mgl64.Vec3{7.75 + float64(i)*.025, 64, 8}
					cows[i] = tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
					*randomOf(tx, cows[i]) = vanilla.NewXoroshiroRandom(seed)
				}
				tickEntityCollisions(tx)
				for i, c := range cows {
					if got := c.MaxHealth() - c.Health(); got != tc.damage {
						t.Errorf("cow %d cramming damage = %v, want %v", i, got, tc.damage)
					}
				}
			})
		})
	}
}

// Restore the type-specific and shared fields in the same order as a world load.
type frostbiteSavedNBT map[string]any

func (saved frostbiteSavedNBT) Apply(data *world.EntityData) {
	FrostbiteType.DecodeNBT(saved, data)
	decodeSharedNBT(data, saved)
}

func TestFrostbiteEffectsAndChillNBTRoundTrip(t *testing.T) {
	w := newFrostbiteTestWorld(t)
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8, 64, 8}, SpawnFinalized: true}
	var saved map[string]any
	<-w.Exec(func(tx *world.Tx) {
		f := tx.AddEntity(opts.New(FrostbiteType, frostbiteConfig{
			health: 15.5, healthSet: true, inWaterTime: 600,
			drownedConverting: true, drownedConversionTime: 137,
		})).(*Frostbite)
		f.AddEffect(effect.NewAmbient(effect.Resistance, 2, 17*time.Second).WithoutParticles())
		saved = w.EntityNBT(f.H())
	})
	wire := speciesWireNBT(t, saved)
	<-w.Exec(func(tx *world.Tx) {
		f := tx.AddEntity(opts.New(FrostbiteType, frostbiteSavedNBT(wire))).(*Frostbite)
		state := f.state()
		if f.Health() != 15.5 || !f.Shaking() || state.inWaterTime != 600 || state.drownedConversionTime != 137 {
			t.Errorf("restored health=%v shaking=%v water=%d conversion=%d",
				f.Health(), f.Shaking(), state.inWaterTime, state.drownedConversionTime)
		}
		// Frostbite inflicts Freezing but is itself immune to it.
		f.AddEffect(effect.New(effect.Freezing, 1, time.Second))
		effects := f.Effects()
		if f.canFreeze() || f.FrozenTicks() != 0 || len(effects) != 1 || effects[0].Type() != effect.Resistance ||
			effects[0].Level() != 2 || effects[0].Duration() != 17*time.Second ||
			!effects[0].Ambient() || !effects[0].ParticlesHidden() {
			t.Errorf("restored frozen ticks=%d effects=%v", f.FrozenTicks(), effects)
		}
		victim := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 64, 8}})).(*Cow)
		if !state.doHurtTarget(state.ai.Mob(f.Ent, f), victim) {
			t.Error("restored Frostbite failed to hit the target")
			return
		}
		chill := victim.Effects()
		if len(chill) != 1 || chill[0].Type() != effect.Freezing || chill[0].Level() != 1 || chill[0].Duration() != 3*time.Second {
			t.Errorf("target effects = %v, want 60 ticks of Freezing I", chill)
		}
	})
}

func TestEnderDragonPartsNBTRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name       string
		phase      dragonPhase
		health     float64
		deathTicks int
		headY      float64
	}{
		{"Sitting", dragonSittingScanning, 123.5, 0, -1},
		{"Dying", dragonDying, 0, 173, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The world owns the transform. Use the same zero-yaw transform
			// on both sides and let the decoded dragon rebuild its own parts.
			pos := mgl64.Vec3{12, 80, -20}
			src, dst := world.EntityData{Pos: pos}, world.EntityData{Pos: pos}
			enderDragonBehaviourConfig{Health: tc.health, healthSet: true, Phase: tc.phase, DeathTime: tc.deathTicks}.Apply(&src)
			wire := speciesWireNBT(t, entityEnderDragonType.EncodeNBT(&src))
			entityEnderDragonType.DecodeNBT(wire, &dst)
			d := &enderDragon{Ent: &Ent{data: &dst}}
			if d.Health() != tc.health || d.Phase() != tc.phase || d.behaviour().deathTime != tc.deathTicks {
				t.Errorf("restored health=%v phase=%v death ticks=%d", d.Health(), d.Phase(), d.behaviour().deathTime)
			}
			y := tc.headY
			want := [...]dragonPartBox{
				{"head", cube.Box(-.5, y, -7, .5, y+1, -6)},
				{"neck", cube.Box(-1.5, y, -7, 1.5, y+3, -4)},
				{"body", cube.Box(-2.5, 0, -3, 2.5, 3, 2)},
				{"tail1", cube.Box(-1, 1.5, 2.5, 1, 3.5, 4.5)},
				{"tail2", cube.Box(-1, 1.5, 4.5, 1, 3.5, 6.5)},
				{"tail3", cube.Box(-1, 1.5, 6.5, 1, 3.5, 8.5)},
				{"wing1", cube.Box(2.5, 2, -2, 6.5, 5, 2)},
				{"wing2", cube.Box(-6.5, 2, -2, -2.5, 5, 2)},
			}
			for i, part := range d.PartBoxes() {
				want[i].Box = want[i].Box.Translate(pos)
				if part != want[i] {
					t.Errorf("part %d = %v, want %v", i, part, want[i])
				}
			}
		})
	}
}

// BenchmarkEntityPush measures full collision passes. Within each crowd every
// cow overlaps all its neighbours, so 24 neighbours triggers cramming checks.
func BenchmarkEntityPush(b *testing.B) {
	for _, nearby := range []int{1, 8, 24} {
		b.Run(fmt.Sprintf("Nearby/%d", nearby), func(b *testing.B) {
			benchmarkPushCrowds(b, nearby, 1)
		})
		// Separate crowds by a chunk to exercise the worker scan with
		// the same number of neighbours per cow.
		b.Run(fmt.Sprintf("ManyCrowds/%d", nearby), func(b *testing.B) {
			benchmarkPushCrowds(b, nearby, (256+nearby)/(nearby+1))
		})
	}
	b.Run("Mounted/8", func(b *testing.B) {
		w := newPushWorld(b, 24)
		<-w.Exec(func(tx *world.Tx) {
			pig := tx.AddEntity(NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{8, 64, 8}})).(*Pig)
			for i := range 8 {
				pos := mgl64.Vec3{8.1 + float64(i)*0.05, 64, 8}
				c := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos}))
				if i == 0 && !pig.Mount(tx, c) {
					b.Fatal("failed to mount cow")
				}
			}
			benchmarkPushTicks(b, tx)
		})
	})
}

func benchmarkPushCrowds(b *testing.B, nearby, crowds int) {
	w := newPushWorld(b, 24)
	<-w.Exec(func(tx *world.Tx) {
		for group := range crowds {
			for i := range nearby + 1 {
				pos := mgl64.Vec3{float64(group*16+8) + float64(i%5)*0.12, 64, 8 + float64(i/5)*0.12}
				c := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
				// Keep the crowd alive and cramming draws reproducible.
				c.SetMaxHealth(1e9)
				c.Heal(1e9, nil)
				*randomOf(tx, c) = vanilla.NewXoroshiroRandom(int64(group*(nearby+1) + i + 1))
			}
		}
		benchmarkPushTicks(b, tx)
	})
}

func benchmarkPushTicks(b *testing.B, tx *world.Tx) {
	tickEntityCollisions(tx)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tickEntityCollisions(tx)
	}
	b.StopTimer()
}
