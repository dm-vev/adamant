package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestLayer1BatchedBlockUpdateKeepsVirtualItemFrame(t *testing.T) {
	s, _ := newCapturingSession(t)
	pos := cube.Pos{3, 64, 4}
	frame := block.ItemFrame{Facing: cube.FaceSouth, Item: item.NewStack(item.Diamond{}, 1)}

	s.syncVirtualItemFrame(pos, frame)
	if !s.hasVirtualItemFrame(pos) {
		t.Fatal("expected virtual item frame to exist after sync")
	}
	if got := s.extras().virtualFrameCount.Load(); got != 1 {
		t.Fatalf("virtualFrameCount = %d, want 1", got)
	}

	// Batched layer-1 update at the item frame's position must NOT remove the virtual item frame.
	s.BeginBatch()
	s.ViewBlockUpdate(pos, block.Water{Depth: 8}, 1)
	s.flushBlockUpdates()
	s.EndBatch()

	if !s.hasVirtualItemFrame(pos) {
		t.Fatal("layer-1 batched block update erroneously removed virtual item frame")
	}

	// Batched layer-0 non-frame update MUST remove the virtual item frame.
	s.BeginBatch()
	s.ViewBlockUpdate(pos, block.Air{}, 0)
	s.flushBlockUpdates()
	s.EndBatch()

	if s.hasVirtualItemFrame(pos) {
		t.Fatal("layer-0 batched air update did not remove virtual item frame")
	}
	if got := s.extras().virtualFrameCount.Load(); got != 0 {
		t.Fatalf("virtualFrameCount = %d, want 0", got)
	}
}

func TestMerchantAutoFillUnlimitedUsesAndLeftoverB(t *testing.T) {
	s, _, w, bc := newBundleTestEnv(t, world.GameModeSurvival)
	c := &merchantTestControllable{bundleTestControllable: bc}

	offers := []entity.MerchantOffer{
		{Input: item.NewStack(item.Emerald{}, 2), Output: item.NewStack(item.Bread{}, 4), Uses: 5, MaxUses: 0},
	}

	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		c.handle = tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}})).H()
		_ = s.inv.SetItem(0, item.NewStack(item.Emerald{}, 6))

		b := c.BeginMenu(s.nameMenuSlot)
		s.tryMoveTradeItems(b, offers, 0)
		b.Commit()

		inA, _ := s.ui.Item(menu.UITradeInputA)
		if !inA.Equal(item.NewStack(item.Emerald{}, 6)) {
			t.Fatalf("UITradeInputA = %v, want 6 emeralds for MaxUses=0 offer", inA)
		}

		// Fill all 36 main inventory slots (slot 0 holds emeralds matching CostA,
		// slots 1..35 hold stones). Place a leftover stick in UITradeInputB.
		_ = s.ui.SetItem(menu.UITradeInputA, item.Stack{})
		_ = s.ui.SetItem(menu.UITradeInputB, item.NewStack(item.Stick{}, 3))
		_ = s.inv.SetItem(0, item.NewStack(item.Emerald{}, 4))
		for i := 1; i < 36; i++ {
			_ = s.inv.SetItem(i, item.NewStack(block.Stone{}, 64))
		}

		b = c.BeginMenu(s.nameMenuSlot)
		s.tryMoveTradeItems(b, offers, 0)
		b.Commit()

		// Filling UITradeInputA freed slot 0, so the leftover stick from UITradeInputB
		// should have been moved into slot 0 instead of staying stuck or being lost.
		if inB, _ := s.ui.Item(menu.UITradeInputB); !inB.Empty() {
			t.Fatalf("UITradeInputB still has leftover %v after slot 0 freed", inB)
		}
		if slot0, _ := s.inv.Item(0); !slot0.Equal(item.NewStack(item.Stick{}, 3)) {
			t.Fatalf("inv[0] = %v, want returned leftover 3 sticks", slot0)
		}

		// When inventory is truly full even after filling A (emerald stack is larger
		// than max fill? Use non-comparable item in slot 0), UITradeInputB must retain
		// the leftover safely without losing it.
		for i := 0; i < 36; i++ {
			_ = s.inv.SetItem(i, item.NewStack(block.Stone{}, 64))
		}
		_ = s.ui.SetItem(menu.UITradeInputA, item.Stack{})
		_ = s.ui.SetItem(menu.UITradeInputB, item.NewStack(item.Stick{}, 2))

		b = c.BeginMenu(s.nameMenuSlot)
		s.tryMoveTradeItems(b, offers, 0)
		b.Commit()

		if inB, _ := s.ui.Item(menu.UITradeInputB); !inB.Equal(item.NewStack(item.Stick{}, 2)) {
			t.Fatalf("UITradeInputB leftover lost when inventory full: got %v", inB)
		}
	})
}

