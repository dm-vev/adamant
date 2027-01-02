package item_test

import (
	"encoding/gob"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
)

func TestStackCustomValueIsolation(t *testing.T) {
	// Named maps and typed slices may be stored behind gob interfaces.
	gob.Register(inventoryData{})
	fresh := func() inventoryData {
		return inventoryData{"nested": inventoryData{"bytes": []byte{1, 2, 3}}}
	}
	mutate := func(data inventoryData) {
		data["nested"].(inventoryData)["bytes"].([]byte)[0] = 99
		data["extra"] = true
	}
	input := fresh()
	original := enchantedSword().WithValue("custom", input)
	copied := original.WithItem(item.Sword{Tier: item.ToolTierIron})
	sibling := original.WithValue("other", true)
	mutate(input)
	if v, _ := original.Value("custom"); !reflect.DeepEqual(v, fresh()) {
		t.Error("WithValue retained caller-owned containers")
	}

	persisted := binaryCompound(t, item.WriteNBT(enchantedSword().WithValue("custom", fresh())))
	loaded := item.ReadNBT(persisted)
	for _, derived := range []item.Stack{copied, sibling, loaded.Grow(0)} {
		v, _ := derived.Value("custom")
		mutate(v.(inventoryData))
		all := derived.Values()
		mutate(all["custom"].(inventoryData))
		delete(all, "custom")
	}
	for label, stack := range map[string]item.Stack{"original": original, "copy": copied, "sibling": sibling, "loaded": loaded} {
		if v, _ := stack.Value("custom"); !reflect.DeepEqual(v, fresh()) {
			t.Errorf("%s custom value changed to %v", label, v)
		}
	}
}

func TestBinaryNBTStackSiblingIsolation(t *testing.T) {
	want := enchantedSword().WithValue("id", int32(41))
	input := binaryCompound(t, item.WriteNBT(want))
	original := item.ReadNBT(input)
	sibling := original.Grow(0)
	derived := original.WithItem(original.Item())
	derived.Lore()[0] = "edited"
	derived.Enchantments()[0] = item.NewEnchantment(enchantment.Protection, 1)
	derived.Values()["id"] = int32(99)
	tag := item.WriteTag(derived)
	tag["display"].(map[string]any)["Lore"].([]string)[0] = "edited"
	tag["ench"].([]map[string]any)[0]["lvl"] = int16(1)
	tag["dragonflyData"].([]byte)[0] ^= 1
	lines := []string{"replacement"}
	edited := derived.WithLore(lines...).WithoutEnchantments(enchantment.Mending).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Sharpness, 1)).WithValue("id", int32(42))
	lines[0] = "changed again"
	if e, _ := edited.Enchantment(enchantment.Sharpness); e.Level() != 1 || len(edited.Enchantments()) != 3 ||
		!slices.Equal(edited.Lore(), []string{"replacement"}) || edited.Values()["id"] != int32(42) {
		t.Fatalf("unexpected derived stack %v", edited)
	}
	patch := binaryCompound(t, item.WriteTag(edited))
	merged := item.ReadTag(patch, derived)
	if e, _ := merged.Enchantment(enchantment.Sharpness); e.Level() != 1 || len(merged.Enchantments()) != 4 ||
		merged.Values()["id"] != int32(42) || !slices.Equal(merged.Lore(), edited.Lore()) {
		t.Fatalf("unexpected tag merge %v", merged)
	}
	for _, s := range []item.Stack{original, sibling, derived, item.ReadNBT(input)} {
		if !s.Equal(want) {
			t.Errorf("stack changed after sibling edit: %v", s)
		}
	}
}

func TestBinaryNBTBundleIsolation(t *testing.T) {
	b := item.Bundle{}
	book := item.NewStack(item.WrittenBook{Title: "test", Pages: []string{"original"}}, 1).WithLore("line")
	provided := []item.Stack{book, item.NewStack(item.Diamond{}, 3)}
	inner := b.WithContents(item.NewStack(b, 1), item.BundleContents{Items: provided, Selected: -1})
	book.Item().(item.WrittenBook).Pages[0] = "caller"
	provided[1] = item.Stack{}
	if got := b.Contents(inner).Items; got[0].Item().(item.WrittenBook).Pages[0] != "original" || got[1].Count() != 3 {
		t.Error("WithContents retained caller-owned item state")
	}
	outer := b.WithContents(item.NewStack(b, 1), item.BundleContents{Items: []item.Stack{inner}, Selected: -1})
	input := binaryCompound(t, item.WriteNBT(outer))
	original := item.ReadNBT(input)
	sibling := original.WithItem(original.Item())
	snapshot := item.WriteNBT(original)
	view := b.Contents(sibling)
	selected := b.Select(view.Items[0], 0)
	contents := b.Contents(selected)
	contents.Items[0].Item().(item.WrittenBook).Pages[0] = "edited"
	contents.Items[0] = contents.Items[0].WithLore("edited")
	contents.Items[1] = contents.Items[1].Grow(-1)
	edited := b.WithContents(selected, contents)
	view.Items[0] = edited
	changed := b.WithContents(sibling, view)
	view.Items[0] = item.Stack{}
	after := b.Contents(b.Contents(changed).Items[0])
	if after.Selected != 0 || after.Items[1].Count() != 2 || after.Items[0].Item().(item.WrittenBook).Pages[0] != "edited" {
		t.Fatal("bundle edit did not persist in the derived stack")
	}
	for _, s := range []item.Stack{original, sibling, item.ReadNBT(input)} {
		if !reflect.DeepEqual(item.WriteNBT(s), snapshot) || b.Contents(b.Contents(s).Items[0]).Selected != -1 {
			t.Error("bundle edit escaped into a sibling or the input")
		}
	}
}

