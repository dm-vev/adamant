package session

import (
	"bytes"
	"context"
	"encoding/gob"
	"io"
	"log/slog"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/protocol/bedrock/netconn"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

func TestSanitizeClientItemNBTStripsDragonflyDataAndBounds(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	gobPayload := buf.Bytes()

	// Build nested tag deeper than maxClientItemNBTDepth with dragonflyData at multiple levels.
	deep := map[string]any{"dragonflyData": gobPayload, "keep": int32(1)}
	for range maxClientItemNBTDepth + 4 {
		deep = map[string]any{"Items": []any{deep}, "dragonflyData": gobPayload}
	}
	// Build wide Items list exceeding maxClientItemNestedEntries.
	many := make([]any, maxClientItemNestedEntries+20)
	for i := range many {
		many[i] = map[string]any{"Name": "minecraft:stone", "dragonflyData": gobPayload}
	}
	root := map[string]any{
		"dragonflyData": gobPayload,
		"ChargedItem":   map[string]any{"Name": "minecraft:arrow", "tag": map[string]any{"dragonflyData": gobPayload}},
		"Items":         many,
		"deep":          deep,
	}

	sanitized := sanitizeClientItemNBT(root)
	if _, exists := sanitized["dragonflyData"]; exists {
		t.Fatal("top-level dragonflyData was not stripped")
	}
	if charged, ok := sanitized["ChargedItem"].(map[string]any); ok {
		if tag, ok := charged["tag"].(map[string]any); ok {
			if _, exists := tag["dragonflyData"]; exists {
				t.Fatal("nested ChargedItem dragonflyData was not stripped")
			}
		}
	}
	if items, ok := sanitized["Items"].([]any); ok {
		if len(items) > maxClientItemNestedEntries {
			t.Fatalf("nested Items length = %d, exceeds cap %d", len(items), maxClientItemNestedEntries)
		}
		for i, elem := range items {
			if _, exists := elem.(map[string]any)["dragonflyData"]; exists {
				t.Fatalf("Items[%d] still has dragonflyData", i)
			}
		}
	}

	// End-to-end stackToItem must not decode dragonflyData into stack values.
	s := testSession("nbt")
	s.br = world.DefaultBlockRegistry
	wt := s.tables()
	rid, meta, ok := wt.itemRuntimeID(item.Apple{})
	if !ok {
		t.Fatal("apple runtime id not found")
	}
	st := stackToItem(wt, mc.ItemStack{
		NetworkID:     rid,
		MetadataValue: uint32(meta),
		Count:         1,
		NBTData:       map[string]any{"dragonflyData": gobPayload},
	})
	if _, ok := st.Value("k"); ok {
		t.Fatal("stackToItem decoded untrusted dragonflyData into stack values")
	}
}

func TestMobEquipmentAndInventoryTransactionRejectInvalidHotbar(t *testing.T) {
	t.Parallel()
	s := testSession("hotbar")
	s.br = world.DefaultBlockRegistry
	s.inv = inventory.New(36, nil)

	if err := (&MobEquipmentHandler{}).Handle(&mc.MobEquipmentPacket{
		EntityRuntimeID: selfEntityRuntimeID,
		InventorySlot:   9,
		WindowID:        mc.WindowIDInventory,
	}, s, nil, nil); err == nil {
		t.Fatal("MobEquipmentHandler accepted InventorySlot 9")
	}

	for _, slot := range []int32{-1, 9} {
		txPk := &mc.InventoryTransactionPacket{
			TransactionData: &mc.UseItemTransactionData{HotBarSlot: slot},
		}
		if err := (&InventoryTransactionHandler{}).Handle(txPk, s, nil, nil); err == nil {
			t.Fatalf("InventoryTransactionHandler accepted UseItem HotBarSlot %d", slot)
		}
	}
}

func TestItemStackRequestCapsAndPendingSlotIndex(t *testing.T) {
	t.Parallel()
	s := testSession("isr")
	h := &ItemStackRequestHandler{}

	tooManyReqs := &mc.ItemStackRequestPacket{Requests: make([]mc.ItemStackRequest, maxItemStackRequestsPerPacket+1)}
	if err := h.Handle(tooManyReqs, s, nil, nil); err == nil {
		t.Fatal("accepted packet exceeding maxItemStackRequestsPerPacket")
	}

	tooManyActions := &mc.ItemStackRequestPacket{
		Requests: []mc.ItemStackRequest{{
			RequestID: 1,
			Actions:   make([]mc.StackRequestAction, maxItemStackActionsPerRequest+1),
		}},
	}
	if err := h.Handle(tooManyActions, s, nil, nil); err == nil {
		t.Fatal("accepted request exceeding maxItemStackActionsPerRequest")
	}

	reqs := make([]mc.ItemStackRequest, 5)
	for i := range reqs {
		reqs[i] = mc.ItemStackRequest{RequestID: int32(i + 1), Actions: make([]mc.StackRequestAction, maxItemStackActionsPerRequest)}
	}
	if err := h.Handle(&mc.ItemStackRequestPacket{Requests: reqs}, s, nil, nil); err == nil {
		t.Fatal("accepted packet exceeding maxItemStackActionsPerPacket")
	}

	for _, slot := range []int32{-1, 9} {
		if err := h.handleMineBlock(&mc.MineBlockStackRequestAction{HotbarSlot: slot}, s, nil); err == nil {
			t.Fatalf("handleMineBlock accepted HotbarSlot %d", slot)
		}
	}

	// Verify O(1) pendingSlotReqs index acknowledges and cleans up entries.
	s.inv = inventory.New(36, nil)
	h.current = time.Now()
	h.currentRequest = -7
	st := item.NewStack(item.Apple{}, 1)
	h.recordChange(mc.ContainerHotBar, 3, s.inv, st)
	slotInfo := mc.StackRequestSlotInfo{
		Container:      mc.FullContainerName{ContainerID: mc.ContainerHotBar},
		Slot:           3,
		StackNetworkID: -7,
	}
	if _, err := h.resolveID(s.inv, slotInfo); err != nil {
		t.Fatalf("resolveID failed for recorded change: %v", err)
	}
	ackSlot := mc.StackRequestSlotInfo{
		Container:      mc.FullContainerName{ContainerID: mc.ContainerHotBar},
		Slot:           3,
		StackNetworkID: 1,
	}
	if err := h.tryAcknowledgeChanges(s, nil, ackSlot); err != nil {
		t.Fatalf("tryAcknowledgeChanges: %v", err)
	}
	if _, err := h.resolveID(s.inv, slotInfo); err == nil {
		t.Fatal("change still present after tryAcknowledgeChanges")
	}
	if len(h.pendingSlotReqs) != 0 {
		t.Fatalf("pendingSlotReqs leaked %d entries", len(h.pendingSlotReqs))
	}
}

func TestSubChunkRequestHardCapDedupeAndByteBudget(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	s, _ := gatedSession(t, w, []world.ChunkPos{{0, 0}})

	tooMany := &mc.SubChunkRequestPacket{Offsets: make([]mc.SubChunkOffset, maxHardQueuedSubChunks+1)}
	do(t, w, func(tx *world.Tx) {
		if err := (&SubChunkRequestHandler{}).Handle(tooMany, s, tx, nil); err == nil {
			t.Fatal("accepted SubChunkRequest exceeding maxHardQueuedSubChunks")
		}
	})

	dups := &mc.SubChunkRequestPacket{
		Offsets: []mc.SubChunkOffset{{0, 0, 0}, {0, 1, 0}, {0, 0, 0}, {0, 1, 0}, {1, 0, 0}},
	}
	do(t, w, func(tx *world.Tx) {
		if err := (&SubChunkRequestHandler{}).Handle(dups, s, tx, nil); err != nil {
			t.Fatalf("Handle dup offsets: %v", err)
		}
	})
	if s.subChunkOffsets != 3 {
		t.Fatalf("deduplicated queued offsets = %d, want 3", s.subChunkOffsets)
	}

	// Pre-fill chunkBytes to maxSubChunkBytesPerTick and ensure sendSubChunks sends nothing.
	do(t, w, func(tx *world.Tx) {
		s.chunkBytes = maxSubChunkBytesPerTick
		s.sendSubChunks(tx, math.MaxInt32)
	})
	if pk := s.testPacket(); pk != nil {
		t.Fatalf("sent %T past maxSubChunkBytesPerTick", packetOf(pk))
	}
}

func TestClosedSessionPostCloseSafety(t *testing.T) {
	t.Parallel()
	s := testSession("closed")
	s.closing.Store(true)
	s.clearState(func(fn func()) { fn() })
	s.clearHandlerState()

	s.ShowHudElement(hud.PaperDoll())
	s.HideHudElement(hud.PaperDoll())
	s.SendHudUpdates()
	s.SendDebugShapes(world.Overworld)
	s.trackBlob(123, []byte{1, 2, 3})
	if len(s.blobs) != 0 {
		t.Fatalf("trackBlob wrote to blobs after closing: %d", len(s.blobs))
	}
}

type nopJoining struct{ client.Joining }

func (nopJoining) ListPlayer(client.Listed)   {}
func (nopJoining) UnlistPlayer(client.Listed) {}

func TestRequestPermissionsNilHandleSafe(t *testing.T) {
	t.Parallel()
	s := testSession("perms")
	var roster client.Roster
	roster.List(client.Listed{Handle: nil, Client: nopJoining{}})
	s.conf.Roster = &roster
	if _, ok := s.playerOfUniqueID(99, nil); ok {
		t.Fatal("matched nil player handle")
	}
}

type skinStubControllable struct {
	Controllable
	sk    skin.Skin
	calls int
}

func (c *skinStubControllable) Skin() skin.Skin      { return c.sk }
func (c *skinStubControllable) SetSkin(sk skin.Skin) { c.sk = sk; c.calls++ }

func TestPlayerSkinCooldownUpdatesBeforeDigest(t *testing.T) {
	t.Parallel()
	s := testSession("skin-cd")
	h := &PlayerSkinHandler{}
	before := time.Now()
	c := &skinStubControllable{sk: protocolToSkin(mc.Skin{SkinID: "same"})}

	// First call matches current skin digest, yet must still record h.last.
	pk := &mc.PlayerSkinPacket{
		UUID: uuid.New(),
		Skin: mc.Skin{SkinID: "same"},
	}
	if err := h.Handle(pk, s, nil, c); err != nil {
		t.Fatalf("first skin handle: %v", err)
	}
	if h.last.Before(before) {
		t.Fatal("h.last was not recorded on identical PlayerSkin")
	}
	firstLast := h.last
	// Immediate second call with a different skin must be suppressed by cooldown.
	diff := &mc.PlayerSkinPacket{
		UUID: uuid.New(),
		Skin: mc.Skin{SkinID: "diff", SkinImageWidth: 64, SkinImageHeight: 64, SkinData: make([]byte, 64*64*4)},
	}
	if err := h.Handle(diff, s, nil, c); err != nil {
		t.Fatalf("second skin handle: %v", err)
	}
	if c.calls != 0 || !h.last.Equal(firstLast) {
		t.Fatalf("cooldown did not suppress immediate second PlayerSkin: calls=%d", c.calls)
	}
}

type panicReadWriteConn struct {
	panicWrite bool
	panicRead  bool
	closed     chan struct{}
	once       sync.Once
}

func (c *panicReadWriteConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (*panicReadWriteConn) IdentityData() login.Identity                             { return login.Identity{} }
func (*panicReadWriteConn) ClientData() login.ClientData                             { return login.ClientData{} }
func (*panicReadWriteConn) ClientCacheEnabled() bool                                 { return false }
func (*panicReadWriteConn) ChunkRadius() int                                         { return 1 }
func (*panicReadWriteConn) Latency() time.Duration                                   { return 0 }
func (*panicReadWriteConn) Flush() error                                             { return nil }
func (*panicReadWriteConn) RemoteAddr() net.Addr                                     { return &net.TCPAddr{} }
func (*panicReadWriteConn) StartGameContext(context.Context, netconn.GameData) error { return nil }
func (c *panicReadWriteConn) ReadPacket() (proto.Packet, error) {
	if c.panicRead {
		panic(faultcheck.Expected{Why: "read packet panic"})
	}
	<-c.closed
	return nil, io.EOF
}
func (c *panicReadWriteConn) WritePacket(proto.Packet) error {
	if c.panicWrite {
		panic(faultcheck.Expected{Why: "disconnect write panic"})
	}
	return nil
}

func TestReadPacketsAndDisconnectRecoverPanics(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	rc := &panicReadWriteConn{panicRead: true, closed: make(chan struct{})}
	s1 := &Session{conn: rc, conf: Config{Log: log}}
	s1.readPackets()
	select {
	case <-rc.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("readPackets did not close connection after ReadPacket panic")
	}

	wc := &panicReadWriteConn{panicWrite: true, closed: make(chan struct{})}
	s2 := &Session{conn: wc, conf: Config{Log: log}}
	s2.connWriteMu.Lock()
	go func() {
		time.Sleep(10 * time.Millisecond)
		s2.connWriteMu.Unlock()
	}()
	s2.Disconnect(text.Literal("bye"))
	select {
	case <-wc.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Disconnect fallback did not close connection after WritePacket panic")
	}
	// Verify connWriteMu was unlocked by defer even on panic.
	s2.connWriteMu.Lock()
	s2.connWriteMu.Unlock()
}

func TestSanitizeClientItemNBTPreservesLegitTagsAndCapsNodes(t *testing.T) {
	t.Parallel()
	tag := map[string]any{
		"ench": []map[string]any{
			{"id": int16(9), "lvl": int16(5)},
		},
		"display": map[string]any{
			"Name": "Excalibur",
			"Lore": []any{"First line", "Second line"},
		},
		"BlockEntityTag": map[string]any{
			"Patterns": []map[string]any{{"Pattern": "flo", "Color": int32(1)}},
		},
		"Fireworks": map[string]any{
			"Flight":     byte(2),
			"Explosions": []map[string]any{{"FireworkType": byte(1), "FireworkColor": []byte{1, 2}}},
		},
		"pages": []map[string]any{
			{"text": "Hello world"},
		},
		"Trim": map[string]any{
			"Material": "amethyst",
			"Pattern":  "spire",
		},
		"Potion": "minecraft:strong_healing",
	}

	got := sanitizeClientItemNBT(tag)
	if ench, ok := got["ench"].([]map[string]any); !ok || len(ench) != 1 || ench[0]["id"] != int16(9) {
		t.Fatalf("ench corrupted: %#v", got["ench"])
	}
	disp, ok := got["display"].(map[string]any)
	if !ok || disp["Name"] != "Excalibur" {
		t.Fatalf("display corrupted: %#v", got["display"])
	}
	if lore, ok := disp["Lore"].([]any); !ok || len(lore) != 2 || lore[0] != "First line" {
		t.Fatalf("display.Lore corrupted: %#v", disp["Lore"])
	}
	if _, ok := got["BlockEntityTag"].(map[string]any)["Patterns"].([]map[string]any); !ok {
		t.Fatalf("Patterns slice type corrupted: %#v", got["BlockEntityTag"])
	}
	if _, ok := got["Fireworks"].(map[string]any)["Explosions"].([]map[string]any); !ok {
		t.Fatalf("Fireworks.Explosions slice type corrupted: %#v", got["Fireworks"])
	}
	if _, ok := got["pages"].([]map[string]any); !ok {
		t.Fatalf("pages slice type corrupted: %#v", got["pages"])
	}
	if trim, ok := got["Trim"].(map[string]any); !ok || trim["Material"] != "amethyst" {
		t.Fatalf("Trim corrupted: %#v", got["Trim"])
	}
	if got["Potion"] != "minecraft:strong_healing" {
		t.Fatalf("Potion corrupted: %#v", got["Potion"])
	}

	// Empty typed slices (e.g., glint-only ench) must be preserved.
	emptyEnch := sanitizeClientItemNBT(map[string]any{"ench": []map[string]any{}})
	if e, ok := emptyEnch["ench"].([]map[string]any); !ok || len(e) != 0 {
		t.Fatalf("empty ench corrupted: %#v", emptyEnch["ench"])
	}

	// Non-item wide slice bomb must be bounded by maxClientItemNBTNodes.
	bomb := make([]any, maxClientItemNBTNodes+500)
	for i := range bomb {
		bomb[i] = map[string]any{"dragonflyData": []byte{1, 2, 3}, "x": int32(i)}
	}
	sanitized := sanitizeClientItemNBT(map[string]any{"blob": bomb})
	blob := sanitized["blob"].([]any)
	if len(blob) >= maxClientItemNBTNodes {
		t.Fatalf("node bomb not capped: len(blob) = %d", len(blob))
	}
	for i, elem := range blob {
		if _, exists := elem.(map[string]any)["dragonflyData"]; exists {
			t.Fatalf("blob[%d] retained dragonflyData", i)
		}
	}
}

func TestItemStackRequestNonNegativeIDNotTrackedAndRejectRespectsCap(t *testing.T) {
	t.Parallel()
	s := testSession("isr-cap")
	s.inv = inventory.New(36, nil)
	h := &ItemStackRequestHandler{
		responseChanges: make(map[int32]map[*inventory.Inventory]map[byte]responseChange),
	}
	h.current = time.Now()
	st := item.NewStack(item.Apple{}, 1)

	for _, id := range []int32{0, 1, 42} {
		h.currentRequest = id
		h.recordChange(mc.ContainerHotBar, 0, s.inv, st)
	}
	if len(h.responseChanges) != 0 || len(h.pendingSlotReqs) != 0 {
		t.Fatalf("non-negative request IDs tracked: responseChanges=%d pendingSlotReqs=%d", len(h.responseChanges), len(h.pendingSlotReqs))
	}

	// Fill responseChanges to maxResponseChanges, then verify reject does not resurrect past cap.
	for i := range maxResponseChanges {
		h.currentRequest = -int32(i + 1)
		h.recordChange(mc.ContainerHotBar, byte(i%9), s.inv, st)
	}
	if len(h.responseChanges) != maxResponseChanges {
		t.Fatalf("responseChanges = %d, want %d", len(h.responseChanges), maxResponseChanges)
	}
	s.offHand = inventory.New(1, nil)
	s.ui = inventory.New(54, nil)
	h.batch = (batchController{s: s}).BeginMenu(s.nameSlot)
	h.recordedResp = []respUndo{{
		reqID:   -99999,
		inv:     s.inv,
		slot:    1,
		hadPrev: true,
		prev:    responseChange{id: 5, timestamp: h.current},
	}}
	h.reject(-99999, s, mc.ItemStackResponseStatusError)
	if len(h.responseChanges) != maxResponseChanges {
		t.Fatalf("reject exceeded maxResponseChanges: %d > %d", len(h.responseChanges), maxResponseChanges)
	}
	if _, leaked := h.responseChanges[-99999]; leaked {
		t.Fatal("reject resurrected entry past maxResponseChanges")
	}

	// Verify reject also does not resurrect expired entries even when under cap.
	h.current = h.current.Add(6 * time.Second)
	h.pruneResponseChanges(0)
	if len(h.responseChanges) != 0 || len(h.pendingSlotReqs) != 0 {
		t.Fatalf("stale entries leaked after prune: responseChanges=%d pendingSlotReqs=%d", len(h.responseChanges), len(h.pendingSlotReqs))
	}
	h.batch = (batchController{s: s}).BeginMenu(s.nameSlot)
	h.recordedResp = []respUndo{{
		reqID:   -12345,
		inv:     s.inv,
		slot:    2,
		hadPrev: true,
		prev:    responseChange{id: 9, timestamp: h.current.Add(-6 * time.Second)},
	}}
	h.reject(-12345, s, mc.ItemStackResponseStatusError)
	if len(h.responseChanges) != 0 || len(h.pendingSlotReqs) != 0 {
		t.Fatalf("reject resurrected expired entry: responseChanges=%d pendingSlotReqs=%d", len(h.responseChanges), len(h.pendingSlotReqs))
	}
}
