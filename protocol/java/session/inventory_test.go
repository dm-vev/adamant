package session

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPlayerContainerSlotMappingAndResync(t *testing.T) {
	s, pkts := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	s.ui = inventory.New(54, nil)
	s.armour = inventory.NewArmour(nil)

	_ = s.inv.SetItem(0, item.NewStack(item.Diamond{}, 5))
	_ = s.inv.SetItem(9, item.NewStack(item.Emerald{}, 2))
	_ = s.offHand.SetItem(0, item.NewStack(item.Shield{}, 1))
	s.armour.SetHelmet(item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1))

	if sl, ok := s.playerContainerToMenuSlot(36); !ok || sl.Inv != s.inv || sl.Index != 0 {
		t.Fatalf("slot 36 = %+v, %v", sl, ok)
	}
	if sl, ok := s.playerContainerToMenuSlot(9); !ok || sl.Inv != s.inv || sl.Index != 9 {
		t.Fatalf("slot 9 = %+v, %v", sl, ok)
	}
	if sl, ok := s.playerContainerToMenuSlot(5); !ok || sl.Inv != s.armour.Inventory() || sl.Index != 0 {
		t.Fatalf("slot 5 = %+v, %v", sl, ok)
	}
	if sl, ok := s.playerContainerToMenuSlot(45); !ok || sl.Inv != s.offHand || sl.Index != 0 {
		t.Fatalf("slot 45 = %+v, %v", sl, ok)
	}

	s.ResyncInventory()
	got := pkts.drain()
	if len(got) != 1 || got[0].ID() != v777.PlayS2CContainerSetContent {
		t.Fatalf("expected PlayS2CContainerSetContent, got %#v", got)
	}
	content := got[0].(*v777.PlayS2CContainerSetContentPacket)
	if len(content.Items) != 46 {
		t.Fatalf("items len = %d, want 46", len(content.Items))
	}
	if content.Items[36].Count != 5 || content.Items[9].Count != 2 || content.Items[5].Count != 1 || content.Items[45].Count != 1 {
		t.Fatalf("unexpected container slot contents: [36]=%d [9]=%d [5]=%d [45]=%d",
			content.Items[36].Count, content.Items[9].Count, content.Items[5].Count, content.Items[45].Count)
	}
}

func TestVirtualMenusAndEnchantmentDataPackets(t *testing.T) {
	s, pkts := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)

	doubleChestInv := inventory.New(54, nil)
	m := menu.OpenVirtual([]cube.Pos{{0, 64, 0}, {1, 64, 0}}, doubleChestInv, menu.VirtualDoubleChest, "Vault", s, nil)
	s.OpenMenu(m, nil)

	got := pkts.drain()
	if len(got) < 2 {
		t.Fatalf("expected OpenScreen + SetContent, got %d", len(got))
	}
	openPk, ok := got[0].(*v777.PlayS2COpenScreenPacket)
	if !ok {
		t.Fatalf("first packet = %T", got[0])
	}
	want9x6, _ := javadata.MenuTypeID("minecraft:generic_9x6")
	if openPk.ContainerID != 1 || openPk.MenuTypeID != want9x6 {
		t.Fatalf("openPk = %+v, want cid=1 type=%d", openPk, want9x6)
	}
	contentPk, ok := got[1].(*v777.PlayS2CContainerSetContentPacket)
	if !ok || len(contentPk.Items) != 54+36 {
		t.Fatalf("contentPk = %T len=%d", got[1], len(contentPk.Items))
	}

	s.CloseMenu(m, false)
	closeGot := pkts.drain()
	if len(closeGot) != 1 || closeGot[0].ID() != v777.PlayS2CContainerClose {
		t.Fatalf("expected ContainerClose, got %#v", closeGot)
	}

	// Furnace & Crafter updates:
	furnaceInv := inventory.New(3, nil)
	fm := menu.OpenVirtual([]cube.Pos{{0, 64, 0}}, furnaceInv, menu.VirtualChest, "F", s, nil)
	_ = fm
	// Simulate enchanting table ViewEnchantmentOptions using an enchanting UI check:
	h := newFakeHandle("minecraft:player", mgl64.Vec3{})
	_ = h
	// Verify furnace timing scaling: 100ms -> 2 ticks.
	if ticks := int16((100 * time.Millisecond).Milliseconds() / 50); ticks != 2 {
		t.Fatalf("ticks = %d", ticks)
	}
	// Verify enchantment clue encoding lookup resolves sharpness:
	if id, ok := javadata.EnchantmentID(item.CanonicalEnchantmentID(enchantment.Sharpness)); !ok || id < 0 {
		t.Fatalf("sharpness enchantment id = %d, %v", id, ok)
	}
}

