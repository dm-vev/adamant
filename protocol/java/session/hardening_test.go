package session

import (
	"bytes"
	"math"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type reachDenyControllable struct {
	stubControllable
	usedOnBlock int
	broken      int
	swapped     int
	edits       []item.BookEdit
	heldMain    item.Stack
	heldOff     item.Stack
	dead        bool
	gm          world.GameMode
}

func (r *reachDenyControllable) CanReach(mgl64.Vec3) bool { return false }
func (r *reachDenyControllable) Dead() bool               { return r.dead }
func (r *reachDenyControllable) GameMode() world.GameMode {
	if r.gm == nil {
		return world.GameModeSurvival
	}
	return r.gm
}
func (r *reachDenyControllable) StartBreaking(cube.Pos, cube.Face) { r.broken++ }
func (r *reachDenyControllable) AbortBreaking()                    { r.broken++ }
func (r *reachDenyControllable) FinishBreaking()                   { r.broken++ }
func (r *reachDenyControllable) UseItemOnBlock(cube.Pos, cube.Face, mgl64.Vec3) {
	r.usedOnBlock++
}
func (r *reachDenyControllable) HeldItems() (item.Stack, item.Stack) { return r.heldMain, r.heldOff }
func (r *reachDenyControllable) SetHeldItems(main, off item.Stack) {
	r.swapped++
	r.heldMain, r.heldOff = main, off
}
func (r *reachDenyControllable) EditBook(_ int, edit item.BookEdit) error {
	r.edits = append(r.edits, edit)
	return nil
}

func TestInboxBytesLimitAndPerTickCap(t *testing.T) {
	srvRaw, cliRaw := net.Pipe()
	defer cliRaw.Close()
	s := New(java.NewConn(srvRaw), Config{}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	// Test per-tick cap in takeInbox.
	for range maxPacketsPerTick + 50 {
		s.receivePacket(v777.PlayC2SPlayerLoaded, []byte{})
	}
	batch, closed := s.takeInbox()
	if closed {
		t.Fatal("expected inbox to remain open under byte/count limits")
	}
	if len(batch) != maxPacketsPerTick {
		t.Fatalf("takeInbox len = %d, want %d", len(batch), maxPacketsPerTick)
	}
	rem, _ := s.takeInbox()
	if len(rem) != 50 {
		t.Fatalf("remaining len = %d, want 50", len(rem))
	}

	// Test byte overflow closes inbox and connection.
	big := make([]byte, maxInboxBytes/2+1)
	s.receivePacket(v777.PlayC2SPlayerLoaded, big)
	s.receivePacket(v777.PlayC2SPlayerLoaded, big)
	s.inboxMu.Lock()
	overflow := s.inboxClosed && s.inboxOverflow
	s.inboxMu.Unlock()
	if !overflow {
		t.Fatal("expected inbox byte overflow to close inbox")
	}
}

func TestEndBatchUnderflowAndCloseClearsBlockUpdates(t *testing.T) {
	s := newTestSession(t)
	s.EndBatch()
	s.EndBatch()
	s.packetsMu.Lock()
	hold := s.holdPackets
	s.packetsMu.Unlock()
	if hold != 0 {
		t.Fatalf("holdPackets = %d, want 0", hold)
	}

	s.blockUpdatesMu.Lock()
	s.blockUpdates[cube.Pos{1, 2, 3}] = 42
	s.blockUpdatesMu.Unlock()
	s.CloseConnection()
	s.blockUpdatesMu.Lock()
	n := len(s.blockUpdates)
	s.blockUpdatesMu.Unlock()
	if n != 0 {
		t.Fatalf("blockUpdates len after CloseConnection = %d, want 0", n)
	}
}

func TestActionReachCursorAndSwapGuards(t *testing.T) {
	s, _ := newCapturingSession(t)
	deny := &reachDenyControllable{}

	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       java.Position{X: 1000, Y: 64, Z: 1000},
		Direction: 255,
		Sequence:  1,
	}, nil, deny)
	if deny.broken != 0 {
		t.Fatalf("unreachable break invoked StartBreaking %d times", deny.broken)
	}

	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit:  v777.BlockHitResult{Pos: java.Position{X: 1000, Y: 64, Z: 1000}, CursorX: 0.5, CursorY: 0.5, CursorZ: 0.5},
	}, nil, deny)
	if deny.usedOnBlock != 0 {
		t.Fatalf("unreachable UseItemOn invoked UseItemOnBlock %d times", deny.usedOnBlock)
	}

	okReach := &stubControllable{}
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit:  v777.BlockHitResult{Pos: java.Position{X: 1, Y: 64, Z: 1}, CursorX: float32(math.NaN()), CursorY: 0.5, CursorZ: 0.5},
	}, nil, okReach)
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit:  v777.BlockHitResult{Pos: java.Position{X: 1, Y: 64, Z: 1}, CursorX: 1.6, CursorY: 0.5, CursorZ: 0.5},
	}, nil, okReach)

	// Swap blocked when dead, spectator, or locked in slot.
	deny.dead = true
	deny.heldMain = item.NewStack(item.Diamond{}, 1)
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionSwapItemWithOffhand}, nil, deny)
	deny.dead = false
	deny.gm = world.GameModeSpectator
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionSwapItemWithOffhand}, nil, deny)
	deny.gm = world.GameModeSurvival
	deny.heldMain = item.NewStack(item.Diamond{}, 1).WithLockMode(item.LockInSlot)
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionSwapItemWithOffhand}, nil, deny)
	if deny.swapped != 0 {
		t.Fatalf("guarded swap mutated held items %d times", deny.swapped)
	}
}

