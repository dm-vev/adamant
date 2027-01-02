package block

import (
	"maps"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

// Check both lookup paths for every palette entry, including the unimplemented
// states that share a sentinel hash and rely on the name and properties.
func TestRegisteredBlockLookups(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	blocks := world.Blocks()
	for i, b := range blocks {
		id := uint32(i)
		name, props := b.EncodeBlock()
		byName, ok := world.BlockByName(name, props)
		if !ok || reflect.TypeOf(byName) != reflect.TypeOf(b) || world.BlockRuntimeID(byName) != id {
			t.Fatalf("BlockByName(%s, %v) returned %T, want %T at ID %d", name, props, byName, b, id)
		}
		byID, ok := world.BlockByRuntimeID(id)
		if !ok || reflect.TypeOf(byID) != reflect.TypeOf(b) {
			t.Fatalf("BlockByRuntimeID(%d) returned %T, want %T", id, byID, b)
		}
		if got, fields := byID.EncodeBlock(); got != name || !maps.Equal(fields, props) {
			t.Fatalf("ID %d encoded as %s %v, want %s %v", id, got, fields, name, props)
		}
	}

	if got, ok := world.BlockByName("minecraft:air", nil); !ok || got != (Air{}) || world.BlockRuntimeID(nil) != world.BlockRuntimeID(got) {
		t.Fatal("nil block and air with nil properties must resolve to the same ID")
	}
	if got, ok := world.BlockByRuntimeID(uint32(len(blocks))); ok || got != (Air{}) {
		t.Fatalf("out-of-range ID returned %T, %t, want air, false", got, ok)
	}
}
