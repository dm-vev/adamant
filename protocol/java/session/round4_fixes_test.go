package session

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round4BeginMenuCounter struct {
	round2Controllable
	inputCounted int
	totalBegins  int
}

func (c *round4BeginMenuCounter) BeginMenu(namer menu.Namer) *menu.Tx {
	c.totalBegins++
	if c.s != nil && c.s.HandlingInput() {
		c.inputCounted++
	}
	return c.round2Controllable.BeginMenu(namer)
}

type round4SimpleCraftRecipe struct{}

func (round4SimpleCraftRecipe) Block() string { return "crafting_table" }
func (round4SimpleCraftRecipe) Match(input []recipe.Item) ([]item.Stack, bool) {
	nonEmpty := 0
	for _, it := range input {
		st, ok := it.(item.Stack)
		if !ok || st.Empty() {
			continue
		}
		if _, isCompass := st.Item().(item.Compass); !isCompass {
			return nil, false
		}
		nonEmpty++
	}
	if nonEmpty != 1 {
		return nil, false
	}
	return []item.Stack{item.NewStack(item.Sugar{}, 4)}, true
}

var round4SimpleRecipeOnce sync.Once

func TestRound4ShiftClickContinuationPausesHandlingInput(t *testing.T) {
	round4SimpleRecipeOnce.Do(func() {
		recipe.RegisterDynamic(round4SimpleCraftRecipe{})
	})

	w := world.Config{}.New()
	defer w.Close()

	var totalBegins, inputCounted, invCount int
	var handlingAfter bool
	<-w.Exec(func(tx *world.Tx) {
		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		s.conf.BlockRegistry = w.BlockRegistry()
		s.dimMu.Lock()
		s.blockReg = w.BlockRegistry()
		s.dimMu.Unlock()

		c := &round4BeginMenuCounter{
			round2Controllable: round2Controllable{
				stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui},
				tx:               tx,
			},
		}

		// 10 compasses -> 10 crafts of 4 sugar = 40 sugar (10 BeginMenu batches, 1 counted).
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.Compass{}, 10))

		s.handlingInput.Store(true)
		defer s.handlingInput.Store(false)

		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputQuickMove,
		}, tx, c); err != nil {
			t.Errorf("handleContainerClick: %v", err)
		}

		totalBegins = c.totalBegins
		inputCounted = c.inputCounted
		handlingAfter = s.HandlingInput()
		invCount = slotItemOrEmpty(s.inv, 0).Count()
	})

	// 10 crafting batches plus 1 trailing empty-grid check batch that breaks cleanly.
	if totalBegins != 11 {
		t.Fatalf("total BeginMenu calls = %d, want 11", totalBegins)
	}
	if inputCounted != 1 {
		t.Fatalf("BeginMenu calls with HandlingInput()==true = %d, want 1", inputCounted)
	}
	if !handlingAfter {
		t.Fatal("HandlingInput was not restored to true after shift-click")
	}
	if invCount != 40 {
		t.Fatalf("inv[0] count = %d, want 40 sugar", invCount)
	}
}

type round4MismatchPreviewRecipe struct {
	armed atomic.Bool
	calls atomic.Int32
}

var (
	round4MismatchRecipe     round4MismatchPreviewRecipe
	round4MismatchRecipeOnce sync.Once
)

func (r *round4MismatchPreviewRecipe) Block() string { return "crafting_table" }
func (r *round4MismatchPreviewRecipe) Match(input []recipe.Item) ([]item.Stack, bool) {
	if !r.armed.Load() {
		return nil, false
	}
	nonEmpty := 0
	for _, it := range input {
		st, ok := it.(item.Stack)
		if !ok || st.Empty() {
			continue
		}
		if _, isClock := st.Item().(item.Clock); !isClock {
			return nil, false
		}
		nonEmpty++
	}
	if nonEmpty != 1 {
		return nil, false
	}
	// First call (preview in resolveMenuCraftAction) reports 1 Sugar;
	// subsequent call (actual CraftDynamic) produces 4 Sugar.
	if r.calls.Add(1) == 1 {
		return []item.Stack{item.NewStack(item.Sugar{}, 1)}, true
	}
	return []item.Stack{item.NewStack(item.Sugar{}, 4)}, true
}

