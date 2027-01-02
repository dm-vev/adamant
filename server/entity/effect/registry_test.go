package effect

import (
	"maps"
	"math"
	"sync"
	"testing"
)

type registryTestType struct {
	Type
	key any
}

func TestEffectRegistrySnapshot(t *testing.T) {
	// Restore both directions so repeated test runs see only the built-ins.
	oldEffects, oldIDs := maps.Clone(effects), maps.Clone(effectIds)
	t.Cleanup(func() {
		effectMu.Lock()
		defer effectMu.Unlock()
		effects, effectIds = oldEffects, oldIDs
		publishEffectSnapshotLocked()
	})
	for _, id := range []int{-1, 0, 255, 256, math.MaxInt} {
		a, b := registryTestType{Speed, id}, registryTestType{Poison, id}
		Register(id, a)
		if got, ok := ByID(id); !ok || got != a {
			t.Errorf("ByID(%d) = %v, %v", id, got, ok)
		}
		Register(id, b)
		if _, ok := ID(a); ok {
			t.Errorf("replaced effect still claims ID %d", id)
		}
		if got, ok := ID(b); !ok || got != id {
			t.Errorf("replacement ID = %d, %v", got, ok)
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			e := registryTestType{Speed, i + 100}
			for range 32 {
				Register(i+100, e)
				if got, ok := ByID(i + 100); !ok || got != e {
					t.Errorf("lost effect %d", i)
				}
				if id, ok := ID(e); !ok || id != i+100 {
					t.Errorf("lost ID %d", i)
				}
			}
		})
	}
	wg.Wait()
	for _, invalid := range []Type{nil, registryTestType{Speed, []int{1}}} {
		Register(1, invalid)
		if got, ok := ByID(1); !ok || got != Speed {
			t.Error("invalid registration overwrote speed")
		}
		if _, ok := ID(invalid); ok {
			t.Error("invalid effect has an ID")
		}
		if _, ok := Name(invalid); ok {
			t.Error("invalid effect has a name")
		}
	}
}
