package session

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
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
)

func TestRound3ViewTradesSendsBaseInput(t *testing.T) {
	s, cap := newCapturingSession(t)
	s.menuMu.Lock()
	s.menuContainerID = 5
	s.menuMu.Unlock()

	offer := entity.MerchantOffer{
		Input:           item.NewStack(item.Emerald{}, 20),
		Output:          item.NewStack(item.Diamond{}, 1),
		Uses:            2,
		MaxUses:         12,
		XP:              10,
		SpecialPrice:    -5,
		Demand:          8,
		PriceMultiplier: 0.2,
	}
	if got := offer.CostA().Count(); got == offer.Input.Count() {
		t.Fatalf("test setup error: offer.CostA() = %d equals base Input %d", got, offer.Input.Count())
	}

	s.ViewTrades(nil, nil, []entity.MerchantOffer{offer})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CMerchantOffersPacket)
		return ok
	}, 1)

	var pk *v777.PlayS2CMerchantOffersPacket
	cap.mu.Lock()
	for _, p := range cap.packets {
		if m, ok := p.(*v777.PlayS2CMerchantOffersPacket); ok {
			pk = m
			break
		}
	}
	cap.mu.Unlock()
	if pk == nil || len(pk.Offers) != 1 {
		t.Fatalf("merchant offers packet = %+v, want 1 offer", pk)
	}
	got := pk.Offers[0]
	if got.CostA.Count != 20 {
		t.Fatalf("CostA.Count = %d, want base Input count 20 (not CostA() %d)", got.CostA.Count, offer.CostA().Count())
	}
	if got.SpecialPriceDiff != -5 {
		t.Fatalf("SpecialPriceDiff = %d, want -5", got.SpecialPriceDiff)
	}
	if got.Demand != 8 {
		t.Fatalf("Demand = %d, want 8", got.Demand)
	}
	if got.PriceMultiplier != 0.2 {
		t.Fatalf("PriceMultiplier = %v, want 0.2", got.PriceMultiplier)
	}
}

func TestRound3LoginPacketGameRules(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	w.SetGameRule("immediate_respawn", true)
	w.SetGameRule("limited_crafting", true)

	serverEnd, clientEnd := net.Pipe()
	defer serverEnd.Close()
	defer clientEnd.Close()
	_ = clientEnd.SetDeadline(time.Now().Add(5 * time.Second))
	_ = serverEnd.SetDeadline(time.Now().Add(5 * time.Second))

	s, _ := newCapturingSession(t)
	j := &javaJoin{
		l:    &Listener{conf: ListenConfig{MaxPlayers: 20}},
		conn: java.NewConn(serverEnd),
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- j.sendInitialPlayState(s, client.Game{World: w})
	}()

	cli := java.NewConn(clientEnd)
	var login *v777.PlayS2CLoginPacket
	for range 10 {
		id, body, err := cli.ReadPacket()
		if err != nil {
			t.Fatalf("read packet: %v", err)
		}
		if id == v777.PlayS2CLogin {
			var pk v777.PlayS2CLoginPacket
			pk.Decode(java.NewReader(body))
			login = &pk
		}
	}
	if err := <-errCh; err != nil {
		t.Fatalf("sendInitialPlayState: %v", err)
	}
	if login == nil {
		t.Fatal("missing PlayS2CLoginPacket")
	}
	if login.ShowDeathScreen {
		t.Fatal("ShowDeathScreen = true with immediate_respawn=true, want false")
	}
	if !login.DoLimitedCrafting {
		t.Fatal("DoLimitedCrafting = false with limited_crafting=true, want true")
	}
}