func TestEditBookAtomicValidation(t *testing.T) {
	s := newTestSession(t)
	s.inv = inventory.New(36, nil)
	_ = s.inv.SetItem(0, item.NewStack(item.BookAndQuill{}, 1))
	c := &reachDenyControllable{}

	// Invalid slot.
	_ = s.handleEditBook(&v777.PlayC2SEditBookPacket{Slot: 99, Pages: []string{"ok"}}, nil, c)
	// Invalid UTF-8 page alongside valid title must not call EditBook at all.
	_ = s.handleEditBook(&v777.PlayC2SEditBookPacket{
		Slot:  0,
		Pages: []string{"good", string([]byte{0xff, 0xfe})},
		Title: java.Some("Title"),
	}, nil, c)
	// Too long title must not mutate pages first.
	_ = s.handleEditBook(&v777.PlayC2SEditBookPacket{
		Slot:  0,
		Pages: []string{"good"},
		Title: java.Some(strings.Repeat("a", item.MaxBookTitleLength+5)),
	}, nil, c)
	if len(c.edits) != 0 {
		t.Fatalf("expected atomic rejection of invalid book edit, got %d EditBook calls", len(c.edits))
	}
}

func TestItemCodecAndCreativeMemCaps(t *testing.T) {
	tbl := versions.Model().Table()
	stoneID, _ := tbl.ItemID("minecraft:stone")
	nameID, _ := tbl.DataComponentTypeID("minecraft:custom_name")
	loreID, _ := tbl.DataComponentTypeID("minecraft:lore")

	// Deeply nested NBT text component should terminate cleanly and respect caps.
	deep := map[string]any{"text": "leaf"}
	for range 40 {
		deep = map[string]any{"text": "x", "extra": []any{deep}}
	}
	bigLore := make([]any, 100)
	for i := range bigLore {
		bigLore[i] = strings.Repeat("é", 200)
	}
	st := decodeItemStack(tbl, v777.ItemStack{
		ItemID: stoneID,
		Count:  500,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{
				{TypeID: nameID, Value: deep},
				{TypeID: loreID, Value: bigLore},
			},
		},
	})
	if st.Count() != 64 {
		t.Fatalf("decoded stone count = %d, want clamped 64", st.Count())
	}
	if len(st.CustomName()) > maxCustomNameBytes || !utf8.ValidString(st.CustomName()) {
		t.Fatalf("custom name cap violated: len=%d valid=%v", len(st.CustomName()), utf8.ValidString(st.CustomName()))
	}
	if len(st.Lore()) > maxLoreLines {
		t.Fatalf("lore line cap violated: len=%d", len(st.Lore()))
	}
	for _, line := range st.Lore() {
		if len(line) > maxLoreLineBytes || !utf8.ValidString(line) {
			t.Fatalf("lore line byte cap violated: len=%d valid=%v", len(line), utf8.ValidString(line))
		}
	}

	// creativeMem drops unknown components and caps total Raw bytes.
	patch := sanitizeCreativeWirePatch(tbl, v777.DataComponentPatch{
		Added: []v777.DataComponent{
			{TypeID: 99999, Raw: bytes.Repeat([]byte{1}, 64)},
			{TypeID: nameID, Raw: bytes.Repeat([]byte{2}, maxCreativePatchBytes+1)},
			{TypeID: nameID, Raw: bytes.Repeat([]byte{3}, 128)},
		},
	})
	if len(patch.Added) != 1 || len(patch.Added[0].Raw) != 128 {
		t.Fatalf("sanitizeCreativeWirePatch unexpected result: %+v", patch.Added)
	}
}

