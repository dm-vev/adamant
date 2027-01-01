package session

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func decodeExtraS2C(id int32, body []byte) v777.Packet {
	r := java.NewReader(body)
	switch id {
	case v777.PlayS2CLevelParticles:
		pk := new(v777.PlayS2CLevelParticlesPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CContainerSetSlot:
		pk := new(v777.PlayS2CContainerSetSlotPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CBlockUpdate:
		pk := new(v777.PlayS2CBlockUpdatePacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CBlockChangedAck:
		pk := new(v777.PlayS2CBlockChangedAckPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CUpdateAttributes:
		pk := new(v777.PlayS2CUpdateAttributesPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CSound:
		pk := new(v777.PlayS2CSoundPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CProjectilePower:
		pk := new(v777.PlayS2CProjectilePowerPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CUpdateMobEffect:
		pk := new(v777.PlayS2CUpdateMobEffectPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CRemoveMobEffect:
		pk := new(v777.PlayS2CRemoveMobEffectPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CEntityPositionSync:
		pk := new(v777.PlayS2CEntityPositionSyncPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CTeleportEntity:
		pk := new(v777.PlayS2CTeleportEntityPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CMoveEntityPos:
		pk := new(v777.PlayS2CMoveEntityPosPacket)
		pk.Decode(r)
		return pk
	case v777.PlayS2CMoveEntityPosRot:
		pk := new(v777.PlayS2CMoveEntityPosRotPacket)
		pk.Decode(r)
		return pk
	}
	return nil
}

func TestBug1PunchBlockParticlesAndMiningSound(t *testing.T) {
	s, pkts := newRawPacketSession(t, decodeExtraS2C)
	s.conf.BlockRegistry = world.DefaultBlockRegistry

	pos := cube.Pos{10, 64, -5}
	p := particle.PunchBlock{Block: block.Stone{}, Face: cube.FaceUp}

	// Self-echo suppression while mining the same position.
	s.setBreaking(pos, cube.FaceUp)
	s.ViewParticle(pos.Vec3(), p)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected PunchBlock self-echo suppressed, got %d packets", len(got))
	}

	// Other viewer receives face-centered coordinates with perpendicular spread for all 6 faces.
	s.clearBreaking()
	cases := []struct {
		face         cube.Face
		wantX, wantY float64
		wantZ        float64
		dx, dy, dz   float32
	}{
		{cube.FaceDown, 10.5, 63.95, -4.5, 0.25, 0.05, 0.25},
		{cube.FaceUp, 10.5, 65.05, -4.5, 0.25, 0.05, 0.25},
		{cube.FaceNorth, 10.5, 64.5, -5.05, 0.25, 0.25, 0.05},
		{cube.FaceSouth, 10.5, 64.5, -3.95, 0.25, 0.25, 0.05},
		{cube.FaceWest, 9.95, 64.5, -4.5, 0.05, 0.25, 0.25},
		{cube.FaceEast, 11.05, 64.5, -4.5, 0.05, 0.25, 0.25},
	}
	for _, tc := range cases {
		s.ViewParticle(pos.Vec3(), particle.PunchBlock{Block: block.Stone{}, Face: tc.face})
		got := pkts.drain()
		if len(got) != 1 {
			t.Fatalf("face %v: got %d packets, want 1", tc.face, len(got))
		}
		lp, ok := got[0].(*v777.PlayS2CLevelParticlesPacket)
		if !ok {
			t.Fatalf("face %v: got %T, want PlayS2CLevelParticlesPacket", tc.face, got[0])
		}
		if math.Abs(lp.X-tc.wantX) > 1e-9 || math.Abs(lp.Y-tc.wantY) > 1e-9 || math.Abs(lp.Z-tc.wantZ) > 1e-9 {
			t.Fatalf("face %v: pos = (%v,%v,%v), want (%v,%v,%v)", tc.face, lp.X, lp.Y, lp.Z, tc.wantX, tc.wantY, tc.wantZ)
		}
		if lp.XDist != tc.dx || lp.YDist != tc.dy || lp.ZDist != tc.dz {
			t.Fatalf("face %v: spread = (%v,%v,%v), want (%v,%v,%v)", tc.face, lp.XDist, lp.YDist, lp.ZDist, tc.dx, tc.dy, tc.dz)
		}
		if lp.Particle.BlockState <= 0 {
			t.Fatalf("face %v: invalid block state %d", tc.face, lp.Particle.BlockState)
		}
	}

	// Air produces no PunchBlock packet.
	s.ViewParticle(pos.Vec3(), particle.PunchBlock{Block: block.Air{}, Face: cube.FaceUp})
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected no packet for Air PunchBlock, got %d", len(got))
	}

	// Ore block sound material mapping.
	matCases := []struct {
		b    world.Block
		want string
	}{
		{block.IronOre{Type: block.StoneOre()}, "stone"},
		{block.GoldOre{Type: block.StoneOre()}, "stone"},
		{block.IronOre{Type: block.DeepslateOre()}, "deepslate"},
		{block.GoldOre{Type: block.DeepslateOre()}, "deepslate"},
		{block.Iron{}, "metal"},
		{block.Gold{}, "metal"},
		{block.Deepslate{}, "deepslate"},
	}
	for _, mc := range matCases {
		if got := blockSoundMaterial(mc.b); got != mc.want {
			t.Fatalf("blockSoundMaterial(%T) = %q, want %q", mc.b, got, mc.want)
		}
	}

	// BlockBreaking sound uses vanilla hit audio volume=0.25, pitch=0.5.
	_, _, vol, pitch, ok := mapJavaSound(javadata.Latest(), sound.BlockBreaking{Block: block.IronOre{Type: block.StoneOre()}})
	if !ok || vol != 0.25 || pitch != 0.5 {
		t.Fatalf("mapJavaSound(BlockBreaking) = (vol=%v, pitch=%v, ok=%v), want (0.25, 0.5, true)", vol, pitch, ok)
	}

	// StartDestroyBlock on loaded air does not leave s.breaking = true.
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	c := &stubControllable{}
	<-w.Exec(func(tx *world.Tx) {
		airPos := cube.Pos{2, 64, 2}
		tx.SetBlock(airPos, block.Air{}, nil)
		s.setBreaking(cube.Pos{}, cube.FaceUp)
		err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(airPos[0]), Y: int32(airPos[1]), Z: int32(airPos[2])},
			Direction: uint8(cube.FaceUp),
			Sequence:  7,
		}, tx, c)
		if err != nil {
			t.Fatalf("handlePlayerAction: %v", err)
		}
	})
	if s.isBreaking() {
		t.Fatal("expected s.breaking to be false when starting destroy on loaded air")
	}
}

type bug2PlacementControllable struct {
	stubControllable
	gm        world.GameMode
	held      item.Stack
	canReach  bool
	useCalled int
}

func (c *bug2PlacementControllable) GameMode() world.GameMode {
	if c.gm == nil {
		return world.GameModeSurvival
	}
	return c.gm
}

func (c *bug2PlacementControllable) HeldItems() (item.Stack, item.Stack) {
	return c.held, item.Stack{}
}

func (c *bug2PlacementControllable) CanReach(mgl64.Vec3) bool {
	return c.canReach
}

func (c *bug2PlacementControllable) UseItemOnBlock(cube.Pos, cube.Face, mgl64.Vec3) {
	c.useCalled++
}

func TestBug2RejectedPlacementResyncsSlotAndGhostBlock(t *testing.T) {
	s, pkts := newRawPacketSession(t, decodeExtraS2C)
	s.conf.BlockRegistry = world.DefaultBlockRegistry
	var slotIdx uint32 = 3
	s.heldSlot.Store(&slotIdx)

	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	held := item.NewStack(block.Stone{}, 16)
	s.inv = inventory.New(36, nil)
	_ = s.inv.SetItem(int(slotIdx), held)
	c := &bug2PlacementControllable{
		gm:       world.GameModeSurvival,
		held:     held,
		canReach: true,
	}

	targetPos := cube.Pos{5, 64, 5}
	sidePos := targetPos.Side(cube.FaceUp)

	// 1. Rejected placement (unchanged held block & unchanged blocks) resends slot + both block states.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(targetPos, block.Dirt{}, nil)
		tx.SetBlock(sidePos, block.Air{}, nil)
		err := s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
			Hand: v777.HandMain,
			Hit: v777.BlockHitResult{
				Pos:       java.Position{X: int32(targetPos[0]), Y: int32(targetPos[1]), Z: int32(targetPos[2])},
				Direction: int32(cube.FaceUp),
				CursorX:   0.5, CursorY: 1.0, CursorZ: 0.5,
			},
			Sequence: 11,
		}, tx, c)
		if err != nil {
			t.Fatalf("handleUseItemOn: %v", err)
		}
	})
	if c.useCalled != 1 {
		t.Fatalf("UseItemOnBlock called %d times, want 1", c.useCalled)
	}
	var gotSlot *v777.PlayS2CContainerSetSlotPacket
	var blockUpdates []cube.Pos
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CContainerSetSlotPacket:
			gotSlot = p
		case *v777.PlayS2CBlockUpdatePacket:
			blockUpdates = append(blockUpdates, cube.Pos{int(p.Pos.X), int(p.Pos.Y), int(p.Pos.Z)})
		}
	}
	if gotSlot == nil || gotSlot.Slot != 39 || gotSlot.Item.Count != 16 {
		t.Fatalf("expected held hotbar slot 39 count 16 resync, got %+v", gotSlot)
	}
	if len(blockUpdates) != 2 || blockUpdates[0] != targetPos || blockUpdates[1] != sidePos {
		t.Fatalf("expected block updates for %v and %v, got %v", targetPos, sidePos, blockUpdates)
	}

	// 2. Reach failure resends held slot.
	c.canReach = false
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos:       java.Position{X: int32(targetPos[0]), Y: int32(targetPos[1]), Z: int32(targetPos[2])},
			Direction: int32(cube.FaceUp),
			CursorX:   0.5, CursorY: 1.0, CursorZ: 0.5,
		},
		Sequence: 12,
	}, nil, c)
	gotSlot = nil
	for _, pk := range pkts.drain() {
		if p, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok {
			gotSlot = p
		}
	}
	if gotSlot == nil || gotSlot.Slot != 39 || gotSlot.Item.Count != 16 {
		t.Fatalf("reach rejection: expected held slot 39 count 16 resync, got %+v", gotSlot)
	}

	// 3. Invalid cursor coord resends held slot.
	c.canReach = true
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos:       java.Position{X: int32(targetPos[0]), Y: int32(targetPos[1]), Z: int32(targetPos[2])},
			Direction: int32(cube.FaceUp),
			CursorX:   99, CursorY: 0.5, CursorZ: 0.5,
		},
		Sequence: 13,
	}, nil, c)
	gotSlot = nil
	for _, pk := range pkts.drain() {
		if p, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok {
			gotSlot = p
		}
	}
	if gotSlot == nil || gotSlot.Slot != 39 || gotSlot.Item.Count != 16 {
		t.Fatalf("cursor rejection: expected held slot 39 count 16 resync, got %+v", gotSlot)
	}

	// 4. Creative mode skips resync on unchanged held item.
	c.gm = world.GameModeCreative
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos:       java.Position{X: int32(targetPos[0]), Y: int32(targetPos[1]), Z: int32(targetPos[2])},
			Direction: int32(cube.FaceUp),
			CursorX:   0.5, CursorY: 1.0, CursorZ: 0.5,
		},
		Sequence: 14,
	}, nil, c)
	for _, pk := range pkts.drain() {
		if p, ok := pk.(*v777.PlayS2CContainerSetSlotPacket); ok {
			t.Fatalf("creative mode should not resend slot, got %+v", p)
		}
	}

	// 5. Nil blockRegistry does not panic when tx is non-nil.
	c.gm = world.GameModeSurvival
	s.conf.BlockRegistry = nil
	s.blockReg = nil
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(targetPos, block.Dirt{}, nil)
		tx.SetBlock(sidePos, block.Air{}, nil)
		if err := s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
			Hand: v777.HandMain,
			Hit: v777.BlockHitResult{
				Pos:       java.Position{X: int32(targetPos[0]), Y: int32(targetPos[1]), Z: int32(targetPos[2])},
				Direction: int32(cube.FaceUp),
				CursorX:   0.5, CursorY: 1.0, CursorZ: 0.5,
			},
			Sequence: 15,
		}, tx, c); err != nil {
			t.Fatalf("handleUseItemOn nil reg: %v", err)
		}
	})
}

