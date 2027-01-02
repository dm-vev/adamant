package block

import (
	"math"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// TestRegisteredBlockHashes checks both halves of Hash before and after the
// registry packs them. TestRegistrationOrder pins the resulting values by ID.
func TestRegisteredBlockHashes(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	width := world.DefaultBlockRegistry.BitSize()
	types := make(map[uint64]reflect.Type)
	seen := make(map[uint64]int)
	for id, b := range world.Blocks() {
		base, state := b.Hash()
		if base2, state2 := b.Hash(); base != base2 || state != state2 {
			t.Fatalf("unstable hash for %T at ID %d: (%d, %d) then (%d, %d)", b, id, base, state, base2, state2)
		}
		// The registry looks up these placeholders by encoded state instead.
		if state == math.MaxUint64 {
			continue
		}
		if prev, ok := types[base]; ok && prev != reflect.TypeOf(b) {
			t.Fatalf("base hash %d shared by %v and %T", base, prev, b)
		}
		types[base] = reflect.TypeOf(b)
		packed := world.BlockHash(b)
		if packed>>width != state || packed&((1<<width)-1) != base {
			t.Fatalf("hash for %T at ID %d lost bits: (%d, %d) packed as %d", b, id, base, state, packed)
		}
		if prev, ok := seen[packed]; ok {
			t.Fatalf("hash %d shared by IDs %d and %d (%T)", packed, prev, id, b)
		}
		seen[packed] = id
	}
	t.Logf("%d unique hashes across %d block types", len(seen), len(types))
}

func TestNextHash(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	// NextHash allocates package-wide IDs during initialisation. Keep this
	// test sequential and return the two unused IDs before other tests run.
	before := customBlockBase
	t.Cleanup(func() { customBlockBase = before })
	first, second := NextHash(), NextHash()
	width := world.DefaultBlockRegistry.BitSize()
	if first != before+1 || second != first+1 || first < hashCustomBlockBase || second>>width != 0 {
		t.Fatalf("NextHash after %d returned %d, %d (dynamic bases start at %d, width %d)", before, first, second, hashCustomBlockBase, width)
	}
	for _, b := range world.Blocks() {
		if base, state := b.Hash(); state != math.MaxUint64 && base >= first {
			t.Fatalf("registered %T base %d overlaps the free range starting at %d", b, base, first)
		}
	}
	t.Logf("next bases %d and %d fit in %d bits", first, second, width)
}

// Generate combinations independently of allDoors so a missing permutation
// can't hide a collision between the facing and the three door flags.
func TestWoodDoorHashCombinations(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	seen := make(map[uint64]WoodDoor)
	for _, wood := range WoodTypes() {
		for _, facing := range cube.Directions() {
			for flags := range 8 {
				d := WoodDoor{Wood: wood, Facing: facing, Open: flags&1 != 0, Top: flags&2 != 0, Right: flags&4 != 0}
				h := world.BlockHash(d)
				if prev, ok := seen[h]; ok {
					t.Fatalf("hash %d shared by %+v and %+v", h, prev, d)
				}
				seen[h] = d
				if got, ok := world.BlockByName(d.EncodeBlock()); !ok || got != d {
					t.Fatalf("door %+v looked up as %+v", d, got)
				}
			}
		}
	}
}

func TestScaffoldingHashLayout(t *testing.T) {
	for distance := range scaffoldingMaxDistance + 1 {
		for _, bottom := range []bool{false, true} {
			s := Scaffolding{Distance: distance, Bottom: bottom}
			want := uint64(distance)
			if bottom {
				want |= 1 << 4
			}
			if base, state := s.Hash(); base != hashScaffolding || state != want {
				t.Fatalf("hash of %+v = (%d, %d), want (%d, %d)", s, base, state, hashScaffolding, want)
			}
		}
	}
}