// Exercise readers of the same decoded compounds during enchantment index
// publication. Re-register the same ID and type so the registry stays intact.
func TestStackConcurrentNBTAndEnchantments(t *testing.T) {
	want := enchantedSword().WithValue("bytes", []byte{1, 2})
	world := binaryCompound(t, item.WriteNBT(want))
	bundle := binaryCompound(t, item.WriteNBT(nestedBundle()))
	book := binaryCompound(t, item.WriteNBT(item.NewStack(item.WrittenBook{Pages: []string{"one"}}, 1)))
	structure, err := item.StackToStructureNBT(want)
	if err != nil {
		t.Fatal(err)
	}
	structure = binaryCompound(t, structure)
	id, ok := item.EnchantmentID(enchantment.Sharpness)
	if !ok {
		t.Fatal("missing Sharpness")
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		for range 32 {
			item.RegisterEnchantment(id, enchantment.Sharpness)
		}
	})
	for range 4 {
		wg.Go(func() {
			<-start
			for range 32 {
				copy := want.WithItem(want.Item())
				v, _ := copy.Value("bytes")
				v.([]byte)[0]++
				patched := item.ReadTag(world["tag"].(map[string]any), copy.WithoutEnchantments(enchantment.Mending))
				if !patched.Equal(want) || !item.ReadNBT(world).Equal(want) || !item.ReadNBT(bundle).Equal(nestedBundle()) ||
					item.ReadNBT(book).Item().(item.WrittenBook).Pages[0] != "one" {
					t.Error("concurrent read changed stack state")
					return
				}
				imported, err := item.StackFromStructureNBT(structure)
				if err != nil || !slices.Equal(imported.Enchantments(), want.Enchantments()) {
					t.Error("incomplete enchantment index")
					return
				}
			}
		})
	}
	close(start)
	wg.Wait()
}

func TestStackTypedValueIsolation(t *testing.T) {
	type record struct {
		Fields [2]any
		Next   *record
	}
	// Preserve sharing within a returned graph without leaking it across
	// calls. Cycles are valid in memory only and are never sent to gob.
	input := &record{Fields: [2]any{[]string{"first"}, []byte(nil)}}
	input.Next = input
	s := item.NewStack(item.Diamond{}, 1).WithValue("record", input)
	first := s.Values()["record"].(*record)
	first.Fields[0].([]string)[0] = "modified"
	second := s.Values()["record"].(*record)
	if first == input || first.Next != first || second.Next != second || second.Fields[0].([]string)[0] != "first" ||
		input.Fields[0].([]string)[0] != "first" || second.Fields[1].([]byte) != nil {
		t.Error("copy lost the original shape or exposed nested values")
	}
}

func TestBinaryNBTBundleBucketIsolation(t *testing.T) {
	b := item.Bundle{}
	bucket := item.MobBucket{Entity: "minecraft:axolotl", Data: map[string]any{"sub": map[string]any{"value": int32(7)}}}
	want := b.WithContents(item.NewStack(b, 1), item.BundleContents{Items: []item.Stack{item.NewStack(bucket, 1)}, Selected: -1})
	input := binaryCompound(t, item.WriteNBT(want))
	original := item.ReadNBT(input)
	sibling := original.Grow(0)
	view := b.Contents(sibling).Items[0].Item().(item.MobBucket)
	view.Data["sub"].(map[string]any)["value"] = int32(8)
	encoded := item.WriteNBT(sibling)
	entry := encoded["tag"].(map[string]any)["Items"].([]any)[0].(map[string]any)
	data := entry["tag"].(map[string]any)["BucketEntityData"].(map[string]any)
	data["sub"].(map[string]any)["value"] = int32(9)
	if !original.Equal(want) || !sibling.Equal(want) || !item.ReadNBT(input).Equal(want) {
		t.Error("editing a bucket compound changed another bundle")
	}
}
