package session

import (
	"io"
	"net"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestCreativeHotbarLMBDoesNotWipeCursor(t *testing.T) {
	s, pkts, w, c := newBundleTestEnv(t, world.GameModeCreative)
	diamond := item.NewStack(item.Diamond{}, 5)
	_ = s.inv.SetItem(0, diamond)

	// Client left-clicks hotbar slot 0 in Creative tab: moves item onto local cursor and sends EMPTY.
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		s.flushPendingNow(t)
		pkts.drain()
		if err := s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 36,
			Item:    v777.ItemStack{},
		}, tx, c); err != nil {
			t.Fatalf("handleSetCreativeModeSlot(empty): %v", err)
		}
	})

	if got, _ := s.inv.Item(0); !got.Empty() {
		t.Fatalf("hotbar slot 0 = %v, want empty", got)
	}
	s.flushPendingNow(t)
	if sent := pkts.drain(); len(sent) != 0 {
		t.Fatalf("expected NO packets after creative empty slot set, got %d (%T)", len(sent), sent[0])
	}

	// Client places item into creative slot 37: sends ONLY ContainerSetSlot, never ContainerSetContent.
	wire := encodeItemStack(s.table(), item.NewStack(item.Emerald{}, 3))
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		if err := s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 37,
			Item:    wire,
		}, tx, c); err != nil {
			t.Fatalf("handleSetCreativeModeSlot(emerald): %v", err)
		}
	})

	s.flushPendingNow(t)
	var gotSlot *v777.PlayS2CContainerSetSlotPacket
	for _, pk := range pkts.drain() {
		if _, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
			t.Fatal("handleSetCreativeModeSlot(non-empty) must not send ContainerSetContent")
		}
		if sp, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok && sp.ContainerID == 0 && sp.Slot == 37 {
			gotSlot = sp
		}
	}
	if gotSlot == nil {
		t.Fatal("expected ContainerSetSlot for slot 37")
	}
	decoded := decodeItemStack(s.table(), gotSlot.Item)
	if _, ok := decoded.Item().(item.Emerald); !ok || decoded.Count() != 3 {
		t.Fatalf("decoded slot 37 = %v, want emerald x3", decoded)
	}
}

