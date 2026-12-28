package session

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

func TestJavaJoinRejectBoundedWriteOnStalledPeer(t *testing.T) {
	srvNet, cliNet := net.Pipe()
	defer cliNet.Close()

	var released atomic.Bool
	j := &javaJoin{
		conn:  java.NewConn(srvNet),
		proto: versions.NewestPrimary(),
		releaseFn: func() {
			released.Store(true)
		},
	}

	start := time.Now()
	j.Reject(text.Literal("server full"))
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Reject took %v on stalled peer, want bounded timeout", elapsed)
	}
	if !released.Load() {
		t.Fatal("Reject did not release listener slot")
	}
}

func TestJavaJoinStartCtxCancelDuringInitialPlayState(t *testing.T) {
	srvNet, cliNet := net.Pipe()
	defer cliNet.Close()

	w := world.Config{}.New()
	defer w.Close()

	var released atomic.Bool
	p777, _ := versions.ByNumber(777)
	l := &Listener{conf: ListenConfig{MaxPlayers: 20}}
	j := &javaJoin{
		l:          l,
		conn:       java.NewConn(srvNet),
		proto:      p777,
		clientInfo: defaultClientInfo(),
		releaseFn: func() {
			released.Store(true)
		},
	}

	// Client reads ConfigFinishPacket, sends ConfigFinishAck, then stops reading
	// so sendInitialPlayState blocks on net.Pipe until ctx cancels.
	go func() {
		cc := java.NewConn(cliNet)
		_, _, _ = cc.ReadPacket()
		_ = p777.Wire.WritePacket(cc, codec.StateConfig, &v777.ConfigFinishAckPacket{})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := j.Start(ctx, client.Game{World: w})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Start err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Start took %v on stalled sendInitialPlayState, want prompt cancel", elapsed)
	}
	if !released.Load() {
		t.Fatal("Start did not release slot on sendInitialPlayState cancellation")
	}
}

func TestReadPacketsRateLimitsPacketFloodAndByteFlood(t *testing.T) {
	t.Run("packet_count_flood", func(t *testing.T) {
		srvNet, cliNet := net.Pipe()
		defer cliNet.Close()
		s := New(java.NewConn(srvNet), Config{}, Options{})
		defer s.CloseConnection()

		done := make(chan struct{})
		go func() {
			defer close(done)
			s.readPackets()
		}()

		// Drain inbox concurrently so inbox overflow does not trigger before packet rate limit.
		stopDrain := make(chan struct{})
		go func() {
			for {
				select {
				case <-stopDrain:
					return
				default:
					_, _ = s.takeInbox()
					time.Sleep(time.Millisecond)
				}
			}
		}()
		defer close(stopDrain)

		cc := java.NewConn(cliNet)
		for range int(c2sPacketBurst) + 200 {
			if err := cc.WritePacket(v777.PlayC2SClientTickEnd, nil); err != nil {
				break
			}
		}

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("readPackets did not disconnect packet-count flooder")
		}
		if !s.closing.Load() {
			t.Fatal("expected session closing after packet flood")
		}
	})

	t.Run("byte_flood", func(t *testing.T) {
		srvNet, cliNet := net.Pipe()
		defer cliNet.Close()
		s := New(java.NewConn(srvNet), Config{}, Options{})
		defer s.CloseConnection()

		done := make(chan struct{})
		go func() {
			defer close(done)
			s.readPackets()
		}()

		stopDrain := make(chan struct{})
		go func() {
			for {
				select {
				case <-stopDrain:
					return
				default:
					_, _ = s.takeInbox()
					time.Sleep(time.Millisecond)
				}
			}
		}()
		defer close(stopDrain)

		cc := java.NewConn(cliNet)
		payload := make([]byte, 512<<10)
		for range 24 {
			if err := cc.WritePacket(v777.PlayC2SCustomPayload, payload); err != nil {
				break
			}
		}

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("readPackets did not disconnect byte flooder")
		}
		if !s.closing.Load() {
			t.Fatal("expected session closing after byte flood")
		}
	})
}

func TestClientInformationRateLimited(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.maxChunkRadius = 16
	s.chunkRadius.Store(8)

	changes := 0
	for i := range 20 {
		prev := s.chunkRadius.Load()
		vd := uint8(4)
		if i%2 == 1 {
			vd = 12
		}
		_ = s.handleClientInformation(&v777.PlayC2SClientInformationPacket{
			ConfigClientInformationPacket: v777.ConfigClientInformationPacket{
				Language:     "en_us",
				ViewDistance: vd,
			},
		}, nil, nil)
		if s.chunkRadius.Load() != prev {
			changes++
		}
	}
	if changes > 8 {
		t.Fatalf("chunkRadius changed %d times in burst, want <= 8", changes)
	}
}

type bookTrackingControllable struct {
	*stubControllable
	edits int
}