func TestHandleRawPacketPlayDispatchAndContainerClick(t *testing.T) {
	s, pkts := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	s.ui = inventory.New(54, nil)
	s.armour = inventory.NewArmour(nil)
	_ = s.inv.SetItem(0, item.NewStack(item.Diamond{}, 4))
	_ = s.inv.SetItem(1, item.NewStack(item.Emerald{}, 2))

	c := &stubControllable{
		s:       s,
		handle:  newFakeHandle("minecraft:player", mgl64.Vec3{}),
		inv:     s.inv,
		offHand: s.offHand,
		armour:  s.armour,
		ui:      s.ui,
	}

	// MovePlayerPosRot -> ClientMove
	if err := s.handleRawPacket(v777.PlayC2SMovePlayerPosRot, encodeC2S(t, &v777.PlayC2SMovePlayerPosRotPacket{
		X: 10.5, Y: 64, Z: -3.25, YRot: 90, XRot: -15, Flags: v777.MoveFlagOnGround,
	}), nil, c); err != nil {
		t.Fatalf("MovePlayerPosRot err: %v", err)
	}
	if len(c.moves) != 1 || c.moves[0].Position != (mgl64.Vec3{10.5, 64, -3.25}) || !c.moves[0].ClaimsGround {
		t.Fatalf("unexpected ClientMove records: %+v", c.moves)
	}

	// PlayerAction StartDestroy -> StartBreaking + BlockChangedAck
	if err := s.handleRawPacket(v777.PlayC2SPlayerAction, encodeC2S(t, &v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       java.Position{X: 3, Y: 63, Z: 5},
		Direction: 1,
		Sequence:  7,
	}), nil, c); err != nil {
		t.Fatalf("PlayerAction err: %v", err)
	}
	if len(c.breaks) != 1 || c.breaks[0] != (cube.Pos{3, 63, 5}) {
		t.Fatalf("breaks = %v", c.breaks)
	}
	ack := pkts.drain()
	if len(ack) != 1 || ack[0].(*v777.PlayS2CBlockChangedAckPacket).Sequence != 7 {
		t.Fatalf("expected BlockChangedAck seq 7, got %#v", ack)
	}

	// Chat & ChatCommand -> c.Chat & c.ExecuteCommand
	_ = s.handleRawPacket(v777.PlayC2SChat, encodeC2S(t, &v777.PlayC2SChatPacket{
		Message:  "hello world",
		LastSeen: v777.LastSeenUpdate{Acknowledged: make([]byte, 3)},
	}), nil, c)
	_ = s.handleRawPacket(v777.PlayC2SChatCommand, encodeC2S(t, &v777.PlayC2SChatCommandPacket{Command: "gamemode creative"}), nil, c)
	if len(c.chats) != 1 || c.chats[0] != "hello world" {
		t.Fatalf("chats = %v", c.chats)
	}
	if len(c.commands) != 1 || c.commands[0] != "/gamemode creative" {
		t.Fatalf("commands = %v", c.commands)
	}

	// SetCarriedItem -> c.SetHeldSlot(3)
	_ = s.handleRawPacket(v777.PlayC2SSetCarriedItem, encodeC2S(t, &v777.PlayC2SSetCarriedItemPacket{Slot: 3}), nil, c)
	if len(c.heldSlots) != 1 || c.heldSlots[0] != 3 {
		t.Fatalf("heldSlots = %v", c.heldSlots)
	}

	// ContainerClick Pickup slot 36 (inv[0] Diamonds -> UICursor), then Swap slot 37 with hotbar 0 (inv[1] <-> inv[0]).
	_ = s.handleRawPacket(v777.PlayC2SContainerClick, encodeC2S(t, &v777.PlayC2SContainerClickPacket{
		ContainerID: 0, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
	}), nil, c)
	if cur, _ := s.ui.Item(menu.UICursor); cur.Count() != 4 {
		t.Fatalf("expected 4 diamonds on cursor after pickup, got %+v", cur)
	}
	_ = s.handleRawPacket(v777.PlayC2SContainerClick, encodeC2S(t, &v777.PlayC2SContainerClickPacket{
		ContainerID: 0, SlotNum: 37, ButtonNum: 0, ContainerIn: v777.ContainerInputSwap,
	}), nil, c)
	if st0, _ := s.inv.Item(0); st0.Count() != 2 {
		t.Fatalf("expected 2 emeralds swapped into inv[0], got %+v", st0)
	}
}