func TestForbiddenCreativeNestedAndNegativeFirework(t *testing.T) {
	data := javadata.Latest()
	spectralID, ok := data.ItemID("minecraft:spectral_arrow")
	if !ok {
		t.Fatal("missing minecraft:spectral_arrow")
	}
	bundleID, ok := data.ItemID("minecraft:bundle")
	if !ok {
		t.Fatal("missing minecraft:bundle")
	}
	crossbowID, ok := data.ItemID("minecraft:crossbow")
	if !ok {
		t.Fatal("missing minecraft:crossbow")
	}
	fireworkID, ok := data.ItemID("minecraft:firework_rocket")
	if !ok {
		t.Fatal("missing minecraft:firework_rocket")
	}
	appleID, ok := data.ItemID("minecraft:apple")
	if !ok {
		t.Fatal("missing minecraft:apple")
	}
	bundleCompID, ok := data.DataComponentTypeID("minecraft:bundle_contents")
	if !ok {
		t.Fatal("missing minecraft:bundle_contents")
	}
	chargedCompID, ok := data.DataComponentTypeID("minecraft:charged_projectiles")
	if !ok {
		t.Fatal("missing minecraft:charged_projectiles")
	}
	fireworksCompID, ok := data.DataComponentTypeID("minecraft:fireworks")
	if !ok {
		t.Fatal("missing minecraft:fireworks")
	}

	makeFirework := func(flight int32) v777.ItemStack {
		var w java.Writer
		w.VarInt(flight)
		return v777.ItemStack{
			Count:  1,
			ItemID: fireworkID,
			Patch: v777.DataComponentPatch{
				Added: []v777.DataComponent{{TypeID: fireworksCompID, Raw: append([]byte(nil), w.B...)}},
			},
		}
	}

	// Negative firework flight is rejected.
	negFW := makeFirework(-1)
	if !isForbiddenCreativeWireItem(data, negFW) {
		t.Fatal("expected firework with flight=-1 to be forbidden")
	}
	if san := sanitizeCreativeWirePatch(data, negFW.Patch); len(san.Added) != 0 {
		t.Fatalf("sanitizeCreativeWirePatch kept negative firework component: %+v", san.Added)
	}

	// Spectral arrow inside bundle (Value slice).
	spectral := v777.ItemStack{Count: 1, ItemID: spectralID}
	apple := v777.ItemStack{Count: 1, ItemID: appleID}
	bundleWithForbidden := v777.ItemStack{
		Count:  1,
		ItemID: bundleID,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{TypeID: bundleCompID, Value: []v777.ItemStack{apple, spectral}}},
		},
	}
	if !isForbiddenCreativeWireItem(data, bundleWithForbidden) {
		t.Fatal("expected bundle containing spectral_arrow to be forbidden")
	}
	sanBundle := sanitizeCreativeWirePatch(data, bundleWithForbidden.Patch)
	if len(sanBundle.Added) != 1 {
		t.Fatalf("sanBundle.Added len = %d, want 1", len(sanBundle.Added))
	}
	keptItems, ok := sanBundle.Added[0].Value.([]v777.ItemStack)
	if !ok || len(keptItems) != 1 || keptItems[0].ItemID != appleID {
		t.Fatalf("sanitized bundle contents = %#v, want [apple]", sanBundle.Added[0].Value)
	}

	// Negative-flight firework inside raw-encoded bundle_contents.
	var rawBuf java.Writer
	java.WriteSlice(&rawBuf, []v777.ItemStack{negFW}, func(w *java.Writer, s v777.ItemStack) {
		v777.EncodeItemStackTemplateWith(w, s, nil)
	})
	rawBundle := v777.ItemStack{
		Count:  1,
		ItemID: bundleID,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{TypeID: bundleCompID, Raw: append([]byte(nil), rawBuf.B...)}},
		},
	}
	if !isForbiddenCreativeWireItem(data, rawBundle) {
		t.Fatal("expected raw-encoded bundle containing flight=-1 firework to be forbidden")
	}

	// Spectral arrow inside crossbow charged_projectiles.
	crossbow := v777.ItemStack{
		Count:  1,
		ItemID: crossbowID,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{TypeID: chargedCompID, Value: []v777.ItemStack{spectral}}},
		},
	}
	if !isForbiddenCreativeWireItem(data, crossbow) {
		t.Fatal("expected crossbow charged with spectral_arrow to be forbidden")
	}

	// Exceeding max nesting depth is rejected.
	deep := apple
	for range maxCreativeNestingDepth + 2 {
		deep = v777.ItemStack{
			Count:  1,
			ItemID: bundleID,
			Patch: v777.DataComponentPatch{
				Added: []v777.DataComponent{{TypeID: bundleCompID, Value: []v777.ItemStack{deep}}},
			},
		}
	}
	if !isForbiddenCreativeWireItem(data, deep) {
		t.Fatal("expected over-nested bundle to be forbidden")
	}

	// Allowed nested bundle with apple.
	okBundle := v777.ItemStack{
		Count:  1,
		ItemID: bundleID,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{TypeID: bundleCompID, Value: []v777.ItemStack{apple}}},
		},
	}
	if isForbiddenCreativeWireItem(data, okBundle) {
		t.Fatal("expected bundle containing apple to be allowed")
	}
}

