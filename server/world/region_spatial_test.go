package world

import (
	"math"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRegionOwnerAtChunkLimits(t *testing.T) {
	var w World
	r := &region{}
	for _, pos := range []ChunkPos{
		{math.MinInt32, math.MaxInt32}, {math.MaxInt32, math.MinInt32},
		{math.MinInt32 + 1, -1}, {0, math.MaxInt32 - 1},
	} {
		w.regions.cells = map[regionCellPos]*region{regionCellOf(pos): r}
		if w.regionOwner(pos) != r {
			t.Errorf("cell lost ownership of its own column at %v", pos)
		}
		if w.regionOwner(ChunkPos{^pos[0], ^pos[1]}) != nil {
			t.Errorf("ownership wrapped around the grid at %v", pos)
		}
	}
}

func TestRegionGroupsPreserveInputOrder(t *testing.T) {
	// The last column bridges two cells diagonally. The first occurrence
	// determines group order, and a duplicate stays in its input slot.
	a, b := columnRef{pos: ChunkPos{4, 4}}, columnRef{pos: ChunkPos{-4, -4}}
	c, d := columnRef{pos: ChunkPos{40, 0}}, columnRef{pos: ChunkPos{0, 0}}
	groups := regionsOf([]columnRef{a, c, b, a, d})
	if len(groups) != 2 || !slices.Equal(groups[0], []columnRef{a, b, a, d}) || !slices.Equal(groups[1], []columnRef{c}) {
		t.Fatalf("unexpected groups or iteration order: %v", groups)
	}
	groups[0] = append(groups[0], d)
	if groups[1][0] != c {
		t.Fatal("appending to a group overwrote a neighbouring group")
	}
}

func TestRegionEntityIterationDuringMutation(t *testing.T) {
	w := Config{Synchronous: true, Regions: true}.New()
	defer w.Close()
	<-w.Exec(func(owner *Tx) {
		pos := ChunkPos{-1, 0}
		col := owner.chunk(pos)
		r := &region{columns: map[ChunkPos]*Column{pos: col}}
		r.tx = &Tx{w: w, region: r}
		add := func(tx *Tx, x float64) Entity {
			return tx.AddEntity(EntitySpawnOpts{Position: mgl64.Vec3{x, 64, 1}}.New(testEntityType{}, testEntityConfig{}))
		}
		first, second, last := add(owner, -16), add(owner, -8), add(owner, -1)
		box := cube.Box(-17, 63, 0, 0, 65, 2)
		var added Entity
		var got []*EntityHandle
		for e := range r.tx.EntitiesWithin(box) {
			got = append(got, e.H())
			if e.H() == first.H() {
				r.tx.RemoveEntity(second)
				added = add(r.tx, -4)
			}
		}
		if !slices.Equal(got, []*EntityHandle{first.H(), last.H()}) {
			t.Fatalf("iterator revisited, skipped or included a mutated entry: got %d entities", len(got))
		}
		got = got[:0]
		for e := range r.tx.EntitiesOfTypesWithin(box, []string{testEntityType{}.EncodeEntity()}) {
			got = append(got, e.H())
		}
		if len(got) != 3 || !slices.Contains(got, first.H()) || !slices.Contains(got, last.H()) || !slices.Contains(got, added.H()) {
			t.Error("subsequent typed lookup did not observe the updated column")
		}
		for range r.tx.EntitiesWithin(box) {
			break
		}
		if col.entityIterators != 0 || r.locked != 0 {
			t.Error("early return left a column iteration or a shared lock active")
		}
		for _, work := range r.deferred {
			work.f(owner)
		}
	})
}

func BenchmarkRegionOwner(b *testing.B) {
	var w World
	w.regions.cells = make(map[regionCellPos]*region)
	var positions [256]ChunkPos
	for i := range positions {
		positions[i] = ChunkPos{int32(i%16 - 8), int32(i/16 - 8)}
		if i%3 == 0 {
			w.regions.cells[regionCellPos{int32(i%16 - 8), int32(i/16 - 8)}] = &region{}
		}
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		w.regionOwner(positions[i&255])
		i++
	}
}

func BenchmarkRegionGroups(b *testing.B) {
	for _, tc := range []struct {
		name  string
		count int
		step  int32
	}{
		{"small", 4, 1},
		{"packed", 128, 1},
		{"dense", 128, regionCell},
		{"isolated", 128, regionCell * 2},
	} {
		b.Run(tc.name, func(b *testing.B) {
			refs := make([]columnRef, tc.count)
			for i := range refs {
				refs[i].pos = ChunkPos{int32(i%16-8) * tc.step, int32(i/16-4) * tc.step}
			}
			b.ReportAllocs()
			for b.Loop() {
				regionsOf(refs)
			}
		})
	}
}
