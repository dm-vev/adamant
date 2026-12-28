package session

import (
	"testing"
	_ "unsafe"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

//go:linkname registerVanillaRecipes github.com/dm-vev/adamant/server/item/recipe.registerVanilla
func registerVanillaRecipes()

type bundleTestControllable struct {
	stubControllable
	tx   *world.Tx
	mode world.GameMode
}

func (c *bundleTestControllable) GameMode() world.GameMode {
	if c.mode != nil {
		return c.mode
	}
	return world.GameModeSurvival
}

func (c *bundleTestControllable) BeginMenu(namer menu.Namer) *menu.Tx {
	return menu.Begin(menu.Opts{
		Tx:     c.tx,
		Owner:  c,
		Inv:    menu.Inventories{Main: c.inv, OffHand: c.offHand, Armour: c.armour, UI: c.ui},
		Viewer: c.s,
		Name:   namer,
	})
}

func newBundleTestEnv(t *testing.T, mode world.GameMode) (*Session, *packetCapture, *world.World, *bundleTestControllable) {
	t.Helper()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s, pkts := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	s.armour = inventory.NewArmour(nil)
	s.ui = inventory.New(54, nil)
	c := &bundleTestControllable{
		stubControllable: stubControllable{
			s:       s,
			inv:     s.inv,
			offHand: s.offHand,
			armour:  s.armour,
			ui:      s.ui,
		},
		mode: mode,
	}
	return s, pkts, w, c
}

func TestBundleWireCodecRoundTrip(t *testing.T) {
	inner := item.NewStack(item.Bundle{Dyed: true, Colour: item.ColourRed()}, 1)
	inner, _ = inner.Item().(item.Bundle).Insert(inner, item.NewStack(item.Diamond{}, 4), 4)

	outer := item.NewStack(item.Bundle{Dyed: true, Colour: item.ColourBlue()}, 1)
	outer, _ = outer.Item().(item.Bundle).Insert(outer, item.NewStack(item.Apple{}, 8), 8)
	outer, _ = outer.Item().(item.Bundle).Insert(outer, inner, 1)

	got := roundTripWireStack(t, outer)
	ob, ok := got.Item().(item.Bundle)
	if !ok {
		t.Fatalf("decoded outer item = %T, want item.Bundle", got.Item())
	}
	if !ob.Dyed || ob.Colour != item.ColourBlue() {
		t.Fatalf("decoded outer bundle dye = (%v, %v), want (true, blue)", ob.Dyed, ob.Colour)
	}
	outerContents := ob.Contents(got)
	if len(outerContents.Items) != 2 {
		t.Fatalf("outer contents len = %d, want 2", len(outerContents.Items))
	}
	gotInner := outerContents.Items[0]
	ib, ok := gotInner.Item().(item.Bundle)
	if !ok {
		t.Fatalf("decoded inner item = %T, want item.Bundle", gotInner.Item())
	}
	if !ib.Dyed || ib.Colour != item.ColourRed() {
		t.Fatalf("decoded inner bundle dye = (%v, %v), want (true, red)", ib.Dyed, ib.Colour)
	}
	innerContents := ib.Contents(gotInner)
	if len(innerContents.Items) != 1 || innerContents.Items[0].Count() != 4 {
		t.Fatalf("inner contents = %+v, want [diamond x4]", innerContents.Items)
	}
	if _, isDiamond := innerContents.Items[0].Item().(item.Diamond); !isDiamond {
		t.Fatalf("inner item = %T, want item.Diamond", innerContents.Items[0].Item())
	}
	if _, isApple := outerContents.Items[1].Item().(item.Apple); !isApple || outerContents.Items[1].Count() != 8 {
		t.Fatalf("outer second item = %v, want apple x8", outerContents.Items[1])
	}
}

func TestBundleClicksAndSelection(t *testing.T) {
	s, _, w, c := newBundleTestEnv(t, world.GameModeSurvival)
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		_ = s.inv.SetItem(0, item.NewStack(item.Bundle{}, 1))
		_ = s.inv.SetItem(1, item.NewStack(item.Apple{}, 3))
		_ = s.ui.SetItem(menu.UICursor, item.NewStack(item.Diamond{}, 5))

		// Left-click diamond on cursor into bundle in hotbar slot 0 (container slot 36).
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     36,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("insert cursor into bundle: %v", err)
		}
		if cur, _ := s.ui.Item(menu.UICursor); !cur.Empty() {
			t.Fatalf("cursor not empty after insert: %v", cur)
		}

		// Pick up bundle onto cursor (left-click slot 36 with empty cursor).
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     36,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("pickup bundle: %v", err)
		}

		// Left-click apples in hotbar slot 1 (container slot 37) with bundle on cursor to insert.
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     37,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("insert target into cursor bundle: %v", err)
		}
		if appleSlot, _ := s.inv.Item(1); !appleSlot.Empty() {
			t.Fatalf("slot 1 not empty after insert: %v", appleSlot)
		}

		// Right-click empty slot 36 with cursor bundle to extract top stack (apples x3).
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     36,
			ButtonNum:   1,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("extract from cursor bundle: %v", err)
		}
		if got, _ := s.inv.Item(0); got.Count() != 3 {
			t.Fatalf("slot 0 = %v, want apple x3", got)
		}
		if _, isApple := func() world.Item { st, _ := s.inv.Item(0); return st.Item() }().(item.Apple); !isApple {
			t.Fatalf("slot 0 item not apple")
		}

		// Re-insert apples x3 into cursor bundle: contents become [apples(3), diamonds(5)].
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		// Place bundle back into slot 36.
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
		}, tx, c)

		// Select diamonds (index 1) via PlayC2SBundleItemSelectedPacket.
		if err := s.handleBundleItemSelected(&v777.PlayC2SBundleItemSelectedPacket{
			SlotIndex:         36,
			SelectedItemIndex: 1,
		}, tx, c); err != nil {
			t.Fatalf("handleBundleItemSelected: %v", err)
		}
		// Right-click bundle in slot 36 with empty cursor to extract selected stack (diamonds x5).
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     36,
			ButtonNum:   1,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("extract selected from slot bundle: %v", err)
		}
		cur, _ := s.ui.Item(menu.UICursor)
		if _, isDiamond := cur.Item().(item.Diamond); !isDiamond || cur.Count() != 5 {
			t.Fatalf("extracted cursor = %v, want diamond x5", cur)
		}

		// Full bundle does not swap on left-click with another item.
		fullBundle := item.NewStack(item.Bundle{}, 1)
		fullBundle, _ = fullBundle.Item().(item.Bundle).Insert(fullBundle, item.NewStack(item.Apple{}, 64), 64)
		_ = s.inv.SetItem(2, fullBundle)
		_ = s.ui.SetItem(menu.UICursor, item.NewStack(item.Emerald{}, 1))
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0, SlotNum: 38, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("click full bundle: %v", err)
		}
		if got, _ := s.inv.Item(2); !got.Equal(fullBundle) {
			t.Fatalf("full bundle was mutated or swapped: %v", got)
		}
		if got, _ := s.ui.Item(menu.UICursor); got.Count() != 1 {
			t.Fatalf("cursor emerald was lost on full bundle click: %v", got)
		}
	})
}

