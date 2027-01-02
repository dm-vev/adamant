package session

import (
	"fmt"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type respawnDummy struct {
	dummyControllable
}

func (respawnDummy) Health() float64             { return 20 }
func (respawnDummy) MaxHealth() float64          { return 20 }
func (respawnDummy) Absorption() float64         { return 0 }
func (respawnDummy) Food() int                   { return 20 }
func (respawnDummy) ExperienceLevel() int        { return 0 }
func (respawnDummy) ExperienceProgress() float64 { return 0 }
func (respawnDummy) Effects() []effect.Effect    { return nil }
func (respawnDummy) Flying() bool                { return false }
func (respawnDummy) FlightSpeed() float64        { return 0.05 }
func (respawnDummy) Speed() float64              { return 0.1 }

var oakPlanksRecipeOnce sync.Once

func ensureOakPlanksRecipe(reg world.BlockRegistry) {
	oakPlanksRecipeOnce.Do(func() {
		probe := inventory.New(54, nil)
		_ = probe.SetItem(menu.UICraftingSmall, item.NewStack(block.Log{Wood: block.OakWood(), Axis: cube.Y}, 1))
		if _, _, _, ok := matchCraftingGrid(probe, menu.UICraftingSmall, 4, reg); !ok {
			recipe.Register(recipe.NewShapeless(
				[]recipe.Item{item.NewStack(block.Log{Wood: block.OakWood(), Axis: cube.Y}, 1)},
				item.NewStack(block.Planks{Wood: block.OakWood()}, 4),
				"crafting_table",
			))
			invalidateRecipeCache()
		}
	})
}

func metaEntryByIndex(entries []v777.EntityDataEntry, idx uint8) (v777.EntityDataEntry, bool) {
	for _, e := range entries {
		if e.Index == idx {
			return e, true
		}
	}
	return v777.EntityDataEntry{}, false
}

func TestMobMetadataByEntityClass(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()
	s := newTestSession(t)

	var err error
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}
		sheep := tx.AddEntity(entity.NewSheep(opts))
		zombie := tx.AddEntity(entity.NewZombie(opts))
		piglin := tx.AddEntity(entity.NewPiglin(opts))
		skeleton := tx.AddEntity(entity.NewSkeleton(opts))
		cod := tx.AddEntity(entity.NewCod(opts))
		cubeMob := tx.AddEntity(entity.NewSulfurCube(opts))

		// AgeableMob (sheep): index 15 mobFlags, 16 baby, 17 ageLocked, 18 wool.
		shMeta := s.buildEntityMetadata(sheep)
		for _, idx := range []uint8{15, 16, 17, 18} {
			if _, ok := metaEntryByIndex(shMeta, idx); !ok {
				err = fmt.Errorf("sheep metadata missing index %d: %+v", idx, shMeta)
				return
			}
		}
		if e16, _ := metaEntryByIndex(shMeta, 16); e16.Serializer != v777.SerBoolean {
			err = fmt.Errorf("sheep index 16 serializer = %d, want Boolean", e16.Serializer)
			return
		}

		// Zombie: index 15 mobFlags, index 16 IsBaby only (must not send AgeLocked at 17).
		zMeta := s.buildEntityMetadata(zombie)
		if _, ok := metaEntryByIndex(zMeta, 15); !ok {
			err = fmt.Errorf("zombie missing index 15")
			return
		}
		if e16, ok := metaEntryByIndex(zMeta, 16); !ok || e16.Serializer != v777.SerBoolean {
			err = fmt.Errorf("zombie index 16 = (%+v, %v), want Boolean", e16, ok)
			return
		}
		if _, has17 := metaEntryByIndex(zMeta, 17); has17 {
			err = fmt.Errorf("zombie should not emit index 17: %+v", zMeta)
			return
		}

		// Piglin: index 15 mobFlags, 16 immune-to-zombification (false), 17 IsBaby.
		pMeta := s.buildEntityMetadata(piglin)
		for _, idx := range []uint8{15, 16, 17} {
			e, ok := metaEntryByIndex(pMeta, idx)
			if !ok {
				err = fmt.Errorf("piglin missing index %d", idx)
				return
			}
			if idx >= 16 && e.Serializer != v777.SerBoolean {
				err = fmt.Errorf("piglin index %d serializer = %d, want Boolean", idx, e.Serializer)
				return
			}
		}

		// Non-baby mobs must emit index 15 mobFlags only (no 16/17).
		for _, tc := range []struct {
			name string
			ent  world.Entity
		}{
			{"skeleton", skeleton},
			{"cod", cod},
		} {
			meta := s.buildEntityMetadata(tc.ent)
			if _, ok := metaEntryByIndex(meta, 15); !ok {
				err = fmt.Errorf("%s missing index 15", tc.name)
				return
			}
			for _, bad := range []uint8{16, 17} {
				if _, has := metaEntryByIndex(meta, bad); has {
					err = fmt.Errorf("%s unexpectedly emitted index %d: %+v", tc.name, bad, meta)
					return
				}
			}
		}

		// SulfurCube: index 15 mobFlags, 16 baby, 17 ageLocked, 18 size, 19 maxFuse, 20 fromBucket.
		scMeta := s.buildEntityMetadata(cubeMob)
		for _, idx := range []uint8{15, 16, 17, 18, 19, 20} {
			if _, ok := metaEntryByIndex(scMeta, idx); !ok {
				err = fmt.Errorf("sulfur_cube missing index %d: %+v", idx, scMeta)
				return
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestArrowSpawnDataUsesShooterID(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()
	s := newTestSession(t)

	var got, shooterID int32
	<-w.Exec(func(tx *world.Tx) {
		shooter := tx.AddEntity(entity.NewSkeleton(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}))
		shooterID = s.allocateEntityID(shooter.H())
		arrow := tx.AddEntity(entity.NewArrow(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 65, 2}}, shooter))
		got = s.entitySpawnData(arrow)
	})
	if got != shooterID || got <= selfEntityID {
		t.Fatalf("entitySpawnData(arrow) = %d, want shooterID=%d", got, shooterID)
	}
}

