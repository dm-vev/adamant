package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
	"github.com/go-gl/mathgl/mgl64"
)

type dragonBarViewerType struct{ fakeBossBarType }

func (v dragonBarViewerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &dragonBarViewer{fakeBossBarViewer: v.fakeBossBarType.Open(tx, h, data).(*fakeBossBarViewer)}
}

type dragonBarViewer struct {
	*fakeBossBarViewer
	titles []string
}

func (v *dragonBarViewer) SendBossBar(bar bossbar.BossBar) {
	v.titles = append(v.titles, bar.Text().Legacy())
}

func TestDragonFightNBTRoundTripAndRename(t *testing.T) {
	db, err := mcdb.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveDragonFightData(world.DragonFightData{
		DragonKilled: true, PreviouslyKilled: true,
		Gateways: []int32{17, 0, 8}, ExitPortal: &cube.Pos{-11, 71, 23},
	}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	w := world.Config{Provider: db, Dim: world.End, Entities: DefaultRegistry, Synchronous: true, ReadOnly: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		f := tx.DragonFight().(*dragonFight)
		data := f.Data()
		if data.ExitPortal == nil {
			t.Fatal("reloaded fight lost its exit portal")
		}
		// The native DragonFight compound stores the portal as a list of three NBT ints.
		type fightNBT struct {
			DragonKilled, PreviouslyKilled bool
			Gateways, ExitPortalLocation   []int32
		}
		pos := *data.ExitPortal
		raw, err := nbt.Marshal(fightNBT{
			DragonKilled: data.DragonKilled, PreviouslyKilled: data.PreviouslyKilled,
			Gateways: data.Gateways, ExitPortalLocation: []int32{int32(pos.X()), int32(pos.Y()), int32(pos.Z())},
		})
		if err != nil {
			t.Fatal(err)
		}
		var got fightNBT
		if err := nbt.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !got.DragonKilled || !got.PreviouslyKilled || !slices.Equal(got.Gateways, []int32{17, 0, 8}) ||
			!slices.Equal(got.ExitPortalLocation, []int32{-11, 71, 23}) {
			t.Fatalf("unexpected DragonFight after NBT round trip: %+v", got)
		}

		// Resume the fight and observe the titles actually sent to a participant.
		f.data.DragonKilled = false
		f.Tick(tx)
		d := f.createDragon(tx)
		d.SetPhase(dragonHovering)
		opts := world.EntitySpawnOpts{Position: d.Position()}
		viewer := tx.AddEntity(opts.New(dragonBarViewerType{}, fakeBossBarConfig{})).(*dragonBarViewer)
		f.updatePlayers(tx)
		d.SetNameTag("§5Ember")
		d.Tick(tx, 1)
		d.Tick(tx, 2)
		d.SetNameTag("§5Cinder")
		d.Tick(tx, 3)
		d.Tick(tx, 4)
		if want := []string{"Ender Dragon", "§5Ember", "§5Cinder"}; !slices.Equal(viewer.titles, want) {
			t.Fatalf("boss-bar titles = %q, want %q", viewer.titles, want)
		}
	})
}

type dragonInvisiblePlayer struct {
	*pushPlayerStub
	armour *inventory.Armour
}

func (*dragonInvisiblePlayer) Invisible() bool             { return true }
func (p *dragonInvisiblePlayer) Armour() *inventory.Armour { return p.armour }

type dragonInvisiblePlayerType struct{ pushPlayerStubType }

func (t dragonInvisiblePlayerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	p := t.pushPlayerStubType.Open(tx, h, data).(*pushPlayerStub)
	return &dragonInvisiblePlayer{p, inventory.NewArmour(nil)}
}