func (b *bookTrackingControllable) EditBook(slot int, edit item.BookEdit) error {
	b.edits++
	if b.s.inv == nil {
		return nil
	}
	st, err := b.s.inv.Item(slot)
	if err != nil {
		return err
	}
	bq, ok := st.Item().(item.BookAndQuill)
	if !ok {
		return nil
	}
	switch edit.Action {
	case item.BookReplacePage:
		bq = bq.SetPage(edit.Page, edit.Text)
		_ = b.s.inv.SetItem(slot, st.WithItem(bq))
	case item.BookDeletePage:
		bq = bq.DeletePage(edit.Page)
		_ = b.s.inv.SetItem(slot, st.WithItem(bq))
	}
	return nil
}

func TestEditBookCoalescesSlotSyncAndRateLimits(t *testing.T) {
	s, cap := newCapturingSession(t)
	mainInv := inventory.New(36, nil)
	c := &bookTrackingControllable{
		stubControllable: &stubControllable{s: s},
	}
	held := uint32(0)
	views := s.ViewInventories(nil, c, menu.Inventories{
		Main:       mainInv,
		OffHand:    inventory.New(1, nil),
		EnderChest: inventory.New(27, nil),
		UI:         inventory.New(52, nil),
		Armour:     inventory.NewArmour(nil),
	}, &held)
	mainInv.SlotFunc(views.Main)
	_ = mainInv.SetItem(0, item.NewStack(item.BookAndQuill{}, 1))
	_ = cap.drain()

	pages := make([]string, 20)
	for i := range pages {
		pages[i] = "page"
	}
	_ = s.handleEditBook(&v777.PlayC2SEditBookPacket{Slot: 0, Pages: pages}, nil, c)

	slotPackets := 0
	for _, pk := range cap.drain() {
		if _, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok {
			slotPackets++
		}
	}
	if slotPackets != 1 {
		t.Fatalf("20-page book edit emitted %d ContainerSetSlot packets, want 1", slotPackets)
	}

	// Rate limit check: burst of 20 1-page calls must stop applying after 7 remaining burst calls.
	_ = mainInv.SetItem(0, item.NewStack(item.BookAndQuill{}, 1))
	editsBefore := c.edits
	for range 20 {
		_ = s.handleEditBook(&v777.PlayC2SEditBookPacket{Slot: 0, Pages: []string{"x"}}, nil, c)
	}
	if got := c.edits - editsBefore; got > 7 {
		t.Fatalf("book edits applied in burst = %d, want <= 7 (remaining burst after first call)", got)
	}
}

type creativeDropControllable struct {
	*stubControllable
	gm        world.GameMode
	dead      bool
	drops     int
	invDrops  int
	menuBegun int
}

func (c *creativeDropControllable) GameMode() world.GameMode { return c.gm }
func (c *creativeDropControllable) Dead() bool               { return c.dead }
func (c *creativeDropControllable) Drop(item.Stack) int {
	c.drops++
	return 1
}
func (c *creativeDropControllable) DropFromInventory(int, int) error {
	c.invDrops++
	return nil
}
func (c *creativeDropControllable) BeginMenu(n menu.Namer) *menu.Tx {
	c.menuBegun++
	return c.stubControllable.BeginMenu(n)
}

func TestCreativeDropRateLimitedAndDeadPlayerMutationsRejected(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(52, nil)
	tbl := javadata.Latest()
	stoneID, ok := tbl.ItemID("minecraft:stone")
	if !ok {
		t.Fatal("missing minecraft:stone")
	}

	c := &creativeDropControllable{
		stubControllable: &stubControllable{s: s, inv: s.inv, ui: s.ui},
		gm:               world.GameModeCreative,
	}
	for range 50 {
		_ = s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: -1,
			Item:    v777.ItemStack{Count: 1, ItemID: stoneID},
		}, nil, c)
	}
	if c.drops > 32 {
		t.Fatalf("creative drops in burst = %d, want <= 32", c.drops)
	}

	// Dead player must not drop items or mutate creative/container inventories.
	c.dead = true
	dropsBefore := c.drops
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionDropItem}, nil, c)
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionDropAllItems}, nil, c)
	_ = s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
		SlotNum: -1,
		Item:    v777.ItemStack{Count: 1, ItemID: stoneID},
	}, nil, c)
	_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{ContainerID: 0, SlotNum: 36}, nil, c)
	if c.invDrops != 0 || c.drops != dropsBefore || c.menuBegun != 0 {
		t.Fatalf("dead player mutated state: invDrops=%d dropsDelta=%d menuBegun=%d",
			c.invDrops, c.drops-dropsBefore, c.menuBegun)
	}
}

