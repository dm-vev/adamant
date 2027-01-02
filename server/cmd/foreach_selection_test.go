package cmd

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestForEachEmptySelection(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	src := testSource{}
	invalid, err := ParseEntities("@e[limit=0]", src)
	if err == nil {
		t.Fatal("accepted a zero selector limit")
	}
	self, err := ParseEntities("@s", src)
	if err != nil {
		t.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		for _, tc := range []struct {
			name string
			sel  Selector
			src  Source
			tx   *world.Tx
		}{
			{"nil", nil, src, tx},
			{"nil players pointer", (*Players)(nil), src, tx},
			{"nil player pointer", (*OnePlayer)(nil), src, tx},
			{"nil entities pointer", (*Entities)(nil), src, tx},
			{"nil entity pointer", (*OneEntity)(nil), src, tx},
			{"zero", Players{}, src, tx},
			{"parse error", invalid, src, tx},
			{"no world", self, src, nil},
			{"no executor", self, WithContext(src, ExecutionContext{World: w}), tx},
		} {
			calls := 0
			ForEach(tc.src, &Output{}, tc.tx, tc.sel, func(*world.Tx, Target) int {
				t.Errorf("%s: unexpected effect", tc.name)
				return 1
			}, func(_ Source, _ *Output, got *world.Tx, rs []Result[int]) {
				calls++
				if got != tc.tx || len(rs) != 0 {
					t.Errorf("%s: expected empty results in the original transaction, got %v", tc.name, rs)
				}
			})
			if calls != 1 {
				t.Errorf("%s: then called %d times, want 1", tc.name, calls)
			}
		}
	})
}

// A missing argument fails before Run. A quoted empty name reaches
// ForEach, which must leave every player untouched.
func TestForEachEmptyPlayerArgument(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	var ran int
	command := New("seltest", "", nil, selectorParamCmd{ran: &ran})
	<-w.Exec(func(tx *world.Tx) {
		for range 2 {
			tx.AddEntity(world.EntitySpawnOpts{}.New(selectorEntityType{"minecraft:player"}, selectorEntityConfig{}))
		}
		missing := &Output{}
		command.Execute("", testSource{out: missing}, tx)
		if ran != 0 || missing.ErrorCount() == 0 {
			t.Errorf("missing argument: runs = %d, errors = %v", ran, missing.Errors())
		}
		quoted := &Output{}
		command.Execute(`""`, testSource{out: quoted}, tx)
		msgs := quoted.Messages()
		if ran != 1 || !quoted.Success() || len(msgs) != 1 || msgs[0].String() != "matched 0" {
			t.Errorf("quoted empty argument: runs = %d, messages = %v, errors = %v", ran, msgs, quoted.Errors())
		}
		all := &Output{}
		command.Execute("@a", testSource{out: all}, tx)
		if msgs := all.Messages(); !all.Success() || len(msgs) != 1 || msgs[0].String() != "matched 2" {
			t.Errorf("@a: messages = %v, errors = %v", msgs, all.Errors())
		}
	})
}

func TestForEachCrossWorldOrder(t *testing.T) {
	local := world.Config{Dim: world.Nether, RandomTickSpeed: -1}.New()
	remote := world.Config{RandomTickSpeed: -1}.New()
	defer local.Close()
	defer remote.Close()
	spawn := func(w *world.World, id string, x float64) *world.EntityHandle {
		h := world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, 0}}.New(selectorEntityType{id}, selectorEntityConfig{})
		<-w.Exec(func(tx *world.Tx) { tx.AddEntity(h) })
		return h
	}
	spawn(local, "minecraft:zombie", 1)
	left := spawn(local, "minecraft:player", -2)
	right := spawn(remote, "minecraft:player", 2)
	far := spawn(remote, "minecraft:player", 6)
	prev, _ := installedWorlds()
	defer SetWorlds(prev)
	SetWorlds(stubWorlds{
		worlds: []*world.World{remote, local},
		online: []*world.EntityHandle{left, far, right},
	})

	// Equal distances break ties by world order for entities and join order for players.
	for _, tc := range []struct {
		text string
		want []int
	}{
		{"@a", []int{-2, 6, 2}},
		{"@a[sort=furthest,limit=2]", []int{6, -2}},
		{"@e[type=!zombie,sort=nearest,limit=2]", []int{2, -2}},
		{"@e[type=cow,limit=1]", nil},
	} {
		t.Run(tc.text, func(t *testing.T) {
			src := newDeferSource()
			sel, err := ParseEntities(tc.text, src)
			if err != nil {
				t.Fatal(err)
			}
			var effects atomic.Int32
			var got []int
			var callbacks int
			out := &Output{}
			<-local.Exec(func(tx *world.Tx) {
				ForEach(src, out, tx, sel, func(tx *world.Tx, target Target) int {
					effects.Add(1)
					if target.(world.Entity).H().World() != tx.World() {
						t.Error("effect ran outside the target's world")
					}
					return int(target.Position()[0])
				}, func(_ Source, _ *Output, tx *world.Tx, rs []Result[int]) {
					callbacks++
					if tx.World() != local {
						t.Error("then ran outside the source world")
					}
					for _, r := range rs {
						got = append(got, r.Value)
					}
				})
			})
			select {
			case <-src.doneCh:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for deferred output")
			}
			if callbacks != 1 || src.count() != 1 || out.ErrorCount() != 0 {
				t.Fatalf("callbacks = %d, outputs = %d, errors = %v", callbacks, src.count(), out.Errors())
			}
			if !slices.Equal(got, tc.want) || int(effects.Load()) != len(tc.want) {
				t.Errorf("results = %v, effects = %d, want one effect per target in %v", got, effects.Load(), tc.want)
			}
		})
	}
}

func BenchmarkForEachLocalBounded(b *testing.B) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	src := testSource{pos: mgl64.Vec3{0, 64, 0}}
	sel, err := ParseEntities("@e[type=cow,sort=nearest,limit=1]", src)
	if err != nil {
		b.Fatal(err)
	}
	<-w.Exec(func(tx *world.Tx) {
		newSelectorCandidates(tx)
		out := &Output{}
		each := func(_ *world.Tx, target Target) float64 { return target.Position()[0] }
		b.ReportAllocs()
		for b.Loop() {
			ForEach(src, out, tx, sel, each, nil)
		}
	})
}