func TestMobDeathAnimationDelaysRemoval(t *testing.T) {
	s, pkts := newCapturingSession(t)
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	var cow, pig, dragon world.Entity
	<-w.Exec(func(tx *world.Tx) {
		cow = tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
		pig = tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}}))
		dragon = tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 80, 0}}))
	})

	cowID := s.allocateEntityID(cow.H())
	pigID := s.allocateEntityID(pig.H())
	dragonID := s.allocateEntityID(dragon.H())
	s.flushPendingNow(t)
	pkts.drain()

	// Dying living mob: DeathAction sends Pose=Dying + Health=0 + EventID 3, HideEntity suppresses RemoveEntities.
	s.ViewEntityAction(cow, entity.DeathAction{})
	s.HideEntity(cow)
	s.flushPendingNow(t)

	var sawPose, sawHealth, sawDeathEvent bool
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CSetEntityDataPacket:
			if p.EntityID != cowID {
				continue
			}
			for _, it := range p.Items {
				if it.Index == 6 && it.Serializer == v777.SerPose && it.Value == v777.PoseDying {
					sawPose = true
				}
				if it.Index == 9 && it.Serializer == v777.SerFloat && it.Value == float32(0) {
					sawHealth = true
				}
			}
		case *v777.PlayS2CEntityEventPacket:
			if p.EntityID == cowID && p.EventID == 3 {
				sawDeathEvent = true
			}
		case *v777.PlayS2CRemoveEntitiesPacket:
			t.Fatalf("HideEntity must suppress RemoveEntities for dying mob, got %+v", p)
		}
	}
	if !sawPose || !sawHealth || !sawDeathEvent {
		t.Fatalf("death packets: pose=%v health=%v event3=%v, want all true", sawPose, sawHealth, sawDeathEvent)
	}

	// Non-dying mob still removes immediately.
	s.HideEntity(pig)
	s.flushPendingNow(t)
	var removedPig bool
	for _, pk := range pkts.drain() {
		if rp, ok := pk.(*v777.PlayS2CRemoveEntitiesPacket); ok && len(rp.EntityIDs) == 1 && rp.EntityIDs[0] == pigID {
			removedPig = true
		}
	}
	if !removedPig {
		t.Fatal("expected immediate RemoveEntities for non-dying mob")
	}

	// Ender dragon is excluded from the 20-tick delay.
	s.ViewEntityAction(dragon, entity.DeathAction{})
	s.HideEntity(dragon)
	s.flushPendingNow(t)
	var removedDragon bool
	for _, pk := range pkts.drain() {
		if rp, ok := pk.(*v777.PlayS2CRemoveEntitiesPacket); ok && len(rp.EntityIDs) == 1 && rp.EntityIDs[0] == dragonID {
			removedDragon = true
		}
	}
	if !removedDragon {
		t.Fatal("expected immediate RemoveEntities for ender dragon")
	}

	// Ticks 1..19 emit nothing for the dying cow.
	for i := 1; i < 20; i++ {
		s.tickDyingEntities()
		s.flushPendingNow(t)
		if sent := pkts.drain(); len(sent) != 0 {
			t.Fatalf("tick %d: expected no packets before tick 20, got %+v", i, sent)
		}
	}

	// Tick 20 emits EventID 60 (poof) then RemoveEntities for cow.
	s.tickDyingEntities()
	s.flushPendingNow(t)
	var sawPoof, removedCow bool
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CEntityEventPacket:
			if p.EntityID == cowID && p.EventID == 60 {
				sawPoof = true
			}
		case *v777.PlayS2CRemoveEntitiesPacket:
			if len(p.EntityIDs) == 1 && p.EntityIDs[0] == cowID {
				removedCow = true
			}
		}
	}
	if !sawPoof || !removedCow {
		t.Fatalf("tick 20: poof=%v removed=%v, want both true", sawPoof, removedCow)
	}
}

type testMerchant struct {
	name         string
	title        string
	level        int
	xp           int
	showProgress bool
	offers       []entity.MerchantOffer
}

func (m *testMerchant) MerchantName() string                         { return m.name }
func (m *testMerchant) MerchantProfession() string                   { return "" }
func (m *testMerchant) MerchantLevel() int                           { return m.level }
func (m *testMerchant) MerchantXP() int                              { return m.xp }
func (m *testMerchant) ShowTradeProgress() bool                      { return m.showProgress }
func (m *testMerchant) MerchantTitle() string                        { return m.title }
func (m *testMerchant) MerchantOffers() ([]entity.MerchantOffer, error) {
	return append([]entity.MerchantOffer(nil), m.offers...), nil
}
func (m *testMerchant) MerchantOffersFor(world.Entity) ([]entity.MerchantOffer, error) {
	return m.MerchantOffers()
}
func (m *testMerchant) CompleteMerchantTrade(_ *world.Tx, _ world.Entity, offer int) (bool, error) {
	if offer < 0 || offer >= len(m.offers) || m.offers[offer].Uses >= m.offers[offer].MaxUses {
		return false, nil
	}
	m.offers[offer].Uses++
	return true, nil
}

type merchantTestControllable struct {
	*bundleTestControllable
	handle *world.EntityHandle
}

func (c *merchantTestControllable) H() *world.EntityHandle { return c.handle }

func (c *merchantTestControllable) BeginMenu(namer menu.Namer) *menu.Tx {
	return menu.Begin(menu.Opts{
		Tx:     c.tx,
		Owner:  c,
		Menu:   c.s.menu.Load(),
		Inv:    menu.Inventories{Main: c.inv, OffHand: c.offHand, Armour: c.armour, UI: c.ui},
		Viewer: c.s,
		Name:   namer,
	})
}