func TestAcceptTeleportation777UsesAuthoritativePosRot(t *testing.T) {
	p777, _ := versions.ByNumber(777)
	s, _ := newCapturingSession(t)
	s.proto = p777
	s.data = p777.Table()
	s.wireCodec = p777.Wire
	c := &stubControllable{s: s, handle: newFakeHandle("minecraft:player", mgl64.Vec3{})}

	authPos := mgl64.Vec3{10, 70, 20}
	s.sendSelfTeleport(authPos, 45, -10, true)

	err := s.handleAcceptTeleportation(&v777.PlayC2SAcceptTeleportationPacket{
		IDField: 1,
		PosRot: v777.PositionAndRotation{
			Pos:   v777.Vec3{X: 9999, Y: 200, Z: -9999},
			Yaw:   170,
			Pitch: 80,
		},
	}, nil, c)
	if err != nil {
		t.Fatalf("handleAcceptTeleportation err: %v", err)
	}
	if len(c.moves) != 1 || c.moves[0].Position != authPos || c.moves[0].Rotation != (cube.Rotation{45, -10}) {
		t.Fatalf("777 teleport ack used client-claimed pos/rot: %+v", c.moves)
	}
}

func TestEntityGuardsAndNoResurrection(t *testing.T) {
	s, pkts := newCapturingSession(t)
	if got := s.allocateEntityID(nil); got != 0 {
		t.Fatalf("allocateEntityID(nil) = %d, want 0", got)
	}
	s.StopShowingEntity(&fakeLivingEntity{})
	s.StartShowingEntity(&fakeLivingEntity{})

	h := newFakeHandle("minecraft:zombie", mgl64.Vec3{0, 64, 0})
	e := &fakeLivingEntity{handle: h}
	s.ViewEntityMovement(e, mgl64.Vec3{1, 64, 1}, cube.Rotation{}, true)
	s.ViewEntityState(e)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected untracked entity updates to be skipped, got %d packets", len(got))
	}
	if _, ok := s.lookupEntityID(h); ok {
		t.Fatal("untracked entity was resurrected by viewer update")
	}

	// Wraparound skips <= selfEntityID.
	s.nextEntityID.Store(math.MaxInt32)
	id := s.allocateEntityID(h)
	if id <= selfEntityID {
		t.Fatalf("wrapped entity ID = %d, want > %d", id, selfEntityID)
	}
	// NaN movement dropped.
	s.ViewEntityMovement(e, mgl64.Vec3{math.NaN(), 64, 0}, cube.Rotation{}, true)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected NaN movement to be dropped, got %d packets", len(got))
	}
}