func TestRound4ShiftClickStrandedResultRollsBackCurrentBatch(t *testing.T) {
	round4MismatchRecipeOnce.Do(func() {
		recipe.RegisterDynamic(&round4MismatchRecipe)
	})
	round4MismatchRecipe.calls.Store(0)
	round4MismatchRecipe.armed.Store(true)
	t.Cleanup(func() {
		round4MismatchRecipe.armed.Store(false)
	})

	w := world.Config{}.New()
	defer w.Close()

	var invCount, clockCount int
	var uiRes item.Stack
	<-w.Exec(func(tx *world.Tx) {
		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		s.conf.BlockRegistry = w.BlockRegistry()
		s.dimMu.Lock()
		s.blockReg = w.BlockRegistry()
		s.dimMu.Unlock()

		c := &round2Controllable{
			stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui},
			tx:               tx,
		}

		// Iteration 0 moves pre-existing Sugar x1 into inv[0] (60 -> 61, 3 space left).
		// Iteration 1 passes preview check (1 <= 3), then CraftDynamic consumes 1 Clock
		// and emits Sugar x4 (> 3 space left). Iteration 1 must roll back.
		_ = s.ui.SetItem(menu.UIResult, item.NewStack(item.Sugar{}, 1))
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.Clock{}, 2))
		_ = s.inv.SetItem(0, item.NewStack(item.Sugar{}, 60))
		for i := 1; i < 36; i++ {
			_ = s.inv.SetItem(i, item.NewStack(block.Stone{}, 64))
		}

		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputQuickMove,
		}, tx, c)

		invCount = slotItemOrEmpty(s.inv, 0).Count()
		clockCount = slotItemOrEmpty(s.ui, menu.UICraftingSmall).Count()
		uiRes = slotItemOrEmpty(s.ui, menu.UIResult)
	})

	if invCount != 61 {
		t.Fatalf("inv[0] count = %d, want 61 from committed iteration 0", invCount)
	}
	if clockCount != 2 {
		t.Fatalf("clock count = %d, want 2 (iteration 1 must roll back)", clockCount)
	}
	if !uiRes.Empty() {
		t.Fatalf("UIResult = %v, want empty (no stranded result)", uiRes)
	}
}

func TestRound4LecternTakeBookCallsControllableCloseMenu(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, _ := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)
	book := item.NewStack(item.WrittenBook{Title: "T", Author: "A", Pages: []string{"p0"}}, 1)

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Lectern{Facing: cube.North, Book: book}, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.OpenMenu(m, tx)
		cid := s.currentMenuContainerID()
		c := &round2Controllable{
			stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui},
			tx:               tx,
			menu:             m,
		}

		_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{
			ContainerID: cid,
			ButtonID:    3,
		}, tx, c)

		if !c.closed {
			t.Fatal("expected Controllable.CloseMenu(false) to be called on lectern take book")
		}
		if c.menu != nil {
			t.Fatal("expected player menu to be cleared on lectern take book")
		}
		if s.menu.Load() != nil {
			t.Fatal("expected session menu to be closed on lectern take book")
		}
	})
}

type round4MoveControllable struct {
	stubControllable
	pos    mgl64.Vec3
	rot    cube.Rotation
	riding *world.EntityHandle
	result client.MoveResult
	calls  int
}

func (c *round4MoveControllable) Position() mgl64.Vec3        { return c.pos }
func (c *round4MoveControllable) Rotation() cube.Rotation     { return c.rot }
func (c *round4MoveControllable) Riding() *world.EntityHandle { return c.riding }
func (c *round4MoveControllable) ClientMove(m client.Move) client.MoveResult {
	c.calls++
	c.moves = append(c.moves, m)
	if c.result == client.MoveRefused {
		// Match real Player.ClientMove contract: Player sends CorrectMove before returning MoveRefused.
		c.s.CorrectMove(c, c.pos, mgl64.Vec3{}, 0)
	}
	return c.result
}