type bug3SprintControllable struct {
	stubControllable
	sprinting   bool
	startCalls  int
	stopCalls   int
	effectsList []effect.Effect
}

func (c *bug3SprintControllable) Sprinting() bool { return c.sprinting }
func (c *bug3SprintControllable) StartSprinting() {
	c.startCalls++
	c.sprinting = true
}
func (c *bug3SprintControllable) StopSprinting() {
	c.stopCalls++
	c.sprinting = false
}
func (c *bug3SprintControllable) Effects() []effect.Effect {
	return c.effectsList
}
func (c *bug3SprintControllable) Sneaking() bool                           { return false }
func (c *bug3SprintControllable) Gliding() bool                            { return false }
func (c *bug3SprintControllable) SteerVehicle(float64, float64, bool) bool { return false }

func TestBug3ToggleSprintAndBaseSpeed(t *testing.T) {
	s, pkts := newRawPacketSession(t, decodeExtraS2C)
	c := &bug3SprintControllable{}

	// InputSprint flag in PlayerInput must NOT toggle sprint state.
	if err := s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: v777.InputSprint}, nil, c); err != nil {
		t.Fatalf("handlePlayerInput on: %v", err)
	}
	if err := s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: 0}, nil, c); err != nil {
		t.Fatalf("handlePlayerInput off: %v", err)
	}
	if c.startCalls != 0 || c.stopCalls != 0 {
		t.Fatalf("InputSprint toggled sprint: start=%d stop=%d, want 0/0", c.startCalls, c.stopCalls)
	}

	// PlayerCommand CmdStartSprinting / CmdStopSprinting MUST toggle sprint state.
	if err := s.handlePlayerCommand(&v777.PlayC2SPlayerCommandPacket{Action: v777.CmdStartSprinting}, nil, c); err != nil {
		t.Fatalf("handlePlayerCommand start: %v", err)
	}
	if !c.sprinting || c.startCalls != 1 {
		t.Fatalf("CmdStartSprinting failed: sprinting=%v startCalls=%d", c.sprinting, c.startCalls)
	}
	if err := s.handlePlayerCommand(&v777.PlayC2SPlayerCommandPacket{Action: v777.CmdStopSprinting}, nil, c); err != nil {
		t.Fatalf("handlePlayerCommand stop: %v", err)
	}
	if c.sprinting || c.stopCalls != 1 {
		t.Fatalf("CmdStopSprinting failed: sprinting=%v stopCalls=%d", c.sprinting, c.stopCalls)
	}

	// Bind selfCtrl and verify base speed calculation.
	ex := s.extras()
	ex.mu.Lock()
	ex.selfCtrl = c
	ex.mu.Unlock()

	s.sendBaseSpeed(0.1, true)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("initial sendBaseSpeed got %d packets, want 1", len(got))
	}
	attr, ok := got[0].(*v777.PlayS2CUpdateAttributesPacket)
	if !ok || len(attr.Attributes) != 1 || attr.Attributes[0].Base != 0.1 {
		t.Fatalf("initial base speed packet = %+v, want Base=0.1", got[0])
	}

	// Sprinting speed 0.13 -> base 0.1 -> suppressed!
	c.sprinting = true
	s.SendSpeed(0.13)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected sprinting SendSpeed(0.13) suppressed, got %d packets: %+v", len(got), got)
	}

	// Speed I + sprinting (0.1 * 1.3 * 1.2 = 0.156) -> base 0.1 -> suppressed!
	c.effectsList = []effect.Effect{effect.New(effect.Speed, 1, 10*time.Second)}
	s.SendSpeed(0.156)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected Speed+sprint SendSpeed(0.156) suppressed, got %d packets: %+v", len(got), got)
	}

	// Speed I only (0.12) -> base 0.1 -> suppressed!
	c.sprinting = false
	s.SendSpeed(0.12)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected Speed I SendSpeed(0.12) suppressed, got %d packets: %+v", len(got), got)
	}

	// Slowness I only (0.085) -> base 0.1 -> suppressed!
	c.effectsList = []effect.Effect{effect.New(effect.Slowness, 1, 10*time.Second)}
	s.SendSpeed(0.085)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("expected Slowness I SendSpeed(0.085) suppressed, got %d packets: %+v", len(got), got)
	}

	// Custom plugin speed 0.2 -> base 0.2 -> MUST send!
	c.effectsList = nil
	s.SendSpeed(0.2)
	got = pkts.drain()
	if len(got) != 1 {
		t.Fatalf("custom SendSpeed(0.2) got %d packets, want 1", len(got))
	}
	attr, ok = got[0].(*v777.PlayS2CUpdateAttributesPacket)
	if !ok || len(attr.Attributes) != 1 || math.Abs(attr.Attributes[0].Base-0.2) > 1e-9 {
		t.Fatalf("custom base speed packet = %+v, want Base=0.2", got[0])
	}
}