func TestMiscPlayValidationAndRateLimit(t *testing.T) {
	s, pkts := newCapturingSession(t)
	s.mainHand.Store(1)
	_ = s.handleClientInformation(&v777.PlayC2SClientInformationPacket{MainHand: 9}, nil, nil)
	if s.mainHand.Load() != 1 {
		t.Fatalf("invalid MainHand overwrote state: %d", s.mainHand.Load())
	}

	s.chunksPerTick.Store(7)
	s.handleChunkBatchReceived(float32(math.NaN()))
	s.handleChunkBatchReceived(float32(math.Inf(1)))
	if s.chunksPerTick.Load() != 7 {
		t.Fatalf("non-finite DesiredChunksPerTick overwrote chunksPerTick: %d", s.chunksPerTick.Load())
	}

	// CloseMenu clears stale menu interaction state.
	s.menu.Store(&menu.Menu{})
	ex := s.extras()
	ex.mu.Lock()
	ex.dragSlots = []int16{1, 2}
	ex.anvilName = "foo"
	ex.selectedTrade = 3
	ex.selectedStonecutter = 4
	ex.mu.Unlock()
	s.CloseMenu(nil, true)
	ex.mu.Lock()
	dirty := len(ex.dragSlots) != 0 || ex.anvilName != "" || ex.selectedTrade != 0 || ex.selectedStonecutter != 0
	ex.mu.Unlock()
	if dirty {
		t.Fatal("CloseMenu did not clear dragSlots/anvilName/selectedTrade/selectedStonecutter")
	}

	// Invalid sign slot ignored.
	_ = s.handleSignUpdate(&v777.PlayC2SSignUpdatePacket{Slot: 99}, nil, &stubControllable{})
	// Rate limiter allows burst and rejects excess.
	now := time.Now()
	var tb tokenBucket
	allowed := 0
	for range 15 {
		if tb.allow(now, 5, 10) {
			allowed++
		}
	}
	if allowed != 10 {
		t.Fatalf("tokenBucket allowed %d, want 10", allowed)
	}
	_ = pkts.drain()
}

type shieldTestControllable struct {
	stubControllable
	mainHand      item.Stack
	offHand       item.Stack
	sneaking      bool
	usedMain      int
	usedOff       int
	usedOffBlock  int
	usedOffEntity int
	released      int
	aborted       int
	swapped       int
}

func (c *shieldTestControllable) HeldItems() (item.Stack, item.Stack) { return c.mainHand, c.offHand }
func (c *shieldTestControllable) SetHeldItems(m, o item.Stack) {
	c.swapped++
	c.mainHand, c.offHand = m, o
}
func (c *shieldTestControllable) Sneaking() bool  { return c.sneaking }
func (c *shieldTestControllable) StartSneaking()  { c.sneaking = true }
func (c *shieldTestControllable) StopSneaking()   { c.sneaking = false }
func (c *shieldTestControllable) UseItem()        { c.usedMain++ }
func (c *shieldTestControllable) UseOffHandItem() { c.usedOff++ }
func (c *shieldTestControllable) UseOffHandItemOnBlock(cube.Pos, cube.Face, mgl64.Vec3) {
	c.usedOffBlock++
}
func (c *shieldTestControllable) UseOffHandItemOnEntity(world.Entity) bool {
	c.usedOffEntity++
	return true
}
func (c *shieldTestControllable) UsingItem() bool          { return false }
func (c *shieldTestControllable) ReleaseItem()             { c.released++ }
func (c *shieldTestControllable) AbortBreaking()           { c.aborted++ }
func (c *shieldTestControllable) CanReach(mgl64.Vec3) bool { return false }