func TestRound4ApplyPlayerMove(t *testing.T) {
	t.Run("MoveRefused_DoesNotDoubleSendCorrectMove", func(t *testing.T) {
		s, cap := newCapturingSession(t)
		s.lastPos = mgl64.Vec3{1, 64, 1}
		c := &round4MoveControllable{
			stubControllable: stubControllable{s: s},
			pos:              mgl64.Vec3{1, 64, 1},
			result:           client.MoveRefused,
		}
		_ = s.applyPlayerMove(c, true, mgl64.Vec3{100, 64, 100}, false, cube.Rotation{}, v777.MoveFlagOnGround)
		s.flushPendingNow(t)
		waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
			_, ok := pk.(*v777.PlayS2CPlayerPositionPacket)
			return ok
		}, 1)
		// Ensure no second PlayerPosition packet was queued.
		time.Sleep(20 * time.Millisecond)
		s.flushPendingNow(t)
		count := 0
		cap.mu.Lock()
		for _, pk := range cap.packets {
			if _, ok := pk.(*v777.PlayS2CPlayerPositionPacket); ok {
				count++
			}
		}
		cap.mu.Unlock()
		if count != 1 {
			t.Fatalf("PlayS2CPlayerPositionPacket count = %d, want 1", count)
		}
		if s.lastPos != (mgl64.Vec3{1, 64, 1}) {
			t.Fatalf("s.lastPos = %v, want preserved {1 64 1}", s.lastPos)
		}
	})

	t.Run("MoveDeferred_DoesNotPoisonLastPos", func(t *testing.T) {
		s, _ := newCapturingSession(t)
		s.lastPos = mgl64.Vec3{2, 64, 3}
		s.lastRot = cube.Rotation{10, 5}
		c := &round4MoveControllable{
			stubControllable: stubControllable{s: s},
			pos:              mgl64.Vec3{2, 64, 3},
			rot:              cube.Rotation{10, 5},
			result:           client.MoveDeferred,
		}
		_ = s.applyPlayerMove(c, true, mgl64.Vec3{99, 70, 99}, true, cube.Rotation{45, 20}, 0)
		if s.lastPos != (mgl64.Vec3{2, 64, 3}) {
			t.Fatalf("s.lastPos poisoned on MoveDeferred: got %v, want {2 64 3}", s.lastPos)
		}
		if s.lastRot != (cube.Rotation{10, 5}) {
			t.Fatalf("s.lastRot poisoned on MoveDeferred: got %v, want {10 5}", s.lastRot)
		}
	})

	t.Run("Riding_PassesFlagAndUsesCurrentPosition", func(t *testing.T) {
		s, _ := newCapturingSession(t)
		s.lastPos = mgl64.Vec3{0, 64, 0}
		vehiclePos := mgl64.Vec3{15, 65, -20}
		c := &round4MoveControllable{
			stubControllable: stubControllable{s: s},
			pos:              vehiclePos,
			riding:           new(world.EntityHandle),
			result:           client.MoveApplied,
		}
		_ = s.applyPlayerMove(c, false, mgl64.Vec3{}, true, cube.Rotation{90, 0}, v777.MoveFlagOnGround)
		if len(c.moves) != 1 {
			t.Fatalf("moves = %d, want 1", len(c.moves))
		}
		if !c.moves[0].Riding {
			t.Fatal("expected Riding=true in client.Move")
		}
		if c.moves[0].Position != vehiclePos {
			t.Fatalf("Riding move Position = %v, want vehiclePos %v", c.moves[0].Position, vehiclePos)
		}
		if s.lastPos != vehiclePos {
			t.Fatalf("s.lastPos = %v, want %v", s.lastPos, vehiclePos)
		}
	})
}