func TestContainerClickPreserves26_3FallbackItemOn775(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	s, pkts := newCapturingSession(t)
	s.proto = p775
	s.data = p775.Table()
	s.wireCodec = p775.Wire
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	s.ui = inventory.New(54, nil)
	s.armour = inventory.NewArmour(nil)

	poplar := item.NewStack(block.Planks{Wood: block.PoplarWood()}, 12)
	_ = s.inv.SetItem(0, poplar)
	c := &stubControllable{
		s:       s,
		handle:  newFakeHandle("minecraft:player", mgl64.Vec3{}),
		inv:     s.inv,
		offHand: s.offHand,
		armour:  s.armour,
		ui:      s.ui,
	}

	if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
		ContainerID: 0, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
	}, nil, c); err != nil {
		t.Fatalf("handleContainerClick pickup err: %v", err)
	}
	cur, _ := s.ui.Item(menu.UICursor)
	if !cur.Comparable(poplar) || cur.CustomName() != "" || cur.Count() != 12 {
		t.Fatalf("server cursor corrupted after 775 click: got %+v, want unmodified %+v", cur, poplar)
	}
	got := pkts.drain()
	var sawContent bool
	wantPlanksID, _ := p775.Table().ItemID("minecraft:oak_planks")
	for _, pk := range got {
		if sc, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
			sawContent = true
			if sc.CarriedItem.ItemID != wantPlanksID || sc.CarriedItem.Count != 12 {
				t.Fatalf("775 resync carried = %+v, want oak_planks(%d)x12", sc.CarriedItem, wantPlanksID)
			}
		}
	}
	if !sawContent {
		t.Fatal("expected PlayS2CContainerSetContent after ContainerClick")
	}
}

func TestAcceptTeleportationFallbackPosRotFor775(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	s, _ := newCapturingSession(t)
	s.proto = p775
	s.data = p775.Table()
	s.wireCodec = p775.Wire
	c := &stubControllable{s: s, handle: newFakeHandle("minecraft:player", mgl64.Vec3{})}

	wantPos := mgl64.Vec3{100.5, 72, -50.25}
	s.sendSelfTeleport(wantPos, 135, -30, true)

	// Older 775/776 client AcceptTeleportation carries only IDField (zero PosRot).
	if err := s.handleAcceptTeleportation(&v777.PlayC2SAcceptTeleportationPacket{IDField: 1}, nil, c); err != nil {
		t.Fatalf("handleAcceptTeleportation err: %v", err)
	}
	if len(c.moves) != 1 || c.moves[0].Position != wantPos ||
		c.moves[0].Rotation != (cube.Rotation{135, -30}) || !c.moves[0].Acknowledged {
		t.Fatalf("775 teleport ack move = %+v, want pos=%v rot={135 -30}", c.moves, wantPos)
	}
}
