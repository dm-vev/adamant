package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/world"
)

// A block actor may supply a canonical name different from its native block.
type beeTestFlower struct{ block.Air }

func (beeTestFlower) CanonicalState() world.BlockState {
	return world.BlockState{Name: "minecraft:dandelion"}
}

func TestBeeAttractiveBlockMatchesTag(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for id, b := range world.DefaultBlockRegistry.Blocks() {
		if got, want := beeAttractiveBlock(b), blockInTag(b, "bee_attractive"); got != want {
			t.Fatalf("runtime ID %d (%T) attracts bees = %t, want %t", id, b, got, want)
		}
	}
	if !beeAttractiveBlock(beeTestFlower{}) {
		t.Error("flower search ignored a block's own canonical state")
	}
}