func TestCreativeModeBundlePreservesContents(t *testing.T) {
	s, pkts, w, c := newBundleTestEnv(t, world.GameModeCreative)
	orig := item.NewStack(item.Bundle{}, 1)
	orig, _ = orig.Item().(item.Bundle).Insert(orig, item.NewStack(item.Diamond{}, 7), 7)
	wire := encodeItemStack(s.table(), orig)

	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		pkts.drain()
		if err := s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 36,
			Item:    wire,
		}, tx, c); err != nil {
			t.Fatalf("handleSetCreativeModeSlot: %v", err)
		}
	})

	stored, _ := s.inv.Item(0)
	b, ok := stored.Item().(item.Bundle)
	if !ok {
		t.Fatalf("stored slot 0 = %T, want item.Bundle", stored.Item())
	}
	if contents := b.Contents(stored); len(contents.Items) != 1 || contents.Items[0].Count() != 7 {
		t.Fatalf("stored bundle contents = %+v, want [diamond x7]", contents.Items)
	}

	var foundSlot *v777.PlayS2CContainerSetSlotPacket
	for _, pk := range pkts.drain() {
		if _, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
			t.Fatal("handleSetCreativeModeSlot must not send ContainerSetContent (wipes local creative cursor)")
		}
		if sp, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok && sp.ContainerID == 0 && sp.Slot == 36 {
			foundSlot = sp
		}
	}
	if foundSlot == nil {
		t.Fatal("expected ContainerSetSlot packet for creative slot 36")
	}
	slotDecoded := decodeItemStack(s.table(), foundSlot.Item)
	sb, ok := slotDecoded.Item().(item.Bundle)
	if !ok {
		t.Fatalf("set slot item = %T, want item.Bundle", slotDecoded.Item())
	}
	if contents := sb.Contents(slotDecoded); len(contents.Items) != 1 || contents.Items[0].Count() != 7 {
		t.Fatalf("set slot bundle contents = %+v, want [diamond x7]", contents.Items)
	}

	s.ResyncInventory()
	var foundResync *v777.PlayS2CContainerSetContentPacket
	for _, pk := range pkts.drain() {
		if cp, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
			foundResync = cp
		}
	}
	if foundResync == nil {
		t.Fatal("expected resync ContainerSetContent packet")
	}
	reencoded := foundResync.Items[36]
	redecoded := decodeItemStack(s.table(), reencoded)
	rb, ok := redecoded.Item().(item.Bundle)
	if !ok {
		t.Fatalf("resynced item = %T, want item.Bundle", redecoded.Item())
	}
	if contents := rb.Contents(redecoded); len(contents.Items) != 1 || contents.Items[0].Count() != 7 {
		t.Fatalf("resynced bundle contents = %+v, want [diamond x7]", contents.Items)
	}
}

