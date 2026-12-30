package world_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
)

// TestTickStateOfAStuckOwner checks the TickState of a world whose owner is
// held by a transaction: the tick asked for meanwhile runs from when it was
// asked for, until the owner is free and the tick ends; between ticks the
// world is idle.
func TestTickStateOfAStuckOwner(t *testing.T) {
	t.Parallel()
	w := world.Config{Generator: world.NopGenerator{}}.New()
	defer w.Close()
	if s := w.TickState(); !s.Ticking || s.Since.IsZero() {
		t.Fatalf("a new world: %+v, want ticking and made", s)
	}
	for deadline := time.Now().Add(5 * time.Second); w.TickState().Ended.IsZero(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tick loop ended no tick")
		}
	}

	release, held := make(chan struct{}), make(chan struct{})
	w.Do(func(*world.Tx) {
		close(held)
		<-release
	})
	<-held
	var stuck world.TickState
	var observedAt time.Time
waitStuck:
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s := w.TickState()
		switch {
		case !s.Running:
			stuck = world.TickState{}
		case !stuck.Running || !s.Started.Equal(stuck.Started):
			stuck, observedAt = s, time.Now()
		case time.Since(observedAt) >= 200*time.Millisecond:
			break waitStuck
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("held owner: no tick stayed running for 200ms (last: %+v)", s)
		}
	}
	close(release)

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		s := w.TickState()
		if !s.Running && s.Ended.After(stuck.Started) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the tick did not end once the owner was free: %+v", s)
		}
	}

	sync := world.Config{Synchronous: true}.New()
	defer sync.Close()
	if sync.TickState().Ticking {
		t.Error("a Synchronous world ticks on its own")
	}
}