func TestUnprivilegedCreativeAndCustomClickActionSkipDecode(t *testing.T) {
	p777, _ := versions.ByNumber(777)
	p775, _ := versions.ByNumber(775)
	garbage := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

	// PlayC2SCustomClickAction must be ignored without decoding its payload.
	s777, _ := newCapturingSession(t)
	s777.proto = p777
	s777.wireCodec = p777.Wire
	surv := &stubControllable{s: s777}
	if err := s777.handleRawPacket(v777.PlayC2SCustomClickAction, garbage, nil, surv); err != nil {
		t.Fatalf("PlayC2SCustomClickAction should skip decode, got err: %v", err)
	}

	// Survival player sending PlayC2SSetCreativeModeSlot must skip decode (v777).
	if err := s777.handleRawPacket(v777.PlayC2SSetCreativeModeSlot, garbage, nil, surv); err != nil {
		t.Fatalf("survival PlayC2SSetCreativeModeSlot v777 should skip decode, got err: %v", err)
	}

	// Survival player sending PlayC2SSetCreativeModeSlot on v775 (wire ID 0x38) must skip decode.
	s775, _ := newCapturingSession(t)
	s775.proto = p775
	s775.wireCodec = p775.Wire
	if err := s775.handleRawPacket(0x38, garbage, nil, surv); err != nil {
		t.Fatalf("survival PlayC2SSetCreativeModeSlot v775 should skip decode, got err: %v", err)
	}

	// ConfigC2SCustomClickAction must skip decode in handleConfigPacket.
	info := defaultClientInfo()
	if _, _, ok := handleConfigPacket(p777.Wire, v777.ConfigC2SCustomClickAction, garbage, &info); !ok {
		t.Fatal("ConfigC2SCustomClickAction should skip decode in handleConfigPacket")
	}
}

func TestSanitizeCreativeWirePatchCapsEncodedValueBytes(t *testing.T) {
	tbl := javadata.Latest()
	nameID, ok := tbl.DataComponentTypeID("minecraft:custom_name")
	if !ok {
		t.Fatal("missing minecraft:custom_name")
	}
	patch := sanitizeCreativeWirePatch(tbl, v777.DataComponentPatch{
		Added: []v777.DataComponent{
			{TypeID: nameID, Value: strings.Repeat("A", maxCreativePatchBytes+100)},
			{TypeID: nameID, Value: "short"},
		},
	})
	if len(patch.Added) != 1 || patch.Added[0].Value != "short" {
		t.Fatalf("sanitizeCreativeWirePatch did not cap Value bytes: %+v", patch.Added)
	}
}

func TestLoginRemoteIPNormalizesIPv6Slash64(t *testing.T) {
	a := loginRemoteIP(&net.TCPAddr{IP: net.ParseIP("2001:db8:abcd:1234::1"), Port: 1000})
	b := loginRemoteIP(&net.TCPAddr{IP: net.ParseIP("2001:db8:abcd:1234:ffff::9"), Port: 2000})
	if a != "2001:db8:abcd:1234::/64" || a != b {
		t.Fatalf("IPv6 normalization mismatch: a=%q b=%q", a, b)
	}
	v4 := loginRemoteIP(&net.TCPAddr{IP: net.ParseIP("198.51.100.7"), Port: 1000})
	mapped := loginRemoteIP(&net.TCPAddr{IP: net.ParseIP("::ffff:198.51.100.7"), Port: 2000})
	if v4 != "198.51.100.7/32" || mapped != v4 {
		t.Fatalf("IPv4 unmap mismatch: v4=%q mapped=%q", v4, mapped)
	}
}

func TestConcurrentTitleDurationsAndSendTitleNoRace(t *testing.T) {
	s, _ := newCapturingSession(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 100 {
			s.SetTitleDurations(time.Duration(i)*time.Millisecond, time.Second, time.Second)
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			s.SendTitle(text.Literal("hi"))
		}
	}()
	wg.Wait()
}

func TestRenameItemTruncatesWithoutLargeAlloc(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Anvil{}, nil)

		s, _ := newCapturingSession(t)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)

		huge := strings.Repeat("é", 40000)
		_ = s.handleRenameItem(&v777.PlayC2SRenameItemPacket{Name: huge}, tx, nil)

		ex := s.extras()
		ex.mu.Lock()
		got := ex.anvilName
		ex.mu.Unlock()
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxAnvilNameChars {
			t.Fatalf("anvilName runes=%d valid=%v, want %d", utf8.RuneCountInString(got), utf8.ValidString(got), maxAnvilNameChars)
		}
	})
}

func TestSignUpdateUnloadedChunkDoesNotLoad(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, _ := newCapturingSession(t)
	c := &stubControllable{s: s}
	<-w.Exec(func(tx *world.Tx) {
		err := s.handleSignUpdate(&v777.PlayC2SSignUpdatePacket{
			Pos:   java.Position{X: 100000, Y: 64, Z: 100000},
			Lines: [4]string{"a", "b", "c", "d"},
			Slot:  v777.SignSlotFront,
		}, tx, c)
		if err != nil {
			t.Fatalf("handleSignUpdate returned error: %v", err)
		}
	})
}