func TestBug4EndCrystalMetadata(t *testing.T) {
	s, _ := newRawPacketSession(t, decodeExtraS2C)
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		target := mgl64.Vec3{12.9, 70.2, -4.1}
		h := entity.NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 80, 0.5}}, entity.EndCrystalBehaviourConfig{
			ShowBase:   true,
			BeamTarget: &target,
		})
		ent := tx.AddEntity(h)
		ec, ok := ent.(*entity.EndCrystal)
		if !ok {
			t.Fatalf("expected *entity.EndCrystal, got %T", ent)
		}

		entries := s.buildEntityMetadata(ec)
		var beamEntry, bottomEntry *v777.EntityDataEntry
		for i := range entries {
			switch entries[i].Index {
			case 8:
				beamEntry = &entries[i]
			case 9:
				bottomEntry = &entries[i]
			}
		}
		if beamEntry == nil || beamEntry.Serializer != v777.SerOptionalBlockPos {
			t.Fatalf("missing/invalid index 8 entry: %+v", beamEntry)
		}
		wantPos := java.Position{X: 12, Y: 70, Z: -5}
		beamOpt, ok := beamEntry.Value.(java.Optional[java.Position])
		if !ok || !beamOpt.Set || beamOpt.Val != wantPos {
			t.Fatalf("index 8 beam target = %+v, want Some(%+v)", beamEntry.Value, wantPos)
		}
		if bottomEntry == nil || bottomEntry.Serializer != v777.SerBoolean || bottomEntry.Value != true {
			t.Fatalf("index 9 show bottom = %+v, want true", bottomEntry)
		}

		// Clear beam target and confirm index 8 becomes None.
		ec.SetBeamTarget(nil)
		entries = s.buildEntityMetadata(ec)
		beamEntry = nil
		for i := range entries {
			if entries[i].Index == 8 {
				beamEntry = &entries[i]
			}
		}
		beamOpt, ok = beamEntry.Value.(java.Optional[java.Position])
		if !ok || beamOpt.Set {
			t.Fatalf("cleared index 8 beam target = %+v, want None", beamEntry.Value)
		}

		// ShowBase false.
		hNoBase := entity.NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 80, 0.5}}, entity.EndCrystalBehaviourConfig{
			ShowBase: false,
		})
		ecNoBase := tx.AddEntity(hNoBase).(*entity.EndCrystal)
		entries = s.buildEntityMetadata(ecNoBase)
		bottomEntry = nil
		for i := range entries {
			if entries[i].Index == 9 {
				bottomEntry = &entries[i]
			}
		}
		if bottomEntry == nil || bottomEntry.Serializer != v777.SerBoolean || bottomEntry.Value != false {
			t.Fatalf("no-base index 9 show bottom = %+v, want false", bottomEntry)
		}
	})
}

type rawS2CEvent struct {
	id   int32
	size int
	pk   v777.Packet
}

