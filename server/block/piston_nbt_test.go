package block

import (
	"reflect"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func binaryBlockNBT(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	raw, err := nbt.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := nbt.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire
}

// Reload the block permutation separately from its actor. Decoding onto the
// original block would mask lost fields and incorrectly retain transient state.
func roundTripBlockActor(t *testing.T, b interface {
	world.Block
	world.NBTer
}) world.NBTer {
	t.Helper()
	world.DefaultBlockRegistry.Finalize()
	name, props := b.EncodeBlock()
	base, ok := world.DefaultBlockRegistry.BlockByName(name, binaryBlockNBT(t, props))
	if !ok {
		t.Fatalf("unregistered block %s with properties %v", name, props)
	}
	wire := binaryBlockNBT(t, b.EncodeNBT())
	before := binaryBlockNBT(t, wire)
	got := world.DecodeNBT(base.(world.NBTer), wire).(world.NBTer)
	if !reflect.DeepEqual(wire, before) {
		t.Errorf("%s decode changed the input compound", name)
	}
	after := binaryBlockNBT(t, got.EncodeNBT())
	if !reflect.DeepEqual(wire, before) {
		t.Errorf("%s encode changed the input compound", name)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("%s actor changed on reload: got %#v, want %#v", name, after, before)
	}
	return got
}

func TestPistonNBTBinary(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		state, next                uint8
		progress, last             float32
		moving, extending, pending bool
	}{
		{"extending", pistonStateExtending, pistonStateExtending, .5, 0, true, true, false},
		{"retracting", pistonStateRetracting, pistonStateRetracting, .5, 1, true, false, false},
		{"extended", pistonStateExtended, pistonStateExtended, 1, 1, false, true, false},
		{"blocked", pistonStateRetracted, pistonStateExtending, 0, 0, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Piston{Facing: cube.FaceEast, Sticky: true, State: tc.state, NewState: tc.next, Progress: tc.progress, LastProgress: tc.last}
			if tc.moving {
				p.Attached = []cube.Pos{{-18, 67, 9}, {-19, 67, 9}}
			}
			got := roundTripBlockActor(t, p).(Piston)
			if got.Facing != p.Facing || !got.Sticky || got.State != p.State || got.NewState != p.NewState ||
				got.Progress != p.Progress || got.LastProgress != p.LastProgress || !slices.Equal(got.Attached, p.Attached) ||
				got.Moving != tc.moving || got.Extending != tc.extending || got.Powered != tc.extending || got.hasRequest != tc.pending {
				t.Fatalf("reloaded piston = %+v", got)
			}
		})
	}
}

func TestPistonNBTBinaryLegacyTags(t *testing.T) {
	base := Piston{Facing: cube.FaceWest, Sticky: true}
	missing := base.DecodeNBT(binaryBlockNBT(t, map[string]any{})).(Piston)
	if !missing.Sticky || missing.Facing != cube.FaceWest || missing.legacyFacing {
		t.Fatalf("missing tags changed block properties: %+v", missing)
	}
	wire := binaryBlockNBT(t, map[string]any{"Sticky": byte(0), "facing": byte(0)})
	zero := base.DecodeNBT(wire).(Piston)
	if zero.Sticky || zero.Facing != cube.FaceDown || !zero.legacyFacing {
		t.Fatalf("explicit zeros were ignored: %+v", zero)
	}
}

func TestPistonNBTBinaryAttachedBlocks(t *testing.T) {
	for name, coords := range map[string]any{
		"int array": [6]int32{-3, 71, 5, -2, 71, 5},
		"int list":  []int32{-3, 71, 5, -2, 71, 5},
		"long list": []int64{-3, 71, 5, -2, 71, 5},
	} {
		t.Run(name, func(t *testing.T) {
			wire := binaryBlockNBT(t, map[string]any{"AttachedBlocks": coords})
			got := Piston{}.DecodeNBT(wire).(Piston)
			if !slices.Equal(got.Attached, []cube.Pos{{-3, 71, 5}, {-2, 71, 5}}) {
				t.Fatalf("decoded %T as %v", wire["AttachedBlocks"], got.Attached)
			}
			got.Attached[0][0]++
			if !reflect.DeepEqual(wire["AttachedBlocks"], coords) {
				t.Error("editing attachments changed the input")
			}
		})
	}
}

