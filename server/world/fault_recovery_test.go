package world

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

func TestFaultQuarantineOwnsItsStack(t *testing.T) {
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{Fault: func(f Fault) {
		if f.World.QuarantinedCount() != 1 {
			t.Error("hook ran before the quarantine was visible")
		}
		f.Stack[0] = 'x'
	}})
	f := Fault{Kind: FaultRandomTick, Type: "test:block", Stack: []byte("stack"), Count: FaultLimit, Quarantined: true}
	w.reportFault(f, quarantineKey{name: f.Type})
	q := w.Quarantined()
	if len(q) != 1 {
		t.Fatalf("got %d quarantines, want 1", len(q))
	}
	if string(q[0].Stack) != "stack" {
		t.Errorf("fault hook changed the stored stack to %q", q[0].Stack)
	}
	q[0].Stack[1] = 'y'
	if got := string(w.Quarantined()[0].Stack); got != "stack" {
		t.Errorf("caller changed the stored stack to %q", got)
	}
}

func TestFaultConcurrentReporting(t *testing.T) {
	rec := newFaultRecorder()
	var reports, fatals atomic.Int32
	w := faultTestWorld(t, rec, &fakeClock{}, Config{
		Fault: func(f Fault) {
			reports.Add(1)
			_ = f.World.Quarantined()
		},
		Fatal: func(Fault) { fatals.Add(1) },
	})
	const workers = 12
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			h := NewEntity(testEntityType{}, testEntityConfig{})
			h.state = &entityState{}
			for tick := range int64(FaultLimit) {
				w.blameEntity(nil, tick, h, Fault{Kind: FaultEntity, Type: h.typeID, Entity: h, Pos: cube.Pos{i}})
			}
			w.fail(Fault{Type: "test:failure"})
		})
	}
	wg.Wait()
	if n := reports.Load(); n != workers*FaultLimit || fatals.Load() != 1 {
		t.Fatalf("reports=%d fatals=%d, want %d and 1", n, fatals.Load(), workers*FaultLimit)
	}
	if q := w.Quarantined(); len(q) != workers || w.QuarantinedCount() != workers {
		t.Fatalf("quarantined %d offenders, want %d", len(q), workers)
	} else {
		for i, f := range q {
			if f.Pos[0] != i || f.Count != FaultLimit {
				t.Errorf("quarantine %d has position %v and count %d", i, f.Pos, f.Count)
			}
		}
	}
	key := faultLogKey{kind: FaultEntity, typ: (testEntityType{}).EncodeEntity()}
	if n := w.faults.entries[key].suppressed; n != workers*FaultLimit-1 {
		t.Errorf("suppressed %d reports, want %d", n, workers*FaultLimit-1)
	}
}

func TestFaultActOnDoesNotBlameReinsertedEntity(t *testing.T) {
	var sink faultSink
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{Fault: sink.fault})
	h := NewEntity(testEntityType{}, testEntityConfig{})
	<-w.Exec(func(tx *Tx) {
		e := tx.AddEntity(h)
		tx.ActOn(e, func() {
			e = tx.AddEntity(tx.RemoveEntity(e))
			panic(expectedPanic("previous membership"))
		})
		for range FaultLimit - 1 {
			tx.ActOn(e, func() { panic(expectedPanic("new membership")) })
		}
		if !tx.ActOn(e, func() {}) || w.QuarantinedCount() != 0 {
			t.Error("the previous membership counted towards quarantine")
		}
		tx.ActOn(e, func() { panic(expectedPanic("new membership")) })
		if w.QuarantinedCount() != 1 || tx.ActOn(e, func() { t.Error("acted on quarantined entity") }) {
			t.Error("the new membership was not quarantined at the limit")
		}
		e = tx.AddEntity(tx.RemoveEntity(e))
		if w.QuarantinedCount() != 0 || !tx.ActOn(e, func() {}) {
			t.Error("removal and re-entry did not clear quarantine")
		}
	})
	faults := sink.all(FaultEntity)
	if len(faults) != FaultLimit+1 || faults[0].Count != 0 || faults[1].Count != 1 {
		t.Fatalf("expected one uncounted panic and %d counted panics, got %d faults", FaultLimit, len(faults))
	}
}

func TestFaultSubsystemCountsDistinctConsecutiveTicks(t *testing.T) {
	var counts []int
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{Fault: func(f Fault) { counts = append(counts, f.Count) }})
	for _, tick := range []int64{7, 8, 8, 9, 11, 10} {
		w.step(nil, tick, "test", func(*Tx) { panic(expectedPanic("subsystem")) })
	}
	if !slices.Equal(counts, []int{1, 2, 2, 3, 1, 1}) {
		t.Fatalf("subsystem counts = %v, want [1 2 2 3 1 1]", counts)
	}
}

func TestFaultCallbackPanicDoesNotEscapeRecovery(t *testing.T) {
	rec := newFaultRecorder()
	var reports, fatals int
	w := faultTestWorld(t, rec, nil, Config{
		Fault: func(Fault) {
			reports++
			panic(expectedPanic("fault hook"))
		},
		Fatal: func(Fault) {
			fatals++
			panic(expectedPanic("fatal hook"))
		},
	})
	for _, name := range []string{"Fault", "Fatal"} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("Config.%s panic escaped recovery: %v", name, r)
				}
			}()
			for range 2 {
				if name == "Fault" {
					w.step(nil, 1, "test", func(*Tx) { panic(expectedPanic("original")) })
				} else {
					w.fail(Fault{Type: "test"})
				}
			}
			for _, line := range rec.errors() {
				if attr(line, "type") == "Config."+name && strings.Contains(attr(line, "stack"), "fault_recovery_test.go") {
					return
				}
			}
			t.Errorf("missing callback panic and stack for Config.%s", name)
		})
	}
	if reports != 2 || fatals != 1 || !w.Failed() {
		t.Fatalf("reports=%d fatals=%d failed=%v, want 2, 1, true", reports, fatals, w.Failed())
	}
}

type faultNameBlock struct{ *testTickerBlock }

func (faultNameBlock) EncodeBlock() (string, map[string]any) {
	panic(expectedPanic("broken block name"))
}

func TestFaultBlockEntityNamePanicKeepsOriginalFault(t *testing.T) {
	var sink faultSink
	w := faultTestWorld(t, newFaultRecorder(), nil, Config{Fault: sink.fault})
	pos := cube.Pos{1, 32, 1}
	c := &Column{BlockEntities: map[cube.Pos]Block{pos: faultNameBlock{}}}
	cp := chunkPosFromBlockPos(pos)
	w.chunks[cp] = c
	defer delete(w.chunks, cp)
	ref := c.newTickerBlockEntityRef(pos)
	for tick := range int64(FaultLimit) {
		w.blockEntityPanicked(tick, ref, expectedPanic("original tick"))
	}
	q := w.Quarantined()
	if len(q) != 1 || q[0].Value != expectedPanic("original tick") || q[0].Type != "world.faultNameBlock" {
		t.Fatalf("quarantine did not preserve the original tick panic and fallback type")
	}
	next := c.newTickerBlockEntityRef(pos)
	w.blockEntityPanicked(FaultLimit, next, expectedPanic("replacement"))
	if w.QuarantinedCount() != 0 || w.actorQuarantined(c, next) {
		t.Error("replacement inherited the old actor's quarantine")
	}
}