func decodeTraceS2C(id int32, body []byte) v777.Packet {
	r := java.NewReader(body)
	var pk v777.Packet
	switch id {
	case v777.PlayS2CBlockUpdate:
		pk = new(v777.PlayS2CBlockUpdatePacket)
	case v777.PlayS2CBlockChangedAck:
		pk = new(v777.PlayS2CBlockChangedAckPacket)
	case v777.PlayS2CBlockDestruction:
		pk = new(v777.PlayS2CBlockDestructionPacket)
	case v777.PlayS2CContainerSetSlot:
		pk = new(v777.PlayS2CContainerSetSlotPacket)
	case v777.PlayS2CSetEntityData:
		pk = new(v777.PlayS2CSetEntityDataPacket)
	case v777.PlayS2CUpdateAttributes:
		pk = new(v777.PlayS2CUpdateAttributesPacket)
	case v777.PlayS2CSound:
		pk = new(v777.PlayS2CSoundPacket)
	case v777.PlayS2CStopSound:
		pk = new(v777.PlayS2CStopSoundPacket)
	case v777.PlayS2CLevelEvent:
		pk = new(v777.PlayS2CLevelEventPacket)
	case v777.PlayS2CLevelParticles:
		pk = new(v777.PlayS2CLevelParticlesPacket)
	case v777.PlayS2CSwingAnimation:
		pk = new(v777.PlayS2CSwingAnimationPacket)
	case v777.PlayS2CGameEvent:
		pk = new(v777.PlayS2CGameEventPacket)
	case v777.PlayS2CPlayerAbilities:
		pk = new(v777.PlayS2CPlayerAbilitiesPacket)
	case v777.PlayS2CSetTime:
		pk = new(v777.PlayS2CSetTimePacket)
	case v777.PlayS2CSetHealth:
		pk = new(v777.PlayS2CSetHealthPacket)
	case v777.PlayS2CSetHeldSlot:
		pk = new(v777.PlayS2CSetHeldSlotPacket)
	case v777.PlayS2CSetPlayerInventory:
		pk = new(v777.PlayS2CSetPlayerInventoryPacket)
	default:
		return nil
	}
	pk.Decode(r)
	return pk
}

func tracePacketName(id int32) string {
	names := map[int32]string{
		v777.PlayS2CBlockUpdate:         "BlockUpdate",
		v777.PlayS2CBlockChangedAck:     "BlockChangedAck",
		v777.PlayS2CBlockDestruction:    "BlockDestruction",
		v777.PlayS2CContainerSetSlot:    "ContainerSetSlot",
		v777.PlayS2CSetEntityData:       "SetEntityData",
		v777.PlayS2CUpdateAttributes:    "UpdateAttributes",
		v777.PlayS2CSound:               "Sound",
		v777.PlayS2CStopSound:           "StopSound",
		v777.PlayS2CLevelEvent:          "LevelEvent",
		v777.PlayS2CLevelParticles:      "LevelParticles",
		v777.PlayS2CSwingAnimation:      "SwingAnimation",
		v777.PlayS2CGameEvent:           "GameEvent",
		v777.PlayS2CPlayerAbilities:     "PlayerAbilities",
		v777.PlayS2CSetTime:             "SetTime",
		v777.PlayS2CSetHealth:           "SetHealth",
		v777.PlayS2CSetHeldSlot:         "SetHeldSlot",
		v777.PlayS2CSetPlayerInventory:  "SetPlayerInventory",
		v777.PlayS2CAddEntity:           "AddEntity",
		v777.PlayS2CSetEntityMotion:     "SetEntityMotion",
		v777.PlayS2CLevelChunkWithLight: "LevelChunkWithLight",
		v777.PlayS2CChunkBatchStart:     "ChunkBatchStart",
		v777.PlayS2CChunkBatchFinished:  "ChunkBatchFinished",
		v777.PlayS2CSetChunkCacheCenter: "SetChunkCacheCenter",
	}
	if n, ok := names[id]; ok {
		return n
	}
	return fmt.Sprintf("0x%02X", id)
}

func TestSurvivalOakLogBreaking60TickTrace(t *testing.T) {
	var mu sync.Mutex
	var events []rawS2CEvent
	var barrierSeq int64
	var barrierID int64
	var barrierCh chan struct{}

	s, _ := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id == v777.PlayS2CKeepAlive {
			var ka v777.PlayS2CKeepAlivePacket
			ka.Decode(java.NewReader(body))
			mu.Lock()
			if barrierCh != nil && ka.KeepAliveID == barrierID {
				ch := barrierCh
				barrierCh = nil
				mu.Unlock()
				close(ch)
				return nil
			}
			mu.Unlock()
		}
		pk := decodeTraceS2C(id, body)
		mu.Lock()
		events = append(events, rawS2CEvent{id: id, size: len(body), pk: pk})
		mu.Unlock()
		return nil
	})
	drainEvents := func() []rawS2CEvent {
		barrierSeq++
		id := int64(0x7F000000) + barrierSeq
		ch := make(chan struct{})
		mu.Lock()
		barrierID = id
		barrierCh = ch
		mu.Unlock()

		// Let flushLoop drain in strict FIFO order so all prior packets arrive
		// and are decoded before the KeepAlive barrier is processed.
		s.writePacket(&v777.PlayS2CKeepAlivePacket{KeepAliveID: id})
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for packet barrier %d", id)
		}

		mu.Lock()
		defer mu.Unlock()
		out := events
		events = nil
		return out
	}
	s.conf.BlockRegistry = world.DefaultBlockRegistry

	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	playerPos := mgl64.Vec3{0.5, 64, 0.5}
	logPos := cube.Pos{0, 64, 2}

	var pH *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Stone{}, nil)
			}
		}
		tx.SetBlock(logPos, block.Log{Wood: block.OakWood(), Axis: cube.Y}, nil)
		p := tx.AddEntity(world.EntitySpawnOpts{Position: playerPos}.New(player.Type, player.Config{
			Client:   s,
			Name:     "Breaker",
			Position: playerPos,
			GameMode: world.GameModeCreative,
		})).(*player.Player)
		pH = p.H()
		s.ent = pH
		s.entityMu.Lock()
		s.entityRuntimeIDs[pH] = selfEntityID
		s.entityMu.Unlock()
		s.initChunkLoader(tx, playerPos)
		s.chunkLoader.Load(tx, 9)
		p.StartFlying()
	})
	w.AdvanceTick()
	drainEvents()

	// Switch Creative (flying) -> Survival and inspect exact packets (should have NO duplicate GameEvent).
	var gmEvents, abilityEvents int
	<-w.Exec(func(tx *world.Tx) {
		ent, _ := pH.Entity(tx)
		ent.(*player.Player).SetGameMode(world.GameModeSurvival)
	})
	for _, ev := range drainEvents() {
		t.Logf("[SetGameMode->Survival] %s (id=0x%02X, size=%d): %+v", tracePacketName(ev.id), ev.id, ev.size, ev.pk)
		if ev.id == v777.PlayS2CGameEvent {
			gmEvents++
		}
		if ev.id == v777.PlayS2CPlayerAbilities {
			abilityEvents++
		}
	}
	if gmEvents != 1 {
		t.Fatalf("SetGameMode from Creative flying emitted %d GameEvent packets, want 1", gmEvents)
	}
	if abilityEvents != 1 {
		t.Fatalf("SetGameMode from Creative flying emitted %d PlayerAbilities packets, want 1", abilityEvents)
	}

	// Send StartDestroyBlock on oak log.
	<-w.Exec(func(tx *world.Tx) {
		ent, _ := pH.Entity(tx)
		p := ent.(*player.Player)
		if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(logPos[0]), Y: int32(logPos[1]), Z: int32(logPos[2])},
			Direction: uint8(cube.FaceNorth),
			Sequence:  1,
		}, tx, p); err != nil {
			t.Fatalf("StartDestroyBlock: %v", err)
		}
	})
	for _, ev := range drainEvents() {
		t.Logf("[start] %s (id=0x%02X, size=%d): %+v", tracePacketName(ev.id), ev.id, ev.size, ev.pk)
	}

	// Tick 0..59: MovePlayerStatusOnly every tick, Punch every 6 ticks, tickWorld every tick.
	s.teleportMu.Lock()
	s.lastPos = playerPos
	s.lastRot = cube.Rotation{}
	s.teleportMu.Unlock()

	var event2019, event2020, unexpected int
	wantLogPos := java.Position{X: int32(logPos[0]), Y: int32(logPos[1]), Z: int32(logPos[2])}
	wantFaceData := int32(javaFaceOrdinal(cube.FaceNorth))
	for tick := 0; tick < 60; tick++ {
		<-w.Exec(func(tx *world.Tx) {
			ent, _ := pH.Entity(tx)
			p := ent.(*player.Player)
			if err := s.handleMovePlayerStatusOnly(&v777.PlayC2SMovePlayerStatusOnlyPacket{
				Flags: v777.MoveFlagOnGround,
			}, tx, p); err != nil {
				t.Fatalf("tick %d MovePlayerStatusOnly: %v", tick, err)
			}
			if tick%6 == 0 {
				if err := s.handlePunch(&v777.PlayC2SPunchPacket{}, tx, p); err != nil {
					t.Fatalf("tick %d Punch: %v", tick, err)
				}
			}
			if err := s.tickWorld(tx, p); err != nil {
				t.Fatalf("tick %d tickWorld: %v", tick, err)
			}
		})
		w.AdvanceTick()
		for _, ev := range drainEvents() {
			if ev.id == v777.PlayS2CLevelEvent {
				le := ev.pk.(*v777.PlayS2CLevelEventPacket)
				if le.Pos != wantLogPos || le.Data != wantFaceData {
					t.Fatalf("tick %d unexpected LevelEvent: %+v", tick, le)
				}
				switch le.Type {
				case 2019:
					event2019++
				case 2020:
					event2020++
				default:
					t.Fatalf("tick %d unexpected LevelEvent type %d", tick, le.Type)
				}
				continue
			}
			t.Logf("[tick %02d] %s (id=0x%02X, size=%d): %+v", tick, tracePacketName(ev.id), ev.id, ev.size, ev.pk)
			if ev.id != v777.PlayS2CSetTime && ev.id != v777.PlayS2CKeepAlive {
				unexpected++
			}
		}
	}
	t.Logf("during ticks 0..59: LevelEvent 2019=%d, LevelEvent 2020=%d, unexpected=%d", event2019, event2020, unexpected)
	if event2020 != 15 || event2019 != 45 {
		t.Fatalf("LevelEvent counts = (2019=%d, 2020=%d), want (45, 15)", event2019, event2020)
	}

	// Tick 60: ActionStopDestroyBlock finishes breaking the oak log.
	<-w.Exec(func(tx *world.Tx) {
		ent, _ := pH.Entity(tx)
		p := ent.(*player.Player)
		if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStopDestroyBlock,
			Pos:       java.Position{X: int32(logPos[0]), Y: int32(logPos[1]), Z: int32(logPos[2])},
			Direction: uint8(cube.FaceNorth),
			Sequence:  2,
		}, tx, p); err != nil {
			t.Fatalf("StopDestroyBlock: %v", err)
		}
	})
	var afterBlock world.Block
	<-w.Exec(func(tx *world.Tx) {
		afterBlock = tx.Block(logPos)
	})
	for _, ev := range drainEvents() {
		t.Logf("[tick 60 stop] %s (id=0x%02X, size=%d): %+v", tracePacketName(ev.id), ev.id, ev.size, ev.pk)
	}
	if _, isAir := afterBlock.(block.Air); !isAir {
		t.Fatalf("expected oak log broken to Air after 60 ticks, got %T", afterBlock)
	}
	if unexpected != 0 {
		t.Fatalf("observed %d unexpected non-SetTime S2C packets during 60-tick mining loop (see log)", unexpected)
	}
}