func TestRound4AllowHasJoinedCapsAndThrottlesSweep(t *testing.T) {
	l := &Listener{
		hasJoinedIP: make(map[string]*ipRateBucket),
	}
	now := time.Now()
	// Exhaust global bucket: a brand-new IP must be rejected WITHOUT allocating an entry.
	l.hasJoinedGlob.tokens = 0
	l.hasJoinedGlob.last = now
	newAddr := &net.TCPAddr{IP: net.ParseIP("198.51.100.1"), Port: 12345}
	if l.allowHasJoined(newAddr) {
		t.Fatal("expected allowHasJoined to reject when global bucket is exhausted")
	}
	if len(l.hasJoinedIP) != 0 {
		t.Fatalf("len(hasJoinedIP) = %d, want 0 (must not allocate when global bucket exhausted)", len(l.hasJoinedIP))
	}

	// Refill global bucket and fill map to maxHasJoinedIPs with fresh entries.
	l.hasJoinedGlob.tokens = hasJoinedGlobalBurst
	l.hasJoinedGlob.last = now
	for i := range maxHasJoinedIPs {
		ip := fmt.Sprintf("10.%d.%d.%d/32", (i>>16)&0xff, (i>>8)&0xff, i&0xff)
		l.hasJoinedIP[ip] = &ipRateBucket{last: now.Add(-time.Duration(maxHasJoinedIPs-i) * time.Millisecond)}
	}
	l.hasJoinedLastSweep = now
	// When full with fresh entries, evicts the oldest entry instead of locking out new IPs.
	if !l.allowHasJoined(&net.TCPAddr{IP: net.ParseIP("203.0.113.9"), Port: 12345}) {
		t.Fatal("expected allowHasJoined to evict oldest entry and admit new IP")
	}
	if len(l.hasJoinedIP) != maxHasJoinedIPs {
		t.Fatalf("len(hasJoinedIP) = %d, want capped at %d", len(l.hasJoinedIP), maxHasJoinedIPs)
	}
	if _, exists := l.hasJoinedIP["10.0.0.0/32"]; exists {
		t.Fatal("expected oldest entry 10.0.0.0/32 to be evicted")
	}

	// Expire one entry: at cap, an immediate TTL sweep must evict it without waiting for hasJoinedSweepInterval.
	l.hasJoinedIP["10.0.0.1/32"].last = now.Add(-5 * time.Minute)
	if !l.allowHasJoined(&net.TCPAddr{IP: net.ParseIP("203.0.113.10"), Port: 12345}) {
		t.Fatal("expected immediate TTL sweep at cap to admit new IP")
	}
	if _, exists := l.hasJoinedIP["10.0.0.1/32"]; exists {
		t.Fatal("expected expired entry to be evicted during immediate TTL sweep")
	}
}

func TestRound4ViewEntityLinkPassengers(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	var boat, pigA, pigB world.Entity
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		boat = tx.AddEntity(entity.NewBoat(opts, 0))
		pigA = tx.AddEntity(entity.NewPig(opts))
		pigB = tx.AddEntity(entity.NewPig(opts))
	})

	s, cap := newCapturingSession(t)
	s.ViewEntity(boat)
	s.ViewEntity(pigA)
	s.ViewEntity(pigB)

	boatID, _ := s.lookupEntityID(boat.H())
	pigAID, _ := s.lookupEntityID(pigA.H())
	pigBID, _ := s.lookupEntityID(pigB.H())

	// Mount pigA as passenger, then pigB as driver (must go to index 0).
	s.ViewEntityLinkType(boat.H(), pigA.H(), entity.LinkPassenger, true)
	s.ViewEntityLinkType(boat.H(), pigB.H(), entity.LinkRider, true)
	// Dismount pigB.
	s.ViewEntityLinkType(boat.H(), pigB.H(), entity.LinkRider, false)
	// Promote pigA to rider.
	s.ViewEntityLink(boat.H(), pigA.H(), true)
	// Hide pigA: must emit updated empty passenger list for boat.
	s.HideEntity(pigA)

	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CSetPassengersPacket)
		return ok
	}, 4)

	var got []*v777.PlayS2CSetPassengersPacket
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if sp, ok := pk.(*v777.PlayS2CSetPassengersPacket); ok {
			got = append(got, sp)
		}
	}
	cap.mu.Unlock()

	if len(got) != 4 {
		t.Fatalf("PlayS2CSetPassengersPacket count = %d, want 4 (%+v)", len(got), got)
	}
	check := func(i int, wantVeh int32, wantPass []int32) {
		t.Helper()
		p := got[i]
		if p.VehicleID != wantVeh {
			t.Fatalf("pkt[%d].VehicleID = %d, want %d", i, p.VehicleID, wantVeh)
		}
		if len(p.Passengers) != len(wantPass) {
			t.Fatalf("pkt[%d].Passengers = %v, want %v", i, p.Passengers, wantPass)
		}
		for j := range wantPass {
			if p.Passengers[j] != wantPass[j] {
				t.Fatalf("pkt[%d].Passengers = %v, want %v", i, p.Passengers, wantPass)
			}
		}
	}
	check(0, boatID, []int32{pigAID})
	check(1, boatID, []int32{pigBID, pigAID})
	check(2, boatID, []int32{pigAID})
	check(3, boatID, nil)

	// Re-mount and verify resetClientWorldState clears tracked passengers.
	s.ViewEntity(pigB)
	s.ViewEntityLink(boat.H(), pigB.H(), true)
	s.resetClientWorldState()
	ex := s.extras()
	ex.mu.Lock()
	remaining := len(ex.passengers)
	ex.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("passengers map len after resetClientWorldState = %d, want 0", remaining)
	}
}