func dragonBenchmarkWorld(b *testing.B) *world.World {
	w := world.Config{Dim: world.End, Seed: 19, Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	b.Cleanup(func() { _ = w.Close() })
	return w
}

// BenchmarkEnderDragonTick times the full entity tick with a bound fight.
// Keep the flight origin and scanning timer steady so no phase changes.
func BenchmarkEnderDragonTick(b *testing.B) {
	for _, tc := range []struct {
		name      string
		phase     dragonPhase
		named     bool
		invisible bool
	}{
		{"HoldingPattern", dragonHoldingPattern, false, false},
		{"HoldingPatternNamed", dragonHoldingPattern, true, false},
		{"SittingScanning", dragonSittingScanning, false, false},
		{"SittingScanningDistantInvisible", dragonSittingScanning, false, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := dragonBenchmarkWorld(b)
			<-w.Exec(func(tx *world.Tx) {
				*tx.RegionRandom() = vanilla.NewLegacyRandom(19)
				pos := mgl64.Vec3{.5, 80, .5}
				tx.Block(cube.Pos{0, 80, 0})
				f := tx.DragonFight().(*dragonFight)
				opts := world.EntitySpawnOpts{Position: pos}
				d := tx.AddEntity(opts.New(entityEnderDragonType, enderDragonBehaviourConfig{Phase: tc.phase})).(*enderDragon)
				f.bindDragon(d)
				if tc.named {
					d.SetNameTag("§5Ender Dragon")
				}
				ph := &d.behaviour().ph
				if tc.phase == dragonHoldingPattern {
					ph.holdTarget = dragonTarget{mgl64.Vec3{40, 90, 0}, true}
				} else {
					cfg := pushStubConfig{state: &pushStubState{mode: world.GameModeSurvival}}
					opts.Position = pos.Add(mgl64.Vec3{0, 0, 12})
					tx.AddEntity(opts.New(pushPlayerStubType{}, cfg))
					if tc.invisible {
						opts.Position = pos.Add(mgl64.Vec3{48, 0, 0})
						tx.AddEntity(opts.New(dragonInvisiblePlayerType{}, cfg))
					}
				}
				d.Tick(tx, 1)
				tick := int64(2)
				b.ReportAllocs()
				for b.Loop() {
					d.data.Pos, d.data.Vel = pos, mgl64.Vec3{}
					ph.scanTime = 0
					d.Tick(tx, tick)
					tick++
				}
				if d.Phase() != tc.phase || d.behaviour().tickCount != tick-1 {
					b.Fatal("dragon left the benchmark phase or stopped ticking")
				}
			})
		})
	}
}

// BenchmarkDragonFightTick includes the 20-tick player scan and the
// 100-tick crystal scan with one participant and all ten spikes occupied.
func BenchmarkDragonFightTick(b *testing.B) {
	w := dragonBenchmarkWorld(b)
	<-w.Exec(func(tx *world.Tx) {
		for x := -8; x <= 8; x++ {
			for z := -8; z <= 8; z++ {
				tx.Block(cube.Pos{x * 16, 80, z * 16})
			}
		}
		// The loader receives ready chunks after this transaction returns.
		tx.LoadDragonArena(true)
	})
	<-w.Exec(func(tx *world.Tx) {
		f := tx.DragonFight().(*dragonFight)
		f.data.NeedsStateScanning = false
		f.playerScan = 19 // Scan the participant on the first warm-up tick.
		f.createDragon(tx)
		tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(fakeBossBarType{}, fakeBossBarConfig{}))
		for _, spike := range f.spikes {
			pos := mgl64.Vec3{float64(spike.X) + .5, float64(spike.Height) + 1, float64(spike.Z) + .5}
			tx.AddEntity(NewEndCrystal(world.EntitySpawnOpts{Position: pos}, EndCrystalBehaviourConfig{}))
		}
		for range 100 {
			f.Tick(tx)
		}
		if len(f.players) != 1 || f.AliveCrystals() != len(f.spikes) {
			b.Fatalf("arena warm-up got %d players, %d crystals, scan timer %d, ready %v",
				len(f.players), f.AliveCrystals(), f.crystalScan, tx.LoadDragonArena(true))
		}
		b.ReportAllocs()
		for b.Loop() {
			f.Tick(tx)
		}
	})
}