func TestRound3AnvilRollbackPreservesName(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Anvil{}, nil)

		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 9
		s.menuMu.Unlock()

		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx, menu: m, xp: 10}
		_ = s.ui.SetItem(menu.UIAnvilInput, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1))

		_ = s.handleRenameItem(&v777.PlayC2SRenameItemPacket{Name: "Stormbringer"}, tx, c)

		// Click an invalid slot so handleContainerClick rolls back.
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 9,
			SlotNum:     999,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)

		ex := s.extras()
		if !ex.anvilNameSet || ex.anvilName != "Stormbringer" || ex.anvilNameUsed {
			t.Fatalf("after rolled-back click: name=%q set=%v used=%v, want Stormbringer/true/false", ex.anvilName, ex.anvilNameSet, ex.anvilNameUsed)
		}

		// Subsequent valid result click should still consume the preserved rename.
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 9,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if got := slotItemOrEmpty(s.ui, menu.UICursor).CustomName(); got != "Stormbringer" {
			t.Fatalf("renamed cursor item = %q, want Stormbringer", got)
		}
		if ex.anvilNameSet || ex.anvilName != "" || ex.anvilNameUsed {
			t.Fatalf("after committed rename: name=%q set=%v used=%v, want empty/false/false", ex.anvilName, ex.anvilNameSet, ex.anvilNameUsed)
		}
	})
}

type failingDynamicLockRecipe struct{}

func (failingDynamicLockRecipe) Block() string { return "crafting_table" }
func (failingDynamicLockRecipe) Match(input []recipe.Item) ([]item.Stack, bool) {
	var hasBook, hasFeather bool
	for _, it := range input {
		st, ok := it.(item.Stack)
		if !ok || st.Empty() {
			continue
		}
		switch st.Item().(type) {
		case item.Book:
			if hasBook {
				return nil, false
			}
			hasBook = true
		case item.Feather:
			if hasFeather {
				return nil, false
			}
			hasFeather = true
		default:
			return nil, false
		}
	}
	if !hasBook || !hasFeather {
		return nil, false
	}
	return []item.Stack{item.NewStack(item.Sugar{}, 1)}, true
}

var registerFailingDynOnce sync.Once

func ensureFailingDynamicLockRecipe() {
	registerFailingDynOnce.Do(func() {
		recipe.RegisterDynamic(failingDynamicLockRecipe{})
	})
}

func TestRound3ShiftClickMultiCraftFailureRollsBack(t *testing.T) {
	ensureFailingDynamicLockRecipe()

	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		for _, tc := range []struct {
			name       string
			seedResult bool
		}{
			{name: "crafted_zero", seedResult: false},
			{name: "crafted_positive", seedResult: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s, _ := newCapturingSession(t)
				s.inv = inventory.New(36, nil)
				s.ui = inventory.New(54, nil)
				s.conf.BlockRegistry = w.BlockRegistry()
				s.dimMu.Lock()
				s.blockReg = w.BlockRegistry()
				s.dimMu.Unlock()
				c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx}

				// Slot 0 holds unlocked book (consumed first by CraftDynamic),
				// slot 1 holds locked feather (fails ensureUnlockedForCrafting after book was consumed).
				_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.Book{}, 1))
				_ = s.ui.SetItem(menu.UICraftingSmall+1, item.NewStack(item.Feather{}, 1).WithLockMode(item.LockInInventory))
				if tc.seedResult {
					_ = s.ui.SetItem(menu.UIResult, item.NewStack(item.Sugar{}, 1))
				}

				_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
					ContainerID: 0,
					SlotNum:     0,
					ButtonNum:   0,
					ContainerIn: v777.ContainerInputQuickMove,
				}, tx, c)

				if got := slotItemOrEmpty(s.ui, menu.UICraftingSmall); got.Count() != 1 {
					t.Fatalf("book slot count = %d, want 1 (must not commit partial mutation)", got.Count())
				}
				if got := slotItemOrEmpty(s.ui, menu.UICraftingSmall+1); got.Count() != 1 {
					t.Fatalf("feather slot count = %d, want 1", got.Count())
				}
				if tc.seedResult {
					// Iteration 0 moved the pre-existing UIResult cleanly in its own committed batch;
					// iteration 1 rolled back the partial mutation (book & feather untouched).
					if got := slotItemOrEmpty(s.inv, 8); got.Count() != 1 {
						t.Fatalf("inv[8] = %v, want Sugar x1 from committed iteration 0", got)
					}
					if got := slotItemOrEmpty(s.ui, menu.UIResult); !got.Empty() {
						t.Fatalf("UIResult = %v, want empty after committed iteration 0", got)
					}
				} else {
					if got := slotItemOrEmpty(s.inv, 8); !got.Empty() {
						t.Fatalf("inv[8] = %v, want empty after rollback", got)
					}
				}
			})
		}
	})
}
