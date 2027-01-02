package overworld

import (
	"slices"
	"testing"
)

func TestTreePositionSetReuse(t *testing.T) {
	// These positions collide at the starting capacity and separate over
	// multiple resizes. Releasing with live nodes must be safe too.
	var set treePositionSet
	defer set.release()
	for _, n := range []int{97, 1, 13, 12, 49} {
		positions := make([]featurePos, n)
		for i := range positions {
			p := featurePos{int32(i * 16), -23, -1}
			positions[i] = p
			if !set.add(p) || set.add(p) {
				t.Fatalf("position %v was missing or duplicated", p)
			}
		}
		want := vegetationPatchHashSetOrder(positions)
		if got := set.appendOrdered(nil); !slices.Equal(got, want) {
			t.Fatalf("bucket order changed after inserting %d positions", n)
		}
		for i, p := range want {
			got, ok := set.popFirst()
			if !ok || got != p {
				t.Fatalf("pop %d of %d = %v, %v, want %v", i, n, got, ok, p)
			}
		}
		if _, ok := set.popFirst(); ok || !set.add(want[0]) {
			t.Fatal("drained set did not allow reinsertion")
		}
		set.release()
		if set.arena != nil || set.size != 0 {
			t.Fatal("released set retained an arena or live positions")
		}
	}
}

func TestTreePositionArenaReset(t *testing.T) {
	// Exercise the same storage directly. sync.Pool may discard it at any GC.
	var set treePositionSet
	defer set.release()
	for i := range 100 {
		set.add(featurePos{x: int32(i)})
	}
	a := set.arena
	a.reset()
	if len(a.nodes) != 0 || len(a.heads) != 16 || len(a.tails) != 16 {
		t.Fatal("resized arena did not return to the initial Java table size")
	}
	for i := range a.heads {
		if a.heads[i] != -1 || a.tails[i] != -1 {
			t.Fatalf("bucket %d still points into the old node array", i)
		}
	}
	if !a.reusable() {
		t.Fatal("ordinary tree arena was discarded")
	}
}

func TestTreePositionArenaHighWater(t *testing.T) {
	for _, a := range []treePosArena{
		{nodes: make([]treePosNode, 0, maxPooledTreeNodes+1)},
		{heads: make([]int32, 16, maxPooledTreeBuckets+1)},
		{tails: make([]int32, 16, maxPooledTreeBuckets+1)},
		{altHeads: make([]int32, 16, maxPooledTreeBuckets+1)},
		{altTails: make([]int32, 16, maxPooledTreeBuckets+1)},
	} {
		if a.reusable() {
			t.Fatal("oversized arena would return to the pool")
		}
	}
}

func TestTreePositionArenaDrainedBurst(t *testing.T) {
	var set treePositionSet
	// Grow the table past its maximum pooled size, then drain it completely.
	for i := range maxPooledTreeBuckets {
		set.add(featurePos{x: int32(i)})
	}
	for range maxPooledTreeBuckets {
		if _, ok := set.popFirst(); !ok {
			t.Fatal("burst lost positions")
		}
	}
	if set.size != 0 || set.arena.reusable() {
		t.Fatal("draining an oversized table made it eligible for pooling")
	}
	set.release()
	// The node array can grow independently when a small queue churns.
	for range maxPooledTreeNodes + 1 {
		set.add(featurePos{})
		set.popFirst()
	}
	if set.bucketLen != initialTreeBuckets || set.arena.reusable() {
		t.Fatal("oversized node storage in a small table would be pooled")
	}
	set.release()
}