type abortCountControllable struct {
	stubControllable
	canReach bool
	aborts   int
	speed    float64
	sprint   bool
}

func (c *abortCountControllable) CanReach(mgl64.Vec3) bool { return c.canReach }
func (c *abortCountControllable) AbortBreaking()           { c.aborts++ }
func (c *abortCountControllable) Speed() float64           { return c.speed }
func (c *abortCountControllable) Sprinting() bool          { return c.sprint }
func (c *abortCountControllable) Flying() bool             { return false }
func (c *abortCountControllable) FlightSpeed() float64     { return 0.05 }
func (c *abortCountControllable) Effects() []effect.Effect { return nil }
func (c *abortCountControllable) GameMode() world.GameMode { return world.GameModeSurvival }

func TestDesyncFixesAbortAndAbilitiesWalkSpeed(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		r := java.NewReader(body)
		if id == v777.PlayS2CPlayerAbilities {
			pk := new(v777.PlayS2CPlayerAbilitiesPacket)
			pk.Decode(r)
			return pk
		}
		return nil
	})
	c := &abortCountControllable{canReach: false, speed: 0.13, sprint: true}

	// Out-of-reach StartDestroyBlock while breaking clears s.breaking AND calls AbortBreaking().
	s.setBreaking(cube.Pos{}, cube.FaceUp)
	if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       java.Position{X: 999, Y: 64, Z: 999},
		Direction: uint8(cube.FaceUp),
		Sequence:  1,
	}, nil, c); err != nil {
		t.Fatalf("out-of-reach StartDestroyBlock: %v", err)
	}
	if s.isBreaking() || c.aborts != 1 {
		t.Fatalf("out-of-reach: breaking=%v aborts=%d, want false/1", s.isBreaking(), c.aborts)
	}

	// Loaded-air StartDestroyBlock calls AbortBreaking().
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	c.canReach = true
	s.setBreaking(cube.Pos{}, cube.FaceUp)
	<-w.Exec(func(tx *world.Tx) {
		airPos := cube.Pos{2, 64, 2}
		tx.SetBlock(airPos, block.Air{}, nil)
		if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(airPos[0]), Y: int32(airPos[1]), Z: int32(airPos[2])},
			Direction: uint8(cube.FaceUp),
			Sequence:  2,
		}, tx, c); err != nil {
			t.Fatalf("loaded-air StartDestroyBlock: %v", err)
		}
	})
	if s.isBreaking() || c.aborts != 2 {
		t.Fatalf("loaded-air: breaking=%v aborts=%d, want false/2", s.isBreaking(), c.aborts)
	}

	// SendAbilities strips sprint multiplier (0.13 -> 0.1) via bound selfCtrl.
	ex := s.extras()
	ex.mu.Lock()
	ex.selfCtrl = c
	ex.mu.Unlock()
	s.SendAbilities(c)
	s.flushPendingNow(t)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("SendAbilities emitted %d packets, want 1", len(got))
	}
	ab := got[0].(*v777.PlayS2CPlayerAbilitiesPacket)
	if math.Abs(float64(ab.WalkingSpeed)-0.1) > 1e-6 {
		t.Fatalf("SendAbilities WalkingSpeed = %v, want 0.1", ab.WalkingSpeed)
	}
}