func TestSendRespawnPacketsAndSameDimReload(t *testing.T) {
	w := world.Config{Dim: world.Overworld}.New()
	defer w.Close()

	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: w.BlockRegistry()}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	<-w.Exec(func(tx *world.Tx) {
		s.initChunkLoader(tx, mgl64.Vec3{0.5, 64, 0.5})
		s.dimMu.Lock()
		s.lastWorldSeed = 0x123456789ABCDEF0
		s.hasWorldSeed = true
		s.dimMu.Unlock()
		s.loadedChunksMu.Lock()
		s.loadedChunks[world.ChunkPos{0, 0}] = struct{}{}
		s.loadedChunksMu.Unlock()
		ctrl := respawnDummy{dummyControllable{pos: mgl64.Vec3{32.5, 64, 32.5}, gm: world.GameModeSurvival}}
		s.SendRespawn(mgl64.Vec3{32.5, 64, 32.5}, ctrl)
	})

	if !s.respawnedChunkReset.Load() {
		t.Fatal("expected respawnedChunkReset to be true after SendRespawn")
	}
	s.loadedChunksMu.Lock()
	loaded := len(s.loadedChunks)
	s.loadedChunksMu.Unlock()
	if loaded != 0 {
		t.Fatalf("loadedChunks len = %d after SendRespawn, want 0", loaded)
	}

	var sawRespawn, sawGameEvent, sawCenter bool
	for range 12 {
		if sawRespawn && sawGameEvent && sawCenter {
			break
		}
		pid, pbody := readClientPlayPacket(t, cliConn)
		switch pid {
		case v777.PlayS2CRespawn:
			var rp v777.PlayS2CRespawnPacket
			rp.Decode(java.NewReader(pbody))
			if rp.CommonPlayerSpawnInfo.HashedSeed == 0 {
				t.Fatal("PlayS2CRespawnPacket HashedSeed = 0, want non-zero hashed seed")
			}
			sawRespawn = true
		case v777.PlayS2CGameEvent:
			var gp v777.PlayS2CGameEventPacket
			gp.Decode(java.NewReader(pbody))
			if gp.Event == v777.GameEventLevelChunksStart {
				sawGameEvent = true
			}
		case v777.PlayS2CSetChunkCacheCenter:
			sawCenter = true
		}
	}
	if !sawRespawn || !sawGameEvent || !sawCenter {
		t.Fatalf("missing respawn packets: respawn=%v gameEvent=%v center=%v", sawRespawn, sawGameEvent, sawCenter)
	}

	var tickErr error
	<-w.Exec(func(tx *world.Tx) {
		ctrl := respawnDummy{dummyControllable{pos: mgl64.Vec3{32.5, 64, 32.5}, gm: world.GameModeSurvival}}
		tickErr = s.tickWorld(tx, ctrl)
	})
	if tickErr != nil {
		t.Fatalf("tickWorld: %v", tickErr)
	}
	if s.respawnedChunkReset.Load() {
		t.Fatal("expected respawnedChunkReset to clear on tickWorld")
	}
}