func TestPistonAnimationCleanupOnUnloadAndOverwrite(t *testing.T) {
	s, _ := newCapturingSession(t)
	pos := cube.Pos{2, 64, 2}
	jPos := java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])}

	// Extending north puts head at (2, 64, 1).
	s.handlePistonAction(pos, jPos, block.PistonAction{Facing: cube.FaceNorth, Extending: true})
	oldHead := pos.Side(cube.FaceNorth)

	// Overwrite with a new animation facing south -> oldHead must be cleaned up.
	s.handlePistonAction(pos, jPos, block.PistonAction{Facing: cube.FaceSouth, Extending: true})
	newHead := pos.Side(cube.FaceSouth)

	ex := s.extras()
	ex.mu.Lock()
	if _, ok := ex.animatingPistonHeads[oldHead]; ok {
		ex.mu.Unlock()
		t.Fatalf("stale headPos %v remained after handlePistonAction overwrite", oldHead)
	}
	if owner := ex.animatingPistonHeads[newHead]; owner != pos {
		ex.mu.Unlock()
		t.Fatalf("animatingPistonHeads[%v] = %v, want %v", newHead, owner, pos)
	}
	ex.mu.Unlock()

	// Unloading the chunk must remove piston and head entries in that chunk.
	cp := world.ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
	s.clearAnimatingPistonsInChunk(cp)

	ex.mu.Lock()
	if len(ex.animatingPistons) != 0 || len(ex.animatingPistonHeads) != 0 {
		ex.mu.Unlock()
		t.Fatalf("expected piston maps cleared on chunk unload, got pistons=%v heads=%v", ex.animatingPistons, ex.animatingPistonHeads)
	}
	ex.mu.Unlock()
}

func TestBundleClickErrorPropagationAndRightClickNonBundle(t *testing.T) {
	s, pkts, w, c := newBundleTestEnv(t, world.GameModeSurvival)

	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		// 1) Cursor has a full bundle with apples; target has an incomparable diamond.
		// Right-clicking should propagate ExtractFromBundle error, rollback, and resync.
		fullBundle := item.NewStack(item.Bundle{}, 1)
		fullBundle, _ = fullBundle.Item().(item.Bundle).Insert(fullBundle, item.NewStack(item.Apple{}, 4), 4)
		_ = s.ui.SetItem(menu.UICursor, fullBundle)
		_ = s.inv.SetItem(0, item.NewStack(item.Diamond{}, 1))

		pkts.mu.Lock()
		pkts.packets = nil
		pkts.mu.Unlock()

		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     36,
			ButtonNum:   1,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("handleContainerClick returned error: %v", err)
		}
		if got, _ := s.inv.Item(0); !got.Equal(item.NewStack(item.Diamond{}, 1)) {
			t.Fatalf("slot 0 mutated after failed extract: %v", got)
		}
		if got, _ := s.ui.Item(menu.UICursor); !got.Equal(fullBundle) {
			t.Fatalf("cursor mutated after failed extract: %v", got)
		}

		// 2) Right-click a bundle slot with a non-bundle item on cursor -> swaps (vanilla behavior).
		_ = s.inv.SetItem(1, fullBundle)
		_ = s.ui.SetItem(menu.UICursor, item.NewStack(item.Emerald{}, 2))
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     37,
			ButtonNum:   1,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c); err != nil {
			t.Fatalf("handleContainerClick right-click swap returned error: %v", err)
		}
		if got, _ := s.inv.Item(1); !got.Equal(item.NewStack(item.Emerald{}, 2)) {
			t.Fatalf("slot 1 = %v, want 2 emeralds after right-click swap", got)
		}
		if got, _ := s.ui.Item(menu.UICursor); !got.Equal(fullBundle) {
			t.Fatalf("cursor = %v, want bundle after right-click swap", got)
		}
	})
}

