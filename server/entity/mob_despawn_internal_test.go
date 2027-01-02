package entity

import (
	"fmt"
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func addDespawnPlayer(tx *world.Tx, x float64) *pushPlayerStub {
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, 0}}
	return tx.AddEntity(opts.New(pushPlayerStubType{}, pushStubConfig{state: &pushStubState{mode: world.GameModeSurvival}})).(*pushPlayerStub)
}

func checkDespawnPlayerID(t *testing.T, tx *world.Tx, want int64) {
	t.Helper()
	last := tx.Local(despawnPlayerKey{}, func() any { return new(int64) }).(*int64)
	if *last != want {
		t.Errorf("cached player ID = %d, want %d", *last, want)
	}
}

func TestDespawnWarmCacheDistancesAndIdleRoll(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyNormal)
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		player := addDespawnPlayer(tx, 0)
		warmup := tx.AddEntity(NewHusk(opts)).(*Husk)
		inside, outside := math.Nextafter(32, 0), math.Nextafter(32, 33)
		for _, tc := range []struct {
			distance            float64
			idle, wantIdle      int
			persistent, discard bool
		}{
			{inside, 0, 0, false, false},
			{32, 0, 0, false, false},
			{outside, 0, 0, false, false},
			{inside, 1, 0, false, false},
			{32, 1, 1, false, false},
			{outside, 600, 600, false, false},
			{inside, 601, 0, false, false},
			{32, 601, 601, false, false},
			{outside, 601, 601, false, true},
			{128, 0, 0, false, false},
			{128, 600, 600, false, false},
			{math.Nextafter(128, 129), 0, 0, false, true},
			{math.Nextafter(128, 129), 601, 601, false, true},
			{inside, 601, 0, true, false},
			{32, 601, 601, true, false},
			{129, 601, 601, true, false},
		} {
			if warmup.DespawnCheck(tx) {
				t.Error("warmup husk despawned")
			}
			checkDespawnPlayerID(t, tx, player.H().UniqueID())
			opts.Position[0] = tc.distance
			mob := tx.AddEntity(NewHusk(opts)).(*Husk)
			ai := mob.MobAI()
			ai.noActionTime = tc.idle
			mob.SetPersistenceRequired(tc.persistent)
			// The first nextInt(800) is zero. Even a close player must
			// consume this draw before resetting a long idle timer.
			r := vanilla.NewLegacyRandom(923)
			ai.random = &r
			want := r
			if !tc.persistent && tc.idle > 600 && tc.distance <= 128 {
				want.NextInt(800)
			}
			if got := mob.DespawnCheck(tx); got != tc.discard || ai.noActionTime != tc.wantIdle || r.State() != want.State() {
				t.Errorf("%+v: discarded=%v, idle=%d, RNG matches=%v", tc, got, ai.noActionTime, r.State() == want.State())
			}
		}
		for _, dist := range []float64{64, math.Nextafter(64, 65)} {
			opts.Position[0] = dist
			cod := tx.AddEntity(NewCod(opts)).(interface{ DespawnCheck(*world.Tx) bool })
			if got := cod.DespawnCheck(tx); got != (dist > 64) {
				t.Errorf("cod at %g blocks: discarded=%v", dist, got)
			}
		}
	})
}

func TestDespawnRechecksPlayers(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyNormal)
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		check := func(label string, idle int, discard bool) {
			mob := tx.AddEntity(NewHusk(opts)).(*Husk)
			mob.MobAI().noActionTime = idle
			if got := mob.DespawnCheck(tx); got != discard || !got && mob.MobAI().noActionTime != 0 {
				t.Errorf("%s: discarded=%v, idle=%d", label, got, mob.MobAI().noActionTime)
			}
		}
		check("empty world", 0, false)
		first := addDespawnPlayer(tx, 64)
		check("within 128", 0, false)
		checkDespawnPlayerID(t, tx, first.H().UniqueID())
		second := addDespawnPlayer(tx, 16)
		check("closer player joined", 10, false)
		checkDespawnPlayerID(t, tx, second.H().UniqueID())
		first.Teleport(mgl64.Vec3{150, 64, 0})
		tx.PlayerMoved()
		second.state.mode = world.GameModeSpectator
		check("nearby player became spectator", 0, true)
		checkDespawnPlayerID(t, tx, 0)
		second.state.mode = world.GameModeSurvival
		check("survival again", 0, false)
		checkDespawnPlayerID(t, tx, second.H().UniqueID())
		second.Teleport(mgl64.Vec3{140, 64, 0})
		tx.PlayerMoved()
		check("moved out of range", 0, true)
		third := addDespawnPlayer(tx, 10)
		check("replacement", 0, false)
		checkDespawnPlayerID(t, tx, third.H().UniqueID())
		tx.RemoveEntity(third)
		check("removed", 0, true)
		checkDespawnPlayerID(t, tx, 0)
	})
}

// A second player can enter the inner radius between two checks on the
// same worker. The cached ID survives the transaction, its old view does not.
func TestDespawnWarmCacheFindsCloserPlayer(t *testing.T) {
	for _, change := range []string{"at 32", "spectator", "removed", "beyond 128", "ID reused by cow"} {
		for _, idle := range []int{0, 601} {
			t.Run(fmt.Sprintf("%s/idle=%d", change, idle), func(t *testing.T) {
				testDespawnCloserPlayer(t, change, idle)
			})
		}
	}
}

func testDespawnCloserPlayer(t *testing.T, change string, idle int) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyNormal)
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
	var cached, incoming *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		cached = addDespawnPlayer(tx, 16).H()
		incoming = addDespawnPlayer(tx, 150).H()
		if tx.AddEntity(NewHusk(opts)).(*Husk).DespawnCheck(tx) {
			t.Error("warmup husk despawned")
		}
	})
	<-w.Exec(func(tx *world.Tx) {
		checkDespawnPlayerID(t, tx, cached.UniqueID())
		first, _ := cached.Entity(tx)
		second, _ := incoming.Entity(tx)
		switch change {
		case "at 32":
			first.(*pushPlayerStub).Teleport(mgl64.Vec3{32, 64, 0})
		case "spectator":
			first.(*pushPlayerStub).state.mode = world.GameModeSpectator
		case "removed":
			tx.RemoveEntity(first)
		case "beyond 128":
			first.(*pushPlayerStub).Teleport(mgl64.Vec3{math.Nextafter(128, 129), 64, 0})
		case "ID reused by cow":
			tx.RemoveEntity(first)
			tx.AddEntity(NewCow(world.EntitySpawnOpts{ID: cached.UUID(), Position: opts.Position}))
		}
		second.(*pushPlayerStub).Teleport(mgl64.Vec3{math.Nextafter(32, 0), 64, 0})
		tx.PlayerMoved()
		// A zero timer needs no closer search when the first player
		// is exactly 32 blocks away. A positive timer does.
		mob := tx.AddEntity(NewHusk(opts)).(*Husk)
		ai := mob.MobAI()
		ai.noActionTime = idle
		r := vanilla.NewLegacyRandom(923)
		ai.random = &r
		want := r
		if idle > 600 {
			want.NextInt(800)
		}
		if got := mob.DespawnCheck(tx); got || ai.noActionTime != 0 || r.State() != want.State() {
			t.Errorf("idle %d: discarded=%v, idle=%d, RNG matches=%v", idle, got, ai.noActionTime, r.State() == want.State())
		}
		if change == "at 32" && idle == 0 {
			checkDespawnPlayerID(t, tx, cached.UniqueID())
		} else {
			checkDespawnPlayerID(t, tx, incoming.UniqueID())
		}
	})
}