func TestInvalidMoveRejected(t *testing.T) {
	s := newTestSession(t)
	ctrl := &stubControllable{}

	for _, tc := range []struct {
		name string
		pkt  v777.Packet
	}{
		{"nan_x", &v777.PlayC2SMovePlayerPosPacket{X: math.NaN(), Y: 64, Z: 0}},
		{"inf_y", &v777.PlayC2SMovePlayerPosPacket{X: 0, Y: math.Inf(1), Z: 0}},
		{"oob_z", &v777.PlayC2SMovePlayerPosPacket{X: 0, Y: 64, Z: 3.1e7}},
		{"bad_pitch", &v777.PlayC2SMovePlayerPosRotPacket{X: 0, Y: 64, Z: 0, YRot: 0, XRot: 120}},
	} {
		err := s.handleRawPacket(tc.pkt.ID(), encodeC2S(t, tc.pkt), nil, ctrl)
		if err == nil {
			t.Fatalf("%s: expected validation error, got nil", tc.name)
		}
	}
	if len(ctrl.moves) != 0 {
		t.Fatalf("invalid moves should not invoke ClientMove, got %d calls", len(ctrl.moves))
	}
}

func TestDisconnectNonBlockingOnStalledConn(t *testing.T) {
	srvRaw, cliRaw := net.Pipe()
	defer cliRaw.Close()
	s := New(java.NewConn(srvRaw), Config{}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	done := make(chan struct{})
	go func() {
		s.Disconnect(text.Literal("stalled disconnect"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(600 * time.Millisecond):
		t.Fatal("Session.Disconnect blocked on unreadable connection")
	}
}

func TestCraftingPreviewAndResultClick(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()
	s, pkts := newCapturingSession(t)

	var previewPlanks int
	var inLog, cur item.Stack
	var err error
	<-w.Exec(func(tx *world.Tx) {
		ensureOakPlanksRecipe(w.BlockRegistry())
		s.conf.BlockRegistry = w.BlockRegistry()
		s.dimMu.Lock()
		s.blockReg = w.BlockRegistry()
		s.dimMu.Unlock()
		s.inv = inventory.New(36, nil)
		s.offHand = inventory.New(1, nil)
		s.ui = inventory.New(54, nil)
		s.armour = inventory.NewArmour(nil)

		ctrl := &stubControllable{
			s:       s,
			inv:     s.inv,
			offHand: s.offHand,
			armour:  s.armour,
			ui:      s.ui,
		}
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(block.Log{Wood: block.OakWood(), Axis: cube.Y}, 1))
		_ = pkts.drain()

		s.sendCraftingPreviewForUISlot(nil, menu.UICraftingSmall)
		for _, pk := range pkts.drain() {
			if slotPk, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok && slotPk.ContainerID == 0 && slotPk.Slot == 0 {
				previewPlanks = int(slotPk.Item.Count)
			}
		}

		b := menu.Begin(menu.Opts{
			Tx:     tx,
			Owner:  ctrl,
			Inv:    menu.Inventories{Main: s.inv, OffHand: s.offHand, Armour: s.armour, UI: s.ui},
			Viewer: s,
			Name:   s.nameMenuSlot,
		})
		refResult := menu.Ref{Slot: menu.Slot{Inv: s.ui, Index: menu.UIResult}, Name: s.nameMenuSlot(menu.Slot{Inv: s.ui, Index: menu.UIResult}, menu.RoleResult)}
		refCursor := menu.Ref{Slot: menu.Slot{Inv: s.ui, Index: menu.UICursor}}
		if err = s.applyPickupClick(b, 0, nil, ctrl, refResult, refCursor); err != nil {
			b.Rollback()
			return
		}
		b.Commit()

		inLog, _ = s.ui.Item(menu.UICraftingSmall)
		cur, _ = s.ui.Item(menu.UICursor)
	})
	if err != nil {
		t.Fatalf("applyResultPickup(2x2): %v", err)
	}
	if previewPlanks != 4 {
		t.Fatalf("2x2 crafting preview slot 0 count = %d, want 4 planks", previewPlanks)
	}
	if !inLog.Empty() {
		t.Fatalf("expected input log to be consumed after crafting, got %#v", inLog)
	}
	pl, isPlanks := cur.Item().(block.Planks)
	if !isPlanks || pl.Wood != block.OakWood() || cur.Count() != 4 {
		t.Fatalf("cursor after crafting = %#v, want 4 oak_planks", cur)
	}
}

func TestBrewingStandCrafterAndLecternLayouts(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()
	s, pkts := newCapturingSession(t)

	var brewItems, javaBrew, lecternLen int
	var brewMappedSlot menu.Slot
	var brewMappedOK bool
	var craftContent *v777.PlayS2CContainerSetContentPacket
	<-w.Exec(func(tx *world.Tx) {
		ensureOakPlanksRecipe(w.BlockRegistry())
		s.conf.BlockRegistry = w.BlockRegistry()
		s.dimMu.Lock()
		s.blockReg = w.BlockRegistry()
		s.dimMu.Unlock()
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)

		opts := &world.SetOpts{DisableBlockUpdates: true}
		brewPos := cube.Pos{1, 64, 1}
		craftPos := cube.Pos{2, 64, 1}
		lecternPos := cube.Pos{3, 64, 1}
		tx.SetBlock(brewPos, block.NewBrewingStand(), opts)
		tx.SetBlock(craftPos, block.NewCrafter(), opts)
		tx.SetBlock(lecternPos, block.Lectern{Facing: cube.North}, opts)

		// 1. BrewingStand: 5 container slots + 36 player slots = 41, plus mapped slot 0 <-> 3.
		mBrew := menu.OpenBlock(tx, brewPos, s, nil)
		s.OpenMenu(mBrew, tx)
		for _, pk := range pkts.drain() {
			if c, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
				brewItems = len(c.Items)
			}
		}
		javaBrew = serverToJavaBrewingSlot(0)
		brewMappedSlot, brewMappedOK = s.openMenuSlotToGameSlot(mBrew, 3)
		s.CloseMenu(mBrew, false)
		_ = pkts.drain()

		// 2. Crafter: 9 input + 36 player + 1 preview slot (index 45) = 46 total items.
		mCrafter := menu.OpenBlock(tx, craftPos, s, nil)
		_ = mCrafter.Inventory().SetItem(0, item.NewStack(block.Log{Wood: block.OakWood(), Axis: cube.Y}, 1))
		s.OpenMenu(mCrafter, tx)
		for _, pk := range pkts.drain() {
			if c, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
				craftContent = c
			}
		}
		s.CloseMenu(mCrafter, false)
		_ = pkts.drain()

		// 3. Lectern: 1 total slot.
		mLectern := menu.OpenBlock(tx, lecternPos, s, nil)
		s.OpenMenu(mLectern, tx)
		for _, pk := range pkts.drain() {
			if c, ok := pk.(*v777.PlayS2CContainerSetContentPacket); ok {
				lecternLen = len(c.Items)
			}
		}
		s.CloseMenu(mLectern, false)
	})
	if brewItems != 41 {
		t.Fatalf("BrewingStand content len = %d, want 41 (5+36)", brewItems)
	}
	if javaBrew != 3 {
		t.Fatalf("serverToJavaBrewingSlot(0) = %d, want 3", javaBrew)
	}
	if !brewMappedOK || brewMappedSlot.Index != 0 {
		t.Fatalf("openMenuSlotToGameSlot(BrewingStand, 3) = (%+v, %v), want Index=0", brewMappedSlot, brewMappedOK)
	}
	if craftContent == nil || len(craftContent.Items) != 46 || craftContent.Items[45].Count != 4 {
		t.Fatalf("Crafter content = %+v, want len=46 with slot 45 preview count=4", craftContent)
	}
	if lecternLen != 1 {
		t.Fatalf("Lectern content len = %d, want 1", lecternLen)
	}
}