func TestViewEntityClearsDyingEntities(t *testing.T) {
	s, pkts := newCapturingSession(t)
	w := world.Config{}.New()
	defer w.Close()

	var pig *entity.Pig
	<-w.Exec(func(tx *world.Tx) {
		pig = tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}})).(*entity.Pig)
	})
	id := s.allocateEntityID(pig.H())
	ex := s.extras()
	ex.mu.Lock()
	ex.dyingEntities[id] = 1
	ex.dyingCount.Store(1)
	ex.mu.Unlock()

	s.ViewEntity(pig)
	if got := ex.dyingCount.Load(); got != 0 {
		t.Fatalf("dyingCount = %d after ViewEntity, want 0", got)
	}

	s.tickDyingEntities()
	s.flushPendingNow(t)
	pkts.mu.Lock()
	for _, pk := range pkts.packets {
		if rm, ok := pk.(*v777.PlayS2CRemoveEntitiesPacket); ok {
			pkts.mu.Unlock()
			t.Fatalf("revived entity was erroneously removed: %+v", rm)
		}
	}
	pkts.mu.Unlock()
}

type testEnum struct{ opts []string }

func (e testEnum) Type() string                { return "test_enum" }
func (e testEnum) Options(cmd.Source) []string { return e.opts }

func TestOverloadPrefixMatchesStripsMinecraftNamespace(t *testing.T) {
	params := []cmd.ParamInfo{
		{Name: "attr", Value: testEnum{opts: []string{"max_health", "movement_speed"}}},
	}
	if !overloadPrefixMatches(params, []string{"minecraft:max_health"}, nil) {
		t.Fatal("expected minecraft:max_health to match max_health enum option")
	}
	paramsNS := []cmd.ParamInfo{
		{Name: "attr", Value: testEnum{opts: []string{"minecraft:max_health"}}},
	}
	if !overloadPrefixMatches(paramsNS, []string{"max_health"}, nil) {
		t.Fatal("expected max_health to match minecraft:max_health enum option")
	}
	if overloadPrefixMatches(params, []string{"minecraft:armor"}, nil) {
		t.Fatal("expected minecraft:armor not to match max_health")
	}
}

func TestMinorFixesFoodSentSlotBoundsAndAttackGuard(t *testing.T) {
	s, _ := newCapturingSession(t)
	ex := s.extras()
	ex.mu.Lock()
	ex.foodSent = true
	ex.mu.Unlock()
	s.resetClientWorldState()
	ex.mu.Lock()
	sent := ex.foodSent
	ex.mu.Unlock()
	if sent {
		t.Fatal("expected foodSent reset to false in resetClientWorldState")
	}

	if got := translateContainerItemEntry(map[string]any{"Slot": -1, "id": "minecraft:stone", "Count": 1}, 0); got != nil {
		t.Fatalf("expected negative slot to be rejected, got %#v", got)
	}
	if got := translateContainerItemEntry(map[string]any{"Slot": 256, "id": "minecraft:stone", "Count": 1}, 0); got != nil {
		t.Fatalf("expected slot 256 to be rejected, got %#v", got)
	}

	if isArmorOrOffhandClick(&v777.PlayC2SContainerClickPacket{SlotNum: 10, ContainerIn: v777.ContainerInputPickup}) {
		t.Fatal("normal inventory slot 10 pickup should not be treated as armor/offhand click")
	}
	if !isArmorOrOffhandClick(&v777.PlayC2SContainerClickPacket{SlotNum: 6, ContainerIn: v777.ContainerInputPickup}) {
		t.Fatal("armor slot 6 should be treated as armor/offhand click")
	}
	if !isArmorOrOffhandClick(&v777.PlayC2SContainerClickPacket{SlotNum: 45, ContainerIn: v777.ContainerInputPickup}) {
		t.Fatal("offhand slot 45 should be treated as armor/offhand click")
	}
}
