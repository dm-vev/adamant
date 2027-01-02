package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/item"
)

// Use a separately built stack for comparison and an actual decoded compound
// for ReadNBT. Keep fixture creation and codec warm-up outside the timed loops.
func BenchmarkItemHotPaths(b *testing.B) {
	custom := func() item.Stack {
		return enchantedSword().WithValue("id", int64(42)).WithValue("label", "sample").
			WithValue("enabled", true).WithValue("weight", 3.5)
	}
	plain := item.NewStack(item.Diamond{}, 16)
	worn := enchantedSword()
	rich, other := custom(), custom()
	bundle := nestedBundle()
	next := item.Sword{Tier: item.ToolTierIron}
	b.Run("WithItemPlain", func(b *testing.B) {
		for b.Loop() {
			plain.WithItem(item.Emerald{})
		}
	})
	b.Run("WithItemRich", func(b *testing.B) {
		for b.Loop() {
			rich.WithItem(next)
		}
	})
	b.Run("ComparablePlain", func(b *testing.B) {
		peer := item.NewStack(item.Diamond{}, 1)
		for b.Loop() {
			plain.Comparable(peer)
		}
	})
	b.Run("ComparableRich", func(b *testing.B) {
		for b.Loop() {
			rich.Comparable(other)
		}
	})
	b.Run("Enchantments", func(b *testing.B) {
		for b.Loop() {
			worn.Enchantments()
		}
	})
	b.Run("BundleWeight", func(b *testing.B) {
		for b.Loop() {
			item.Bundle{}.Weight(bundle)
		}
	})
	for _, tc := range []struct {
		name string
		s    item.Stack
	}{{"Plain", plain}, {"Sword", worn}, {"Custom", rich}, {"Bundle", bundle}} {
		data := binaryCompound(b, item.WriteNBT(tc.s))
		if !item.ReadNBT(data).Equal(tc.s) {
			b.Fatalf("invalid %s fixture", tc.name)
		}
		b.Run("Write"+tc.name, func(b *testing.B) {
			for b.Loop() {
				item.WriteNBT(tc.s)
			}
		})
		b.Run("Read"+tc.name, func(b *testing.B) {
			for b.Loop() {
				item.ReadNBT(data)
			}
		})
	}
	b.Run("BinarySword", func(b *testing.B) {
		for b.Loop() {
			buf, err := nbt.Marshal(item.WriteNBT(worn))
			if err != nil {
				b.Fatal(err)
			}
			var data map[string]any
			if err := nbt.Unmarshal(buf, &data); err != nil {
				b.Fatal(err)
			}
			item.ReadNBT(data)
		}
	})
	components, err := item.StackToStructureNBT(worn)
	if err != nil {
		b.Fatal(err)
	}
	imported, err := item.StackFromStructureNBT(components)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("StructureRead", func(b *testing.B) {
		for b.Loop() {
			if _, err := item.StackFromStructureNBT(components); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("StructureWrite", func(b *testing.B) {
		for b.Loop() {
			if _, err := item.StackToStructureNBT(imported); err != nil {
				b.Fatal(err)
			}
		}
	})
}