func TestMerchantMatchingSelectTradeAndWanderingMetadata(t *testing.T) {
	s, pkts, w, bc := newBundleTestEnv(t, world.GameModeSurvival)
	c := &merchantTestControllable{bundleTestControllable: bc}

	offers := []entity.MerchantOffer{
		{Input: item.NewStack(item.Wheat{}, 20), Output: item.NewStack(item.Emerald{}, 1), MaxUses: 12},
		{Input: item.NewStack(item.Emerald{}, 2), Output: item.NewStack(item.Bread{}, 4), MaxUses: 3},
	}

	var v *entity.Villager
	var m *menu.Menu
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		c.handle = tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 0}})).H()
		vh, err := entity.NewFromStructureNBT(map[string]any{
			"id":           "minecraft:villager",
			"NoAI":         byte(1),
			"VillagerData": map[string]any{"type": "minecraft:plains", "profession": "minecraft:farmer", "level": int32(1)},
			"Offers": map[string]any{"Recipes": []any{
				map[string]any{
					"buy":  item.WriteNBT(item.NewStack(item.Wheat{}, 20)),
					"sell": item.WriteNBT(item.NewStack(item.Emerald{}, 1)),
					"uses": int32(0), "maxUses": int32(12), "xp": int32(0), "rewardExp": byte(0),
					"demand": int32(0), "priceMultiplier": float32(0.05),
				},
			}},
		}, world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})
		if err != nil {
			t.Fatal(err)
		}
		ve := tx.AddEntity(vh)
		v = ve.(*entity.Villager)
		v.SetOffers(offers)
		var ok bool
		m, ok = menu.OpenMerchant(v, v, nil)
		if !ok {
			t.Fatal("OpenMerchant failed")
		}
		s.OpenMenu(m, tx)
		s.ViewTrades(m, v, offers)

		// Also verify wandering trader title resolution.
		wt := tx.AddEntity(entity.NewWanderingTrader(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}}))
		wm, ok := menu.OpenMerchant(wt, wt.(entity.Merchant), nil)
		if !ok {
			t.Fatal("OpenMerchant(wandering trader) failed")
		}
		if _, _, gotTitle := resolveJavaMenuSpec(wm, tx); gotTitle != "Wandering Trader" {
			t.Fatalf("wandering trader title = %q, want %q", gotTitle, "Wandering Trader")
		}
	})

	// Verify ViewTrades forwards VillagerXP, ShowProgress=false, CanRestock=false for merchants implementing those hooks.
	fakeTrader := &testMerchant{
		name:         "entity.wandering_trader.name",
		title:        "Wandering Trader",
		level:        2,
		xp:           15,
		showProgress: false,
		offers:       offers,
	}
	s.ViewTrades(m, fakeTrader, offers)
	s.flushPendingNow(t)

	var gotOffers *v777.PlayS2CMerchantOffersPacket
	for _, pk := range pkts.drain() {
		if op, ok := pk.(*v777.PlayS2CMerchantOffersPacket); ok {
			gotOffers = op
		}
	}
	if gotOffers == nil {
		t.Fatal("expected PlayS2CMerchantOffersPacket")
	}
	if gotOffers.VillagerXP != 15 || gotOffers.VillagerLevel != 2 || gotOffers.ShowProgress || gotOffers.CanRestock {
		t.Fatalf("unexpected merchant offers metadata: %+v", gotOffers)
	}

	// Even with selectedTrade == 0 (wheat->emerald), putting emeralds in UITradeInputA previews bread x4.
	_ = s.ui.SetItem(menu.UITradeInputA, item.NewStack(item.Emerald{}, 6))
	preview, ok := s.previewMenuResult(m)
	if !ok {
		t.Fatal("expected merchant preview when emeralds are in UITradeInputA")
	}
	if _, isBread := preview.Item().(item.Bread); !isBread || preview.Count() != 4 {
		t.Fatalf("preview = %v, want bread x4", preview)
	}

	// sendCraftingPreviewForUISlot updates slot 2.
	s.sendCraftingPreviewForUISlot(m, menu.UITradeInputA)
	s.flushPendingNow(t)
	var sawOutPreview bool
	for _, pk := range pkts.drain() {
		if sp, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok && sp.Slot == 2 {
			dec := decodeItemStack(s.table(), sp.Item)
			if _, isBread := dec.Item().(item.Bread); isBread && dec.Count() == 4 {
				sawOutPreview = true
			}
		}
	}
	if !sawOutPreview {
		t.Fatal("expected ContainerSetSlot preview on slot 2 for UITradeInputA")
	}

	// Return emeralds to player inventory, then handleSelectTrade(1) moves them back into UITradeInputA.
	_ = s.ui.SetItem(menu.UITradeInputA, item.Stack{})
	_ = s.inv.SetItem(0, item.NewStack(item.Emerald{}, 6))
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		if err := s.handleSelectTrade(&v777.PlayC2SSelectTradePacket{Item: 1}, tx, c); err != nil {
			t.Fatalf("handleSelectTrade: %v", err)
		}
	})
	if got, _ := s.ui.Item(menu.UITradeInputA); got.Count() != 6 {
		t.Fatalf("UITradeInputA after selectTrade(1) = %v, want emerald x6", got)
	}

	s.flushPendingNow(t)
	var gotContent *v777.PlayS2CContainerSetContentPacket
	for _, pk := range pkts.drain() {
		if cp, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
			gotContent = cp
		}
	}
	if gotContent == nil || decodeItemStack(s.table(), gotContent.Items[2]).Count() != 4 {
		t.Fatalf("expected merchant resync content with bread x4 preview on slot 2, got %+v", gotContent)
	}

	// Shift-click slot 2 executes all 3 trades (6 emeralds -> 12 bread).
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		if err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: s.currentMenuContainerID(),
			SlotNum:     2,
			ContainerIn: v777.ContainerInputQuickMove,
		}, tx, c); err != nil {
			t.Fatalf("handleContainerClick(shift-click result): %v", err)
		}
	})
	if got, _ := s.ui.Item(menu.UITradeInputA); !got.Empty() {
		t.Fatalf("UITradeInputA after 3 trades = %v, want empty", got)
	}
	breadTotal := 0
	for i := range 36 {
		st, _ := s.inv.Item(i)
		if _, ok := st.Item().(item.Bread); ok {
			breadTotal += st.Count()
		}
	}
	if breadTotal != 12 {
		t.Fatalf("bread total after shift-click trade = %d, want 12", breadTotal)
	}
	gotVillagerOffers, err := v.MerchantOffers()
	if err != nil {
		t.Fatalf("MerchantOffers: %v", err)
	}
	if gotVillagerOffers[1].Uses != 3 {
		t.Fatalf("offer 1 uses = %d, want 3", gotVillagerOffers[1].Uses)
	}
}

