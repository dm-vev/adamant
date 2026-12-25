package bedrockdata_test

import (
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/protocol/bedrock/internal/bedrockdata"
	_ "github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/category"
	"github.com/dm-vev/adamant/server/world"
)

// customItem is an item Bedrock Edition does not have, registered by
// TestCustomItemsTakeRuntimeIDsPastTheVanillaItems.
type customItem struct {
	name string
	meta int16
}

func (c customItem) EncodeItem() (string, int16) { return c.name, c.meta }
func (c customItem) Name() string                { return c.name }
func (customItem) Texture() image.Image          { return image.NewRGBA(image.Rect(0, 0, 1, 1)) }
func (customItem) Category() category.Category   { return category.Items() }

// TestEveryRegisteredItemHasARuntimeID checks every item the game registers
// has a runtime ID in each protocol, which Bedrock Edition finds it back by,
// but the items of blocks a protocol lacks, as 2193 lacks the disc press of
// 1.26.60: the item of the block its clients are shown in their place, a
// stonecutter for the disc press, has one.
func TestEveryRegisteredItemHasARuntimeID(t *testing.T) {
	for _, p := range bedrockdata.Protocols() {
		v, _ := bedrockdata.VanillaOf(p)
		for _, it := range world.Items() {
			name, meta := it.EncodeItem()
			rid, gotMeta, ok := v.ItemRuntimeID(it)
			if !ok {
				if fallback, lacks := bedrockdata.BlockFallback(p, name); lacks {
					if _, known := v.Items()[fallback]; !known {
						t.Errorf("%d: the fallback %s of item %v has no runtime ID", p, fallback, name)
					}
					continue
				}
				if p < 2259 && (name == "minecraft:ice_ball" || name == "minecraft:music_disc_flurry") {
					continue
				}
				t.Errorf("%d: item %v:%v has no runtime ID", p, name, meta)
				continue
			}
			if gotMeta != meta {
				t.Errorf("%d: item %v:%v has metadata %v", p, name, meta, gotMeta)
			}
			if back, ok := v.ItemByRuntimeID(rid, meta); !ok || !reflect.DeepEqual(back, it) {
				t.Errorf("%d: item %v:%v of runtime ID %v is found back as %#v, %v", p, name, meta, rid, back, ok)
			}
		}
	}
	if _, _, ok := bedrockdata.ItemRuntimeID(customItem{name: "adamant:unregistered"}); ok {
		t.Error("an item of a name Bedrock Edition does not know has a runtime ID")
	}
	if _, ok := bedrockdata.ItemByRuntimeID(1<<20, 0); ok {
		t.Error("a runtime ID no item has gives an item")
	}
}

// TestBoatsHaveRuntimeIDs checks the boats and chest boats of every variant
// have runtime IDs.
func TestBoatsHaveRuntimeIDs(t *testing.T) {
	for _, v := range item.BoatVariants() {
		for _, it := range []world.Item{item.Boat{Variant: v}, item.ChestBoat{Variant: v}} {
			if _, _, ok := bedrockdata.ItemRuntimeID(it); !ok {
				name, _ := it.EncodeItem()
				t.Errorf("runtime ID missing for %q", name)
			}
		}
	}
}

// TestKnowledgeBookHasARuntimeIDOfItsOwn checks the knowledge book, which BDS
// does not have, is a custom item with a runtime ID other than the book's.
func TestKnowledgeBookHasARuntimeIDOfItsOwn(t *testing.T) {
	bookID, _, ok := bedrockdata.ItemRuntimeID(item.KnowledgeBook{Recipes: []string{"minecraft:oak_planks"}})
	nativeBookID, _, _ := bedrockdata.ItemRuntimeID(item.Book{})
	if !ok || bookID == nativeBookID {
		t.Fatal("knowledge book was not registered as a distinct item")
	}
}

