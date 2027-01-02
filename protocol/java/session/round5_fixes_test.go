package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRound5MoveDeferredRequeuesTail(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.lastPos = mgl64.Vec3{0, 64, 0}
	s.lastRot = cube.Rotation{0, 0}

	c := &round4MoveControllable{
		stubControllable: stubControllable{s: s},
		pos:              mgl64.Vec3{0, 64, 0},
		result:           client.MoveDeferred,
	}

	var wMove, wTail java.Writer
	(&v777.PlayC2SMovePlayerPosPacket{X: 1, Y: 64, Z: 2, Flags: v777.MoveFlagOnGround}).Encode(&wMove)
	(&v777.PlayC2SPlayerLoadedPacket{}).Encode(&wTail)
	batch := []receivedPacket{
		{id: v777.PlayC2SMovePlayerPos, body: append([]byte(nil), wMove.B...)},
		{id: v777.PlayC2SPlayerLoaded, body: append([]byte(nil), wTail.B...)},
	}

	failed, left := s.drainInbox(batch, nil, c)
	if failed || left {
		t.Fatalf("drainInbox returned failed=%v left=%v, want false/false", failed, left)
	}
	clear(batch)

	requeued, _ := s.takeInbox()
	if len(requeued) != 2 || requeued[0].id != v777.PlayC2SMovePlayerPos || requeued[1].id != v777.PlayC2SPlayerLoaded {
		t.Fatalf("requeued = %+v, want [MovePlayerPos, PlayerLoaded]", requeued)
	}
	if len(requeued[0].body) == 0 {
		t.Fatal("requeued move body was zeroed")
	}

	// Next tick: accept move and verify it applies.
	c.result = client.MoveApplied
	if failed, left = s.drainInbox(requeued, nil, c); failed || left {
		t.Fatalf("second drainInbox failed=%v left=%v", failed, left)
	}
	if s.lastPos != (mgl64.Vec3{1, 64, 2}) {
		t.Fatalf("s.lastPos = %v, want {1 64 2}", s.lastPos)
	}

	// Deferred AcceptTeleportation must restore awaitingTeleport, teleportID, and lastPos.
	s.teleportMu.Lock()
	s.awaitingTeleport = true
	s.teleportID = 77
	s.teleportPos = mgl64.Vec3{10, 70, 20}
	s.teleportRot = cube.Rotation{90, 15}
	s.hasTeleportRot = true
	s.teleportMu.Unlock()
	c.result = client.MoveDeferred

	var wTP java.Writer
	(&v777.PlayC2SAcceptTeleportationPacket{
		IDField: 77,
		PosRot:  v777.PositionAndRotation{Pos: v777.Vec3{X: 10, Y: 70, Z: 20}, Yaw: 90, Pitch: 15},
	}).Encode(&wTP)
	tpBatch := []receivedPacket{{id: v777.PlayC2SAcceptTeleportation, body: append([]byte(nil), wTP.B...)}}
	if failed, left = s.drainInbox(tpBatch, nil, c); failed || left {
		t.Fatalf("deferred teleport drainInbox failed=%v left=%v", failed, left)
	}
	s.teleportMu.Lock()
	awaiting, tid, lastPos := s.awaitingTeleport, s.teleportID, s.lastPos
	s.teleportMu.Unlock()
	if !awaiting || tid != 77 || lastPos != (mgl64.Vec3{1, 64, 2}) {
		t.Fatalf("after deferred teleport: awaiting=%v id=%d lastPos=%v, want true/77/{1 64 2}", awaiting, tid, lastPos)
	}
	if rq, _ := s.takeInbox(); len(rq) != 1 || rq[0].id != v777.PlayC2SAcceptTeleportation {
		t.Fatalf("deferred teleport not requeued: %+v", rq)
	}
}

