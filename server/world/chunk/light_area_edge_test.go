package chunk

import (
	"bytes"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
)

type edgeLightRegistry struct{ testBlockRegistry }

func (edgeLightRegistry) FilteringBlock(rid uint32) uint8 {
	if rid == 1 {
		return 15
	}
	return 0
}

func (edgeLightRegistry) LightBlock(rid uint32) uint8 {
	if rid == 2 {
		return 15
	}
	return 0
}

func TestFillIsolatesChunksUntilSpread(t *testing.T) {
	cs := make([]*Chunk, 4)
	for i := range cs {
		cs[i] = New(edgeLightRegistry{}, cube.Range{-16, 15})
	}
	cs[0].SetBlock(15, -1, 5, 0, 2)
	cs[3].SetBlock(9, 15, 9, 0, 2)
	single := make([]*Chunk, len(cs))
	for i, c := range cs {
		single[i] = c.CloneBlocks()
		LightArea(single[i:i+1], 0, 0).Fill()
	}
	a := LightArea(cs, -2, 3)
	a.Fill()
	for i, c := range cs {
		for j, sub := range c.sub {
			want := single[i].sub[j]
			if !bytes.Equal(sub.skyLight, want.skyLight) || !bytes.Equal(sub.blockLight, want.blockLight) {
				t.Errorf("chunk %d subchunk %d differs from independent fill", i, j)
			}
		}
	}
	if mask := a.Spread(); mask&(1<<1) == 0 || cs[1].SubChunk(-1).BlockLight(0, 15, 5) != 14 {
		t.Errorf("expected level 14 across the west edge of chunk 1 after spread, changed mask %04b", mask)
	}
}

func TestRelightSkipsOutsideChanges(t *testing.T) {
	c := New(edgeLightRegistry{}, cube.Range{-16, 15})
	area := LightArea([]*Chunk{c}, -1, 2)
	area.Fill()
	c.SetBlock(0, -16, 0, 0, 2)
	changed := []cube.Pos{{-17, 0, 32}, {0, 0, 32}, {-16, -17, 32}, {-16, 16, 32},
		{-16, 0, 31}, {-16, 0, 48}, {-16, -16, 32}, {-16, -16, 32}}
	area.Relight(changed)
	if got := c.SubChunk(-16).BlockLight(0, 0, 0); got != 15 {
		t.Fatalf("valid change at lower corner gives light %d, want 15", got)
	}
	if got := c.SkyLight(0, -16, 0); got != 15 {
		t.Fatalf("skylight at lower corner = %d, want 15", got)
	}
}

func TestRefillReplacesLightWithoutChangingClone(t *testing.T) {
	c := New(edgeLightRegistry{}, cube.Range{-16, 15})
	a := LightArea([]*Chunk{c}, -1, -1)
	c.SetBlock(7, -1, 7, 0, 2)
	c.SetBlock(2, 15, 3, 0, 1)
	a.Fill()
	clone := c.Clone()
	c.SetBlock(7, -1, 7, 0, 0)
	c.SetBlock(2, 15, 3, 0, 0)
	c.Compact()
	a.Fill()
	for _, sub := range c.sub {
		if &sub.blockLight[0] != noLightPtr || &sub.skyLight[0] != fullLightPtr {
			t.Fatal("empty refill retained old light")
		}
	}
	c.SetBlock(8, 0, 8, 0, 2)
	a.Fill()
	if got := c.SubChunk(-1).BlockLight(8, 15, 8); got != 14 {
		t.Fatalf("light below the subchunk boundary = %d, want 14", got)
	}
	if clone.SubChunk(-1).BlockLight(7, 15, 7) != 15 || clone.SkyLight(2, 15, 3) != 0 {
		t.Fatal("refilling the source changed the clone")
	}
}

func TestLevelQueueBrightestFirst(t *testing.T) {
	q := relightLevelQueues.Get().(*levelQueue)
	defer putLevelQueue(q)
	for i := range 200 {
		q.push(lightNode{x: int32(i), level: 3})
	}
	q.push(lightNode{level: 15})
	q.push(lightNode{level: 0})
	if n, ok := q.pop(); !ok || n.level != 15 {
		t.Fatal("expected brightest node first")
	}
	for i := range 200 {
		if n, ok := q.pop(); !ok || n.level != 3 || n.x != int32(i) {
			t.Fatalf("lost FIFO order at %d", i)
		}
	}
	q.push(lightNode{level: 9})
	for _, level := range []byte{9, 0} {
		if n, ok := q.pop(); !ok || n.level != level {
			t.Fatalf("expected level %d after re-insertion", level)
		}
	}
	if _, ok := q.pop(); ok || !q.empty() {
		t.Fatal("queue retained a node")
	}
}