// TestCustomItemsTakeRuntimeIDsPastTheVanillaItems checks custom items take
// the runtime IDs past the names known, in the order they are registered, and
// that a custom item of a vanilla name takes the name over. It runs in a
// process of its own, which the items it registers stay in.
func TestCustomItemsTakeRuntimeIDsPastTheVanillaItems(t *testing.T) {
	if isolated(t) {
		return
	}
	v, _ := bedrockdata.VanillaOf(2193)
	vanilla := v.Items()
	a, b := customItem{name: "adamant:custom_a"}, customItem{name: "adamant:custom_b"}
	world.RegisterItem(a)
	world.RegisterItem(b)
	ridA, _, okA := bedrockdata.ItemRuntimeID(a)
	ridB, _, okB := bedrockdata.ItemRuntimeID(b)
	if !okA || !okB || ridA < int32(len(vanilla)) || ridB != ridA+1 {
		t.Fatalf("custom items have runtime IDs %v, %v and %v, %v; want consecutive IDs from %v on", ridA, okA, ridB, okB, len(vanilla))
	}
	for rid, want := range map[int32]world.Item{ridA: a, ridB: b} {
		if it, ok := bedrockdata.ItemByRuntimeID(rid, 0); !ok || it != want {
			t.Fatalf("runtime ID %v gives %#v, %v; want %#v", rid, it, ok, want)
		}
	}

	apple := customItem{name: "minecraft:apple", meta: 3}
	world.RegisterItem(apple)
	for _, it := range []world.Item{apple, item.Apple{}} {
		if rid, _, ok := bedrockdata.ItemRuntimeID(it); !ok || rid != ridB+1 {
			t.Fatalf("%#v has runtime ID %v, %v; want the custom item's, %v", it, rid, ok, ridB+1)
		}
	}
}

// BenchmarkItemRuntimeID measures the lookup of a runtime ID the session runs
// for every stack it sends.
func BenchmarkItemRuntimeID(b *testing.B) {
	it := item.Diamond{}
	b.Run("serial", func(b *testing.B) {
		for b.Loop() {
			bedrockdata.ItemRuntimeID(it)
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				bedrockdata.ItemRuntimeID(it)
			}
		})
	})
}

// isolated runs the test in a process of its own and reports true, unless it
// is that process.
func isolated(t *testing.T) bool {
	t.Helper()
	if os.Getenv("BEDROCKDATA_CHILD") == t.Name() {
		return false
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), "BEDROCKDATA_CHILD="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s in a process of its own: %v\n%s", t.Name(), err, out)
	}
	return true
}

// TestVanillaOf reads the data of each protocol: that of 2193, as
// PROVENANCE records it, and none of a protocol without a directory. That
// of 2225 is TestProtocolsOfBDS's.
func TestVanillaOf(t *testing.T) {
	if got := bedrockdata.Protocols(); len(got) != 5 || got[0] != 2168 || got[1] != 2169 || got[2] != 2193 || got[3] != 2225 || got[4] != 2259 {
		t.Fatalf("protocols %v", got)
	}
	v, ok := bedrockdata.VanillaOf(2193)
	if again, _ := bedrockdata.VanillaOf(2193); !ok || again != v || v.Protocol != 2193 {
		t.Fatal("the data of 2193 is not read once")
	}
	if n := len(v.Items()); n != 2076 {
		t.Errorf("%d items, want the 2,076 of BDS 1.26.52.3", n)
	}
	if n := len(v.Blocks()); n != 98 {
		t.Errorf("%d blocks, want the 98 of BDS 1.26.52.3", n)
	}
	for file, want := range map[string]string{
		"items.nbt":  "13a4e0b69f91934ea0745d26cef0ea2e7f02ea44add0fd46afb55cb35f214929",
		"blocks.nbt": "557f896594cb3957c44306d14f76345003059cf5db7f5155fbfaa2019cd66e65",
	} {
		data := v.ItemsNBT
		if file == "blocks.nbt" {
			data = v.BlocksNBT
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
			t.Errorf("v2193/%s has sha256 %s, PROVENANCE records %s", file, got, want)
		}
		if provenance, err := os.ReadFile("v2193/PROVENANCE"); err != nil || !strings.Contains(string(provenance), want) {
			t.Errorf("v2193/PROVENANCE does not record %s (%v)", file, err)
		}
	}
	for _, p := range []int32{0, 2192, 2250} {
		if _, ok := bedrockdata.VanillaOf(p); ok {
			t.Errorf("data of protocol %d", p)
		}
	}
}