func TestSendExperienceTotalExperience(t *testing.T) {
	srvConn, cliConn := net.Pipe()
	sConn := java.NewConn(srvConn)
	cConn := java.NewConn(cliConn)
	s := New(sConn, Config{MaxChunkRadius: 8}, Options{
		Identity: client.Identity{Name: "Tester", UUID: uuid.New()},
		Protocol: versions.Model(),
	})
	gotCh := make(chan v777.PlayS2CSetExperiencePacket, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			id, body, err := cConn.ReadPacket()
			if err != nil {
				if err == io.EOF {
					return
				}
				return
			}
			if id == v777.PlayS2CSetExperience {
				var pk v777.PlayS2CSetExperiencePacket
				r := java.NewReader(body)
				pk.Decode(r)
				gotCh <- pk
			}
		}
	}()
	t.Cleanup(func() {
		s.CloseConnection()
		_ = cConn.Close()
		<-done
	})

	cases := []struct {
		level    int
		progress float64
		want     int32
	}{
		{0, 0, 0},
		{1, 0, 7},
		{16, 0.5, 352 + 21},
		{31, 0.5, 1507 + 60},
		{32, 0, 1628},
	}
	for _, tc := range cases {
		s.SendExperience(tc.level, tc.progress)
		s.flushPendingNow(t)
		got := <-gotCh
		if got.TotalExperience != tc.want {
			t.Fatalf("level=%d progress=%v: TotalExperience=%d, want %d", tc.level, tc.progress, got.TotalExperience, tc.want)
		}
	}
}