func findEntityDataEntry(entries []v777.EntityDataEntry, idx uint8) *v777.EntityDataEntry {
	for i := range entries {
		if entries[i].Index == idx {
			return &entries[i]
		}
	}
	return nil
}

type deadShulker struct{ *entity.Shulker }

func (deadShulker) Dead() bool { return true }

type variant0Shulker struct{ *entity.Shulker }

func (variant0Shulker) Color() uint8 { return 0 }

func TestShulkerMetadataAndVanillaSounds(t *testing.T) {
	s, pkts := newCapturingSession(t)
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	faces := []cube.Face{cube.FaceDown, cube.FaceUp, cube.FaceNorth, cube.FaceSouth, cube.FaceWest, cube.FaceEast}
	<-w.Exec(func(tx *world.Tx) {
		for _, face := range faces {
			sh := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, entity.ShulkerBehaviourConfig{AttachFace: face})).(*entity.Shulker)
			e16 := findEntityDataEntry(s.buildEntityMetadata(sh), 16)
			if e16 == nil || e16.Serializer != v777.SerDirection || e16.Value != int32(face) {
				t.Fatalf("face %v: index 16 = %+v, want SerDirection(%d)", face, e16, int32(face))
			}
		}
		for _, peek := range []uint8{0, 30, 100} {
			sh := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, entity.ShulkerBehaviourConfig{Peek: peek})).(*entity.Shulker)
			e17 := findEntityDataEntry(s.buildEntityMetadata(sh), 17)
			if e17 == nil || e17.Serializer != v777.SerByte || e17.Value != byte(peek) {
				t.Fatalf("peek %d: index 17 = %+v, want SerByte(%d)", peek, e17, peek)
			}
		}
		for _, tc := range []struct{ variant, want uint8 }{{16, 16}, {1, 14}, {5, 10}, {15, 0}} {
			sh := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, entity.ShulkerBehaviourConfig{Color: tc.variant})).(*entity.Shulker)
			e18 := findEntityDataEntry(s.buildEntityMetadata(sh), 18)
			if e18 == nil || e18.Serializer != v777.SerByte || e18.Value != byte(tc.want) {
				t.Fatalf("variant %d: index 18 = %+v, want SerByte(%d)", tc.variant, e18, tc.want)
			}
		}
		// Variant 0 (black in Bedrock) -> Java dye 15.
		closed := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}, entity.ShulkerBehaviourConfig{Peek: 0})).(*entity.Shulker)
		if e18 := findEntityDataEntry(s.buildEntityMetadata(variant0Shulker{closed}), 18); e18 == nil || e18.Serializer != v777.SerByte || e18.Value != byte(15) {
			t.Fatalf("variant 0: index 18 = %+v, want SerByte(15)", e18)
		}
		// Closed (Peek=0) vs Open (Peek=100) hurt sound + death sound + no hurt sound when Dead().
		open := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 1}}, entity.ShulkerBehaviourConfig{Peek: 100})).(*entity.Shulker)
		s.allocateEntityID(closed.H())
		s.allocateEntityID(open.H())
		pkts.drain()
		assertShulkerActionSound(t, s, pkts, closed, entity.HurtAction{}, "minecraft:entity.shulker.hurt_closed", true)
		assertShulkerActionSound(t, s, pkts, open, entity.HurtAction{}, "minecraft:entity.shulker.hurt", true)
		assertShulkerActionSound(t, s, pkts, deadShulker{open}, entity.HurtAction{}, "", false)
		assertShulkerActionSound(t, s, pkts, open, entity.DeathAction{}, "minecraft:entity.shulker.death", true)
	})

	data := javadata.Latest()
	for _, name := range []string{
		"entity.shulker.open", "entity.shulker.close", "entity.shulker.shoot",
		"entity.shulker.teleport", "entity.shulker.ambient",
		"entity.shulker_bullet.hit", "entity.shulker_bullet.hurt",
		"minecraft:entity.shulker.open", "minecraft:entity.shulker_bullet.hit",
	} {
		wantName := name
		if len(wantName) < 10 || wantName[:10] != "minecraft:" {
			wantName = "minecraft:" + wantName
		}
		wantID, _, _, ok := data.ResolveSoundEvent(wantName)
		if !ok {
			t.Fatalf("missing registry sound %q", wantName)
		}
		holder, src, _, _, mapped := mapJavaSound(data, sound.Custom{Name: name})
		if !mapped || holder.HasDirect || holder.ID != wantID || src != v777.SoundSourceHostile {
			t.Fatalf("mapJavaSound(%q) = (holder=%+v src=%d ok=%v), want (ID=%d Hostile true)", name, holder, src, mapped, wantID)
		}
	}
}

func assertShulkerActionSound(t *testing.T, s *Session, pkts *packetCapture, sh world.Entity, act world.EntityAction, wantName string, wantSound bool) {
	t.Helper()
	s.ViewEntityAction(sh, act)
	var gotSound *v777.PlayS2CSoundPacket
	var gotHurtAnim bool
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CSoundPacket:
			gotSound = p
		case *v777.PlayS2CHurtAnimationPacket:
			gotHurtAnim = true
		}
	}
	if _, isHurt := act.(entity.HurtAction); isHurt && !gotHurtAnim {
		t.Fatalf("expected HurtAnimation for %s (wantSound=%v)", wantName, wantSound)
	}
	if !wantSound {
		if gotSound != nil {
			t.Fatalf("expected no sound packet for dead shulker, got %+v", gotSound)
		}
		return
	}
	wantID, _, _, ok := s.table().ResolveSoundEvent(wantName)
	if !ok {
		t.Fatalf("missing sound %q in table", wantName)
	}
	if gotSound == nil || gotSound.Sound.ID != wantID || gotSound.Source != v777.SoundSourceHostile {
		t.Fatalf("action %T: got sound %+v, want ID=%d Source=Hostile", act, gotSound, wantID)
	}
}

