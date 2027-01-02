package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestWardenAngerConversionOrderAndDecay(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// More suspects can unload while the saved ones are still absent.
		const n = maxWardenSuspects + 3
		a := newAngerManagement(nil)
		for i := n; i > 0; i-- {
			a.byUUID[uuid.UUID{15: byte(i)}] = 3
		}
		// Two equally angry suspects return in reverse UUID order.
		for _, id := range []uuid.UUID{{15: n}, {15: 1}} {
			tx.AddEntity(NewCow(world.EntitySpawnOpts{ID: id, Position: mgl64.Vec3{.5, 64, .5}}))
		}
		a.conversionDelay = 1
		random := vanilla.NewXoroshiroRandom(11)
		for anger := 2; anger >= 0; anger-- {
			a.tick(tx, &random, func(world.Entity) bool { return true })
			var want []wardenSavedAnger
			if anger > 0 {
				want = append(want, wardenSavedAnger{uuid.UUID{15: 1}, anger}, wardenSavedAnger{uuid.UUID{15: n}, anger})
				for i := 2; i < n; i++ {
					want = append(want, wardenSavedAnger{uuid.UUID{15: byte(i)}, anger})
				}
			}
			if a.highestAnger != anger || !slices.Equal(a.saved(), want) {
				t.Errorf("incorrect suspect order or decay at anger %d (highest %d, live %d, unloaded %d)", anger, a.highestAnger, len(a.suspects), len(a.byUUID))
			}
		}
	})
}

func TestWardenSensorPlayerPriority(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		opts := func(x float64) world.EntitySpawnOpts {
			return world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}}
		}
		wd := tx.AddEntity(NewWarden(opts(.5))).(*warden)
		s := wd.state()
		s.ai.FollowRange = 24
		m := s.ai.Mob(wd.Ent, wd)
		cow := tx.AddEntity(NewCow(opts(2)))
		tx.AddEntity(opts(3).New(pushPlayerStubType{}, pushStubConfig{state: &pushStubState{mode: world.GameModeCreative}}))
		player := &pushStubState{mode: world.GameModeSurvival}
		p := tx.AddEntity(opts(5).New(pushPlayerStubType{}, pushStubConfig{state: player}))

		check := func(want world.Entity) {
			t.Helper()
			wardenEntitySensor{}.doTick(m, s.br)
			if got := s.br.entity(m, memNearestAttackable); got != want {
				t.Errorf("nearest attackable = %T, want %T", got, want)
			}
		}
		check(p)
		player.mode = world.GameModeSpectator
		check(cow)
		_ = tx.RemoveEntity(cow).Close()
		check(nil)
	})
}

func TestWardenIncreaseAngerUsesByUUIDBeforeEviction(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		a := newAngerManagement(nil)
		for range maxWardenSuspects {
			h := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).H()
			a.suspects = append(a.suspects, &angerSuspect{h: h, anger: 50})
		}
		candidate := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}}))
		a.byUUID[candidate.H().UUID()] = 40
		got := a.increaseAnger(candidate, 20)
		if got != 60 {
			t.Fatalf("increaseAnger=%d, want 60 (40 from byUUID + 20 should evict 50)", got)
		}
		if len(a.suspects) != maxWardenSuspects {
			t.Fatalf("suspects len=%d, want %d", len(a.suspects), maxWardenSuspects)
		}
	})
}

func TestWardenEvictionUsesSortOrder(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		var a angerManagement
		for range maxWardenSuspects {
			c := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
			a.increaseAnger(c, 50)
		}
		// Below the anger threshold, a player outranks a mob with higher anger.
		playerHandle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(testPlayerType{}, emptyEntityConfig{})
		last := a.suspects[len(a.suspects)-1]
		cand := &angerSuspect{h: playerHandle, anger: 10}
		if compareAngerSuspect(cand, last) >= 0 {
			t.Fatalf("expected player(10) to outrank cow(50) in compareAngerSuspect")
		}
		_ = playerHandle.Close()
	})
}