func TestStonecutterAliasAndUpdateRecipesPacket(t *testing.T) {
	tw := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = tw.Close() })
	registerVanillaRecipes()
	invalidateRecipeCache()
	if got := javaItemName(block.Stonecutter{}); got != "minecraft:stonecutter" {
		t.Fatalf("javaItemName(block.Stonecutter{}) = %q, want minecraft:stonecutter", got)
	}
	data := javadata.Latest()
	id, _, fallback, ok := data.ResolveItem(javaItemName(block.Stonecutter{}))
	if !ok || id <= 0 || fallback {
		t.Fatalf("ResolveItem(stonecutter) = (id=%d fallback=%v ok=%v)", id, fallback, ok)
	}

	pk := stonecutterUpdateRecipesPacket(data)
	if len(pk.StonecutterRecipes) == 0 {
		t.Fatal("expected non-empty StonecutterRecipes in PlayS2CUpdateRecipesPacket")
	}
	if cached := stonecutterUpdateRecipesPacket(data); cached != pk {
		t.Fatal("expected stonecutterUpdateRecipesPacket to cache per *javadata.Table")
	}

	// Wire round-trip check.
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("encode PlayS2CUpdateRecipesPacket: %v", w.Err())
	}
	r := java.NewReader(w.B)
	var dec v777.PlayS2CUpdateRecipesPacket
	dec.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode PlayS2CUpdateRecipesPacket: err=%v rem=%d", r.Err(), r.Len())
	}
	if len(dec.StonecutterRecipes) != len(pk.StonecutterRecipes) {
		t.Fatalf("decoded count = %d, want %d", len(dec.StonecutterRecipes), len(pk.StonecutterRecipes))
	}

	// Verify order matches matchStonecutterRecipe for stone input.
	ui := inventory.New(54, nil)
	stoneStack := item.NewStack(block.Stone{}, 1)
	_ = ui.SetItem(menu.UIStonecutterInput, stoneStack)
	stoneID, _ := data.ItemID("minecraft:stone")
	var wireForStone []v777.StonecutterRecipeDisplay
	for _, sr := range pk.StonecutterRecipes {
		for _, iid := range sr.Input.Items {
			if iid == stoneID {
				wireForStone = append(wireForStone, sr)
				break
			}
		}
	}
	if len(wireForStone) == 0 {
		t.Fatal("expected stonecutter recipes for minecraft:stone")
	}
	for i, sr := range wireForStone {
		_, out, ok := matchStonecutterRecipe(ui, i)
		if !ok {
			t.Fatalf("matchStonecutterRecipe(stone, %d) failed (wire has %d)", i, len(wireForStone))
		}
		enc := encodeItemStack(data, out)
		gotID := sr.Result.ItemID
		if sr.Result.TypeID == v777.SlotDisplayItemStack {
			gotID = sr.Result.Stack.ItemID
		}
		if gotID != enc.ItemID {
			t.Errorf("stone recipe %d mismatch: wire item %d, matchStonecutterRecipe item %d (%v)", i, gotID, enc.ItemID, out)
			break
		}
	}

	// Check for any server stonecutter recipes that failed to resolve into the packet.
	validCount := 0
	var unresolved []string
	for _, rc := range recipesForBlock("stonecutter") {
		if len(rc.Input()) == 1 && len(rc.Output()) > 0 {
			validCount++
			if _, ok := stonecutterIngredient(data, rc.Input()[0]); !ok {
				if st, isStack := rc.Input()[0].(item.Stack); isStack {
					n, _ := st.Item().EncodeItem()
					unresolved = append(unresolved, "IN:"+n+"->"+javaItemName(st.Item()))
				} else if tg, isTag := rc.Input()[0].(recipe.ItemTag); isTag {
					unresolved = append(unresolved, "TAG:"+tg.Tag())
				}
			}
			enc := encodeItemStack(data, rc.Output()[0])
			if enc.Count <= 0 || enc.ItemID <= 0 {
				n, _ := rc.Output()[0].Item().EncodeItem()
				unresolved = append(unresolved, "OUT:"+n+"->"+javaItemName(rc.Output()[0].Item()))
			}
		}
	}
	if len(unresolved) > 0 {
		t.Logf("unresolved (%d/%d): %v", len(unresolved), validCount, unresolved)
	}
	if len(pk.StonecutterRecipes) != validCount {
		t.Logf("note: %d/%d stonecutter recipes resolved to Java item IDs", len(pk.StonecutterRecipes), validCount)
	}
}