func TestDragonFireballAndBreathCloudPackets(t *testing.T) {
	s, pkts := newRawCapturingSession(t, decodeExtraS2C)
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	data := javadata.Latest()

	fbType, ok := entity.DefaultRegistry.Lookup("minecraft:dragon_fireball")
	if !ok {
		t.Fatal("missing minecraft:dragon_fireball in entity.DefaultRegistry")
	}
	cloudType, ok := entity.DefaultRegistry.Lookup("minecraft:area_effect_cloud")
	if !ok {
		t.Fatal("missing minecraft:area_effect_cloud in entity.DefaultRegistry")
	}

	dragonBreathID, _, _, ok := data.ResolveParticleType("minecraft:dragon_breath")
	if !ok {
		t.Fatal("missing minecraft:dragon_breath particle type")
	}
	entityEffectID, _, _, ok := data.ResolveParticleType("minecraft:entity_effect")
	if !ok {
		t.Fatal("missing minecraft:entity_effect particle type")
	}

	var (
		dragonID   int32
		fireballID int32
		fbFound    bool
		spawnPks   []v777.Packet
		breathMeta []v777.EntityDataEntry
		potionMeta []v777.EntityDataEntry
	)
	poison := potion.Poison()
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}))
		dragonID = s.allocateEntityID(dragon.H())

		fb := tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{0, 79, 2},
			Velocity: mgl64.Vec3{0, -0.05, 0.1},
		}.New(fbType, entity.ProjectileBehaviourConfig{
			Owner:        dragon.H(),
			Acceleration: 0.1,
		}))
		pkts.drain()

		s.ViewEntity(fb)
		fireballID, fbFound = s.lookupEntityID(fb.H())
		spawnPks = pkts.drain()

		breathCloud := tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{1, 64, 1},
		}.New(cloudType, entity.AreaEffectCloudBehaviourConfig{
			Potion:   potion.StrongHarming(),
			Radius:   4.5,
			Particle: entity.CloudParticleDragonBreath,
		}))
		breathMeta = s.buildEntityMetadata(breathCloud)

		potionCloud := tx.AddEntity(world.EntitySpawnOpts{
			Position: mgl64.Vec3{2, 64, 2},
		}.New(cloudType, entity.AreaEffectCloudBehaviourConfig{
			Potion:   poison,
			Radius:   3.0,
			Particle: entity.CloudParticlePotion,
		}))
		potionMeta = s.buildEntityMetadata(potionCloud)
	})

	if !fbFound {
		t.Fatal("fireball entity ID not allocated")
	}
	var addPk *v777.PlayS2CAddEntityPacket
	var powerPk *v777.PlayS2CProjectilePowerPacket
	var dataPk *v777.PlayS2CSetEntityDataPacket
	for _, pk := range spawnPks {
		switch p := pk.(type) {
		case *v777.PlayS2CAddEntityPacket:
			addPk = p
		case *v777.PlayS2CProjectilePowerPacket:
			powerPk = p
		case *v777.PlayS2CSetEntityDataPacket:
			dataPk = p
		}
	}
	if addPk == nil {
		t.Fatal("missing PlayS2CAddEntityPacket for dragon_fireball")
	}
	if addPk.TypeID != 38 {
		t.Fatalf("dragon_fireball TypeID = %d, want 38", addPk.TypeID)
	}
	if addPk.Movement.X == 0 && addPk.Movement.Y == 0 && addPk.Movement.Z == 0 {
		t.Fatalf("dragon_fireball Movement is zero: %+v", addPk.Movement)
	}
	if addPk.Data != dragonID {
		t.Fatalf("dragon_fireball Data = %d, want dragonID=%d", addPk.Data, dragonID)
	}
	if powerPk == nil {
		t.Fatal("missing PlayS2CProjectilePowerPacket for dragon_fireball")
	}
	if powerPk.EntityID != fireballID || powerPk.AccelerationPower != 0.1 {
		t.Fatalf("PlayS2CProjectilePowerPacket = %+v, want EntityID=%d AccelerationPower=0.1", powerPk, fireballID)
	}
	if dataPk == nil {
		t.Fatal("missing PlayS2CSetEntityDataPacket for dragon_fireball")
	}
	flagsEntry := findEntityDataEntry(dataPk.Items, 0)
	if flagsEntry == nil || flagsEntry.Serializer != v777.SerByte {
		t.Fatalf("missing/invalid index 0 flags entry: %+v", flagsEntry)
	}
	if flags, ok := flagsEntry.Value.(byte); !ok || flags&0x20 != 0 {
		t.Fatalf("dragon_fireball should not be invisible, flags=%v", flagsEntry.Value)
	}

	// Dragon's breath AreaEffectCloud uses minecraft:dragon_breath with Power=1.0.
	e8 := findEntityDataEntry(breathMeta, 8)
	if e8 == nil || e8.Serializer != v777.SerFloat || e8.Value != float32(4.5) {
		t.Fatalf("breath cloud index 8 = %+v, want SerFloat(4.5)", e8)
	}
	e10 := findEntityDataEntry(breathMeta, 10)
	if e10 == nil || e10.Serializer != v777.SerParticle {
		t.Fatalf("breath cloud index 10 = %+v, want SerParticle", e10)
	}
	bp, ok := e10.Value.(v777.ParticleOptions)
	if !ok || bp.TypeID != dragonBreathID || bp.TypeID == entityEffectID || bp.Power != 1.0 {
		t.Fatalf("breath cloud particle = %+v, want TypeID=%d (not %d) Power=1.0", e10.Value, dragonBreathID, entityEffectID)
	}

	// Regular potion AreaEffectCloud still emits minecraft:entity_effect with potion RGBA color.
	pe10 := findEntityDataEntry(potionMeta, 10)
	if pe10 == nil || pe10.Serializer != v777.SerParticle {
		t.Fatalf("potion cloud index 10 = %+v, want SerParticle", pe10)
	}
	pp, ok := pe10.Value.(v777.ParticleOptions)
	c := poison.Effects()[0].Type().RGBA()
	wantColor := int32(uint32(0xFF)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
	if !ok || pp.TypeID != entityEffectID || pp.Color != wantColor {
		t.Fatalf("potion cloud particle = %+v, want TypeID=%d Color=0x%08x", pe10.Value, entityEffectID, uint32(wantColor))
	}

	// Hostile End sound sources (with and without minecraft: prefix).
	for _, name := range []string{
		"entity.dragon_fireball.explode",
		"entity.ender_dragon.shoot",
		"entity.enderman.teleport",
		"minecraft:entity.dragon_fireball.explode",
		"minecraft:entity.ender_dragon.shoot",
		"minecraft:entity.enderman.teleport",
	} {
		_, src, _, _, mapped := mapJavaSound(data, sound.Custom{Name: name})
		if !mapped || src != v777.SoundSourceHostile {
			t.Fatalf("mapJavaSound(%q) source=%d mapped=%v, want Hostile (%d) true", name, src, mapped, v777.SoundSourceHostile)
		}
	}
}