func TestRound5SyncEntityPassengersSeatOrderAndPendingMount(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	var boat, pigA, pigB, horse, rider world.Entity
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		boat = tx.AddEntity(entity.NewBoat(opts, 0))
		pigA = tx.AddEntity(entity.NewPig(opts))
		pigB = tx.AddEntity(entity.NewPig(opts))
		horse = tx.AddEntity(entity.NewHorse(opts))
		rider = tx.AddEntity(entity.NewPig(opts))
	})

	s, cap := newCapturingSession(t)

	// 1. Spawn rider before non-Linker mount -> pending link preserved when mount spawns.
	s.entityMu.Lock()
	riderID := s.nextEntityID.Add(1)
	s.entityRuntimeIDs[rider.H()] = riderID
	s.entities[riderID] = rider.H()
	s.entityMu.Unlock()
	s.recordPendingLink(horse.H(), rider.H(), entity.LinkRider)

	s.ViewEntity(horse)
	horseID, _ := s.lookupEntityID(horse.H())

	// 2. Boat with out-of-order links [passenger, driver] emits ONE packet with [driver, passenger].
	s.ViewEntity(pigA)
	s.ViewEntity(pigB)
	pigAID, _ := s.lookupEntityID(pigA.H())
	pigBID, _ := s.lookupEntityID(pigB.H())
	boatID := s.allocateEntityID(boat.H())
	s.applySpawnSelfPassengers(boatID, []entity.Link{
		{Ridden: boat.H(), Rider: pigA.H(), Type: entity.LinkPassenger},
		{Ridden: boat.H(), Rider: pigB.H(), Type: entity.LinkRider},
	}, nil)

	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CSetPassengersPacket)
		return ok
	}, 2)

	var pkts []*v777.PlayS2CSetPassengersPacket
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if sp, ok := pk.(*v777.PlayS2CSetPassengersPacket); ok {
			pkts = append(pkts, sp)
		}
	}
	cap.mu.Unlock()
	if len(pkts) != 2 {
		t.Fatalf("got %d SetPassengers packets, want 2", len(pkts))
	}
	if pkts[0].VehicleID != horseID || len(pkts[0].Passengers) != 1 || pkts[0].Passengers[0] != riderID {
		t.Fatalf("pending horse link = %+v, want vehicle=%d passengers=[%d]", pkts[0], horseID, riderID)
	}
	if pkts[1].VehicleID != boatID || len(pkts[1].Passengers) != 2 || pkts[1].Passengers[0] != pigBID || pkts[1].Passengers[1] != pigAID {
		t.Fatalf("boat seat order = %+v, want vehicle=%d passengers=[%d %d]", pkts[1], boatID, pigBID, pigAID)
	}
}

type round5FoodControllable struct {
	respawnDummy
	food  int
	speed float64
}

func (c round5FoodControllable) Food() int      { return c.food }
func (c round5FoodControllable) Speed() float64 { return c.speed }