func TestPistonNBTBinaryCallerMaps(t *testing.T) {
	p := Piston{State: pistonStateExtending, NewState: pistonStateExtending, Attached: []cube.Pos{{-8, 67, 3}}}
	out := p.EncodeNBT()
	wire := binaryBlockNBT(t, out)
	out["AttachedBlocks"].([]int32)[0]++
	if p.Attached[0][0] != -8 || !reflect.DeepEqual(binaryBlockNBT(t, p.EncodeNBT()), wire) {
		t.Fatal("editing encoded coordinates changed the piston")
	}
	got := Piston{}.DecodeNBT(wire).(Piston)
	wire["AttachedBlocks"].([]int32)[1]++
	if !slices.Equal(got.Attached, p.Attached) {
		t.Fatal("editing the input coordinates changed the loaded piston")
	}
}

// A block actor may return its retained compound to the piston.
type pistonRetainedActor struct {
	Barrel
	data map[string]any
}

func (a pistonRetainedActor) EncodeNBT() map[string]any { return a.data }

func TestPistonNBTBinaryNestedSnapshot(t *testing.T) {
	data := binaryBlockNBT(t, map[string]any{
		"x": int32(42), "Items": []any{map[string]any{"Slot": byte(5), "Count": byte(7)}},
	})
	before := binaryBlockNBT(t, data)
	moved := encodeNestedBlockEntity(cube.Pos{2, 68, 1}, pistonRetainedActor{data: data})
	if moved["x"] != int32(2) || !reflect.DeepEqual(data, before) {
		t.Fatal("setting the moving actor position changed the source")
	}
	moved["Items"].([]any)[0].(map[string]any)["Count"] = byte(1)
	if !reflect.DeepEqual(data, before) {
		t.Fatal("editing the moving actor changed the source inventory")
	}
}

func TestPistonNBTBinaryMovingBlock(t *testing.T) {
	pos := cube.Pos{-10, 67, 3}
	from := pos.Side(cube.FaceEast)
	to := from.Side(cube.FaceEast)
	barrel := NewBarrel()
	barrel.Facing, barrel.CustomName = cube.FaceWest, "Cargo"
	const slot = 17
	want := item.NewStack(item.Diamond{}, 7).WithCustomName("Parcel").WithLore("First line", "Second line")
	if err := barrel.inventory.SetItem(slot, want); err != nil {
		t.Fatal(err)
	}
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	p := Piston{Facing: cube.FaceEast, Powered: true}
	var moving world.Block
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, p, nil)
		tx.SetBlock(from, barrel, nil)
		if p.doMove(pos, tx, true) {
			p = tx.Block(pos).(Piston)
			moving = tx.Block(to)
		}
	})
	m, ok := moving.(MovingBlock)
	if !ok || !barrel.inventory.Empty() {
		t.Fatal("push did not transfer the barrel contents to a moving block")
	}
	before := binaryBlockNBT(t, m.MovingEntity)
	p = roundTripBlockActor(t, p).(Piston)
	got := roundTripBlockActor(t, m).(MovingBlock)
	if b, ok := got.Moving.(Barrel); !ok || b.Facing != barrel.Facing || got.PistonPos != pos || !got.Expanding {
		t.Fatalf("reloaded moving block = %+v", got)
	}
	if !reflect.DeepEqual(binaryBlockNBT(t, m.MovingEntity), before) || !reflect.DeepEqual(got.MovingEntity, before) {
		t.Fatal("moving block round trip changed the retained inventory")
	}
	var restored world.Block
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(to, got, nil)
		p.finishMove(pos, tx)
		restored = tx.Block(to)
	})
	b, ok := restored.(Barrel)
	if !ok || b.Facing != barrel.Facing || b.CustomName != barrel.CustomName {
		t.Fatalf("restored barrel = %+v", restored)
	}
	stack, err := b.inventory.Item(slot)
	if err != nil || len(b.inventory.Items()) != 1 || !stack.Equal(want) {
		t.Fatalf("restored slot %d = %v, lore %q, err %v", slot, stack, stack.Lore(), err)
	}
	if !reflect.DeepEqual(got.MovingEntity, before) {
		t.Error("restoring the block changed the source actor")
	}
}