func TestJavaSendEffectSkipsInstantAndZeroDurationEffects(t *testing.T) {
	s, pkts := newRawPacketSession(t, decodeExtraS2C)

	// Instant effects emit zero PlayS2CUpdateMobEffectPacket.
	for _, ef := range []effect.Effect{
		effect.NewInstant(effect.InstantDamage, 2),
		effect.NewInstantWithPotency(effect.InstantDamage, 2, 0.5),
		effect.NewInstant(effect.InstantHealth, 2),
	} {
		s.SendEffect(ef)
		s.flushPendingNow(t)
		if got := pkts.drain(); len(got) != 0 {
			t.Fatalf("instant effect %v emitted %d packets, want 0: %+v", ef.Type(), len(got), got)
		}
	}

	// Zero-duration lasting effect emits zero PlayS2CUpdateMobEffectPacket.
	s.SendEffect(effect.New(effect.Poison, 1, 0))
	s.flushPendingNow(t)
	if got := pkts.drain(); len(got) != 0 {
		t.Fatalf("zero-duration Poison emitted %d packets, want 0: %+v", len(got), got)
	}

	// Positive sub-tick lasting effect clamps DurationTicks to 1 (never 0).
	s.SendEffect(effect.New(effect.Poison, 1, 25*time.Millisecond))
	s.flushPendingNow(t)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("25ms Poison emitted %d packets, want 1", len(got))
	}
	upd, ok := got[0].(*v777.PlayS2CUpdateMobEffectPacket)
	if !ok || upd.DurationTicks != 1 {
		t.Fatalf("25ms Poison packet = %+v, want PlayS2CUpdateMobEffectPacket with DurationTicks=1", got[0])
	}

	// Normal lasting effect emits DurationTicks == 60, and removal emits PlayS2CRemoveMobEffectPacket.
	s.SendEffect(effect.New(effect.Poison, 1, 3*time.Second))
	s.flushPendingNow(t)
	got = pkts.drain()
	if len(got) != 1 {
		t.Fatalf("3s Poison emitted %d packets, want 1", len(got))
	}
	upd, ok = got[0].(*v777.PlayS2CUpdateMobEffectPacket)
	if !ok || upd.DurationTicks != 60 {
		t.Fatalf("3s Poison packet = %+v, want PlayS2CUpdateMobEffectPacket with DurationTicks=60", got[0])
	}

	s.SendEffectRemoval(effect.Poison)
	s.flushPendingNow(t)
	got = pkts.drain()
	if len(got) != 1 {
		t.Fatalf("SendEffectRemoval(Poison) emitted %d packets, want 1", len(got))
	}
	rem, ok := got[0].(*v777.PlayS2CRemoveMobEffectPacket)
	if !ok || rem.EffectID != upd.EffectID {
		t.Fatalf("SendEffectRemoval(Poison) packet = %+v, want PlayS2CRemoveMobEffectPacket with EffectID=%d", got[0], upd.EffectID)
	}
}

type mockEndermanMeta struct {
	*entity.Enderman
	carry    world.Block
	hasCarry bool
	angry    bool
	staredAt bool
}

func (m mockEndermanMeta) CarriedBlock() (world.Block, bool) { return m.carry, m.hasCarry }
func (m mockEndermanMeta) Angry() bool                       { return m.angry }
func (m mockEndermanMeta) StaredAt() bool                    { return m.staredAt }

func assertEndermanMeta(t *testing.T, label string, entries []v777.EntityDataEntry, wantCarry java.Optional[int32], wantCreepy, wantStared bool) {
	t.Helper()
	e16 := findEntityDataEntry(entries, 16)
	if e16 == nil || e16.Serializer != v777.SerOptionalBlockState {
		t.Fatalf("%s: index 16 = %+v, want SerOptionalBlockState", label, e16)
	}
	gotCarry, ok := e16.Value.(java.Optional[int32])
	if !ok || gotCarry != wantCarry {
		t.Fatalf("%s: index 16 value = %+v, want %+v", label, e16.Value, wantCarry)
	}
	e17 := findEntityDataEntry(entries, 17)
	if e17 == nil || e17.Serializer != v777.SerBoolean || e17.Value != wantCreepy {
		t.Fatalf("%s: index 17 = %+v, want SerBoolean(%v)", label, e17, wantCreepy)
	}
	e18 := findEntityDataEntry(entries, 18)
	if e18 == nil || e18.Serializer != v777.SerBoolean || e18.Value != wantStared {
		t.Fatalf("%s: index 18 = %+v, want SerBoolean(%v)", label, e18, wantStared)
	}
}

func TestEndermanMetadataCarryCreepyAndStaredAt(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.conf.BlockRegistry = world.DefaultBlockRegistry
	w := world.Config{Entities: entity.DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	dirtID := blockToJavaStateID(s.table(), s.blockRegistry(), block.Dirt{})
	if dirtID <= 0 {
		t.Fatalf("expected positive Java state ID for Dirt, got %d", dirtID)
	}
	<-w.Exec(func(tx *world.Tx) {
		em := tx.AddEntity(entity.NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*entity.Enderman)

		// Calm Enderman.
		assertEndermanMeta(t, "calm", s.buildEntityMetadata(em), java.None[int32](), false, false)

		// Carrying block.
		if !em.CarryBlock(block.Dirt{}) {
			t.Fatal("CarryBlock(Dirt) returned false")
		}
		assertEndermanMeta(t, "carrying dirt", s.buildEntityMetadata(em), java.Some(dirtID), false, false)

		// Dropping carried block clears index 16.
		if _, ok := em.DropCarriedBlock(); !ok {
			t.Fatal("DropCarriedBlock returned false")
		}
		assertEndermanMeta(t, "dropped dirt", s.buildEntityMetadata(em), java.None[int32](), false, false)

		// Stared at (before aggro completes).
		stared := mockEndermanMeta{Enderman: em, staredAt: true}
		assertEndermanMeta(t, "stared at", s.buildEntityMetadata(stared), java.None[int32](), false, true)

		// Angry (without staredAt).
		angry := mockEndermanMeta{Enderman: em, angry: true}
		assertEndermanMeta(t, "angry", s.buildEntityMetadata(angry), java.None[int32](), true, false)

		// Stared at + angry + carrying block.
		both := mockEndermanMeta{Enderman: em, carry: block.Dirt{}, hasCarry: true, angry: true, staredAt: true}
		assertEndermanMeta(t, "carrying+angry+stared", s.buildEntityMetadata(both), java.Some(dirtID), true, true)
	})
}

func TestViewEntityTeleportUsesPositionSyncForDeltaBase(t *testing.T) {
	s, pkts := newRawPacketSession(t, decodeExtraS2C)
	w := world.Config{Entities: entity.DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		em := tx.AddEntity(entity.NewEnderman(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 62, 0.5}})).(*entity.Enderman)
		s.ViewEntity(em)
		pkts.drain()

		dest := mgl64.Vec3{10.5, 65, 10.5}
		s.ViewEntityTeleport(em, dest)
		var gotSync *v777.PlayS2CEntityPositionSyncPacket
		for _, pk := range pkts.drain() {
			switch p := pk.(type) {
			case *v777.PlayS2CTeleportEntityPacket:
				t.Fatalf("ViewEntityTeleport must not emit PlayS2CTeleportEntityPacket, got %+v", p)
			case *v777.PlayS2CEntityPositionSyncPacket:
				gotSync = p
			}
		}
		wantPos := v777.Vec3{X: 10.5, Y: 65, Z: 10.5}
		if gotSync == nil || gotSync.Position.EndPosition != wantPos {
			t.Fatalf("expected PlayS2CEntityPositionSyncPacket with EndPosition=%+v, got %+v", wantPos, gotSync)
		}

		s.ViewEntityMove(em, &world.EntityMove{
			Pos:      mgl64.Vec3{11.0, 65, 10.5},
			Changed:  world.MovePosition,
			OnGround: true,
		})
		var gotMove *v777.PlayS2CMoveEntityPosPacket
		for _, pk := range pkts.drain() {
			if p, ok := pk.(*v777.PlayS2CMoveEntityPosPacket); ok {
				gotMove = p
			}
		}
		if gotMove == nil || len(gotMove.Delta.Steps) != 0 || gotMove.Delta.XA != 2048 || gotMove.Delta.YA != 0 || gotMove.Delta.ZA != 0 {
			t.Fatalf("expected PlayS2CMoveEntityPosPacket with Delta={XA:2048, YA:0, ZA:0}, got %+v", gotMove)
		}
	})
}