func TestRound5CrossDimRespawnNoDuplicateAndResync(t *testing.T) {
	wNether := world.Config{Dim: world.Nether}.New()
	defer wNether.Close()
	wOver := world.Config{Dim: world.Overworld}.New()
	defer wOver.Close()

	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: wNether.BlockRegistry()}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	var slot uint32 = 4
	s.heldSlot.Store(&slot)
	ctrl := round5FoodControllable{
		respawnDummy: respawnDummy{dummyControllable{pos: mgl64.Vec3{0.5, 64, 0.5}, gm: world.GameModeSurvival}},
		food:         17,
		speed:        0.15,
	}

	<-wNether.Exec(func(tx *world.Tx) {
		s.initChunkLoader(tx, mgl64.Vec3{0.5, 64, 0.5})
		s.SetPlayerSpawn(cube.Pos{0, 64, 0}, world.Overworld)
		s.SendRespawn(mgl64.Vec3{0.5, 64, 0.5}, ctrl)
	})

	<-wOver.Exec(func(tx *world.Tx) {
		if err := s.tickWorld(tx, ctrl); err != nil {
			t.Fatalf("tickWorld overworld: %v", err)
		}
	})

	var respawnCount int
	var gotFood int32
	var gotSpeed float64
	var gotHeld int32 = -1
	var respawnDim string
	for range 20 {
		if respawnCount >= 1 && gotFood == 17 && gotSpeed == 0.15 && gotHeld == 4 {
			break
		}
		pid, body := readClientPlayPacket(t, cliConn)
		switch pid {
		case v777.PlayS2CRespawn:
			var rp v777.PlayS2CRespawnPacket
			rp.Decode(java.NewReader(body))
			respawnCount++
			respawnDim = rp.CommonPlayerSpawnInfo.Dimension
		case v777.PlayS2CSetHealth:
			var hp v777.PlayS2CSetHealthPacket
			hp.Decode(java.NewReader(body))
			gotFood = hp.Food
		case v777.PlayS2CUpdateAttributes:
			var ap v777.PlayS2CUpdateAttributesPacket
			ap.Decode(java.NewReader(body))
			for _, a := range ap.Attributes {
				if id, ok := s.table().RegistryID("minecraft:attribute", "minecraft:movement_speed"); ok && a.AttributeID == id {
					gotSpeed = a.Base
				}
			}
		case v777.PlayS2CSetHeldSlot:
			var hs v777.PlayS2CSetHeldSlotPacket
			hs.Decode(java.NewReader(body))
			gotHeld = hs.Slot
		}
	}
	if respawnCount != 1 || respawnDim != "minecraft:overworld" {
		t.Fatalf("respawn count=%d dim=%q, want 1 / minecraft:overworld", respawnCount, respawnDim)
	}
	if gotFood != 17 || gotSpeed != 0.15 || gotHeld != 4 {
		t.Fatalf("resync food=%d speed=%v held=%d, want 17/0.15/4", gotFood, gotSpeed, gotHeld)
	}
}

func TestRound5BookItemCodecRoundTrip(t *testing.T) {
	tbl := javadata.Latest()
	origBQ := item.NewStack(item.BookAndQuill{Pages: []string{"draft 1", "draft 2"}}, 1)
	wireBQ := encodeItemStack(tbl, origBQ)
	decBQ := decodeItemStack(tbl, wireBQ)
	bq, ok := decBQ.Item().(item.BookAndQuill)
	if !ok || len(bq.Pages) != 2 || bq.Pages[0] != "draft 1" || bq.Pages[1] != "draft 2" {
		t.Fatalf("BookAndQuill round-trip = %#v", decBQ.Item())
	}

	origWB := item.NewStack(item.WrittenBook{Title: "Log", Author: "Steve", Generation: item.CopyGeneration(), Pages: []string{"p0"}}, 1)
	wireWB := encodeItemStack(tbl, origWB)
	decWB := decodeItemStack(tbl, wireWB)
	wb, ok := decWB.Item().(item.WrittenBook)
	if !ok || wb.Title != "Log" || wb.Author != "Steve" || wb.Generation.Uint8() != 1 || len(wb.Pages) != 1 || wb.Pages[0] != "p0" {
		t.Fatalf("WrittenBook round-trip = %#v", decWB.Item())
	}

	emptyWB := encodeItemStack(tbl, item.NewStack(item.WrittenBook{}, 1))
	if emptyWB.Count != 1 {
		t.Fatalf("empty WrittenBook encode Count = %d, want 1", emptyWB.Count)
	}
}