func TestAuditFixesActionSwapCursorShieldAndFrostbite(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)
	s.offHand = inventory.New(1, nil)
	s.offHand.SlotValidatorFunc(func(st item.Stack, _ int) bool {
		if st.Empty() {
			return true
		}
		oh, ok := st.Item().(item.OffHand)
		return ok && oh.OffHand()
	})
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	shield := item.NewStack(item.Shield{}, 1)
	_ = s.inv.SetItem(0, sword)

	c := &shieldTestControllable{mainHand: sword}
	// F swap with non-offhand diamond sword must not delete sword.
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionSwapItemWithOffhand}, nil, c)
	if got, _ := s.inv.Item(0); !got.Equal(sword) {
		t.Fatalf("main hand sword lost after rejected swap: got %v", got)
	}

	// Abort/Stop destroy out of reach still clear breaking and call AbortBreaking.
	s.setBreaking(cube.Pos{1, 64, 1}, cube.FaceUp)
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionAbortDestroyBlock, Pos: java.Position{X: 999, Y: 64, Z: 999}}, nil, c)
	if s.isBreaking() || c.aborted != 1 {
		t.Fatalf("AbortDestroyBlock out of reach failed: breaking=%v aborted=%d", s.isBreaking(), c.aborted)
	}
	s.setBreaking(cube.Pos{1, 64, 1}, cube.FaceUp)
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionStopDestroyBlock, Pos: java.Position{X: 999, Y: 64, Z: 999}}, nil, c)
	if s.isBreaking() || c.aborted != 2 {
		t.Fatalf("StopDestroyBlock out of reach failed: breaking=%v aborted=%d", s.isBreaking(), c.aborted)
	}

	// Cursor bounds accept vanilla slack [-0.5000001, 1.5000001] and reject outside.
	for _, v := range []float32{-0.5, 0, 0.5, 1, 1.5} {
		if !validCursorCoord(v) {
			t.Fatalf("validCursorCoord(%v) = false, want true", v)
		}
	}
	for _, v := range []float32{-0.6, 1.6, float32(math.NaN()), float32(math.Inf(1))} {
		if validCursorCoord(v) {
			t.Fatalf("validCursorCoord(%v) = true, want false", v)
		}
	}

	// Off-hand shield blocking delegates to UseOffHandItem without forcing sneak.
	c.mainHand = item.Stack{}
	c.offHand = shield
	_ = s.handleUseItem(&v777.PlayC2SUseItemPacket{Hand: v777.HandOff}, nil, c)
	if c.usedOff != 1 || c.sneaking || c.usedMain != 0 {
		t.Fatalf("off-hand shield block failed: usedOff=%d sneak=%v usedMain=%d",
			c.usedOff, c.sneaking, c.usedMain)
	}
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionReleaseUseItem}, nil, c)
	if c.released != 1 || c.sneaking {
		t.Fatalf("releasing off-hand shield failed: released=%d sneak=%v", c.released, c.sneaking)
	}

	// Main-hand shield blocking delegates to UseItem without forcing sneak.
	c.mainHand = shield
	c.offHand = item.Stack{}
	_ = s.handleUseItem(&v777.PlayC2SUseItemPacket{Hand: v777.HandMain}, nil, c)
	if c.usedMain != 1 || c.sneaking {
		t.Fatalf("main-hand shield block failed: usedMain=%d sneak=%v", c.usedMain, c.sneaking)
	}
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionReleaseUseItem}, nil, c)
	if c.released != 2 {
		t.Fatalf("releasing main-hand shield failed: released=%d", c.released)
	}

	// Frostbite baby metadata ID is registered.
	if _, ok := zombieLikeBabyIDs["minecraft:frostbite"]; !ok {
		t.Fatal("minecraft:frostbite missing from zombieLikeBabyIDs")
	}

	// Creative patch byte limit capped at 16 KiB per slot.
	if maxCreativePatchBytes != 16<<10 {
		t.Fatalf("maxCreativePatchBytes = %d, want %d", maxCreativePatchBytes, 16<<10)
	}

	// Waterlogged non-waterloggable block (stone) maps to non-waterlogged Java state, not air.
	bm := blockMapFor(world.DefaultBlockRegistry)
	stoneRID := bm.reg.BlockRuntimeID(block.Stone{})
	dryStone, _ := bm.mapCell(stoneRID, bm.airRID, 0)
	wetStone, _ := bm.mapCell(stoneRID, bm.waterSourceRID, 0)
	if dryStone == 0 || wetStone != dryStone {
		t.Fatalf("waterlogged stone mapped to %d, want dry stone %d", wetStone, dryStone)
	}
}