func TestRound5ChestedMountOffsetsAndPreviews(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)

	var (
		mountCount       int
		slot0OK, slot2OK bool
		slot2Idx         int
		cPrev            item.Stack
		cOK              bool
		gPrev            item.Stack
		gOK              bool
		aPrev            item.Stack
		aOK              bool
		mPrev            item.Stack
		mOK              bool
	)
	<-w.Exec(func(tx *world.Tx) {
		chestInv := inventory.New(15, nil)
		_ = chestInv.SetItem(0, item.NewStack(block.Stone{}, 3))
		donkey := tx.AddEntity(entity.NewDonkey(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
		mMount := menu.OpenEntity(donkey, chestInv, entity.ContainerMount, s)
		s.OpenMenu(mMount, tx)
		mountCount = menuSlotCountOf(mMount)
		_, slot0OK = s.openMenuSlotToGameSlot(mMount, 0)
		var sl menu.Slot
		sl, slot2OK = s.openMenuSlotToGameSlot(mMount, 2)
		slot2Idx = sl.Index
		s.ViewSlotChange(0, item.NewStack(block.Dirt{}, 2))

		_ = s.ui.SetItem(menu.UICartographyInput, item.NewStack(item.FilledMap{}, 1))
		_ = s.ui.SetItem(menu.UICartographyAdditional, item.NewStack(item.EmptyMap{}, 1))
		cPrev, cOK = matchCartographyRecipePreviewOnly(s.ui)

		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithForcedEnchantments(
			item.NewEnchantment(enchantment.Sharpness, 2),
			item.NewEnchantment(enchantment.CurseOfVanishing, 1),
		)
		_ = s.ui.SetItem(menu.UIGrindstoneFirst, sword)
		_ = s.ui.SetItem(menu.UIGrindstoneSecond, item.Stack{})
		gPrev, gOK = previewGrindstoneResult(s.ui)

		_ = s.ui.SetItem(menu.UIAnvilInput, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1))
		_ = s.ui.SetItem(menu.UIAnvilMaterial, item.Stack{})
		aPrev, aOK = previewAnvilResult(s.ui, "Excalibur", true)

		ex := s.extras()
		ex.mu.Lock()
		ex.merchantOffers = []entity.MerchantOffer{{
			Input:  item.NewStack(item.Emerald{}, 3),
			Output: item.NewStack(item.Apple{}, 5),
		}}
		ex.selectedTrade = 0
		ex.mu.Unlock()
		_ = s.ui.SetItem(menu.UITradeInputA, item.NewStack(item.Emerald{}, 4))
		mPrev, mOK = previewMerchantResult(ex, s.ui)
	})

	if mountCount != 17 {
		t.Fatalf("chested mount menuSlotCount = %d, want 17", mountCount)
	}
	if slot0OK {
		t.Fatal("expected chested mount slot 0 (saddle) not to map to chestInv")
	}
	if !slot2OK || slot2Idx != 0 {
		t.Fatalf("chested mount slot 2 = (idx=%d, ok=%v), want (0, true)", slot2Idx, slot2OK)
	}
	if !cOK || cPrev.Count() != 2 {
		t.Fatalf("cartography clone preview = (%v, %v), want count 2", cPrev, cOK)
	}
	if !gOK || len(gPrev.Enchantments()) != 1 {
		t.Fatalf("grindstone preview = (%+v, %v), want 1 curse kept", gPrev.Enchantments(), gOK)
	}
	if !aOK || aPrev.CustomName() != "Excalibur" {
		t.Fatalf("anvil preview = (%q, %v), want Excalibur", aPrev.CustomName(), aOK)
	}
	if !mOK || mPrev.Count() != 5 {
		t.Fatalf("merchant preview = (%v, %v), want 5 apples", mPrev, mOK)
	}

	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CMountScreenOpenPacket)
		return ok
	}, 1)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		sp, ok := pk.(*v777.PlayS2CContainerSetSlotPacket)
		return ok && sp.Slot == 2
	}, 1)

	cap.mu.Lock()
	var cols int32 = -1
	for _, pk := range cap.packets {
		if mp, ok := pk.(*v777.PlayS2CMountScreenOpenPacket); ok {
			cols = mp.InventoryColumns
		}
	}
	cap.mu.Unlock()
	if cols != 5 {
		t.Fatalf("MountScreenOpen InventoryColumns = %d, want 5", cols)
	}
}

func matchCartographyRecipePreviewOnly(ui *inventory.Inventory) (item.Stack, bool) {
	_, prev, ok := matchCartographyRecipe(ui)
	return prev, ok
}
