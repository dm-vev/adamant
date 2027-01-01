package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func decodeSectionBlockState(t *testing.T, sec v777.LevelChunkSection, directBits, x, y, z int) int32 {
	t.Helper()
	if sec.States.BitsPerEntry == 0 {
		return sec.States.Value
	}
	const cells = 4096
	bpe := int(sec.States.BitsPerEntry)
	vals := make([]int32, cells)
	perLong := 64 / bpe
	mask := (uint64(1) << bpe) - 1
	for i := range cells {
		longIdx := i / perLong
		bitOff := (i % perLong) * bpe
		vals[i] = int32((sec.States.Data[longIdx] >> bitOff) & mask)
	}
	idx := (y << 8) | (z << 4) | x
	if len(sec.States.Palette) > 0 {
		return sec.States.Palette[vals[idx]]
	}
	_ = directBits
	return vals[idx]
}

func assertChestState(t *testing.T, data *javadata.Table, sid int32, wantName, wantFacing, wantType, wantWet string) {
	t.Helper()
	name, props, ok := data.BlockStateByID(sid)
	if !ok {
		t.Fatalf("invalid Java block state ID %d (want %s facing=%s type=%s waterlogged=%s)", sid, wantName, wantFacing, wantType, wantWet)
	}
	if name != wantName || props["facing"] != wantFacing || props["type"] != wantType || props["waterlogged"] != wantWet {
		t.Fatalf("state %d = %s %v, want %s facing=%s type=%s waterlogged=%s",
			sid, name, props, wantName, wantFacing, wantType, wantWet)
	}
}

func TestMapChestStatePairedAndUnpaired(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	data := javadata.Latest()
	bm := blockMapForProtocol(data, world.DefaultBlockRegistry)

	pos := cube.Pos{4, 64, 5}
	facing := cube.North

	baseCopper := block.NewCopperChest()
	baseCopper.Facing = facing
	baseCopper.Oxidation = block.ExposedOxidation()
	baseCopper.Waxed = true

	types := []struct {
		name     string
		wantName string
		make     func(kind string) world.Block
		unpaired world.Block
	}{
		{
			name:     "chest",
			wantName: "minecraft:chest",
			make: func(kind string) world.Block {
				c := block.NewChest()
				c.Facing = facing
				return c.WithChestState(nil, pos, kind)
			},
			unpaired: block.Chest{Facing: facing},
		},
		{
			name:     "trapped_chest",
			wantName: "minecraft:trapped_chest",
			make: func(kind string) world.Block {
				c := block.NewTrappedChest()
				c.Facing = facing
				return c.WithChestState(nil, pos, kind)
			},
			unpaired: block.TrappedChest{Chest: block.Chest{Facing: facing}},
		},
		{
			name:     "waxed_exposed_copper_chest",
			wantName: "minecraft:waxed_exposed_copper_chest",
			make: func(kind string) world.Block {
				return baseCopper.WithChestState(nil, pos, kind)
			},
			unpaired: baseCopper,
		},
	}

	for _, tc := range types {
		t.Run(tc.name, func(t *testing.T) {
			for _, kind := range []string{"left", "right"} {
				b := tc.make(kind)
				for _, wet := range []bool{false, true} {
					sid, ok := bm.mapChestState(pos, b, wet)
					if !ok {
						t.Fatalf("mapChestState(%s, wet=%v) returned ok=false", kind, wet)
					}
					wetStr := "false"
					if wet {
						wetStr = "true"
					}
					assertChestState(t, data, sid, tc.wantName, facing.String(), kind, wetStr)
				}
			}

			// Unpaired returns ok=false from mapChestState and maps to type=single via mapBlock.
			if _, ok := bm.mapChestState(pos, tc.unpaired, false); ok {
				t.Fatalf("expected unpaired %s to return ok=false", tc.name)
			}
			singleSID := bm.mapBlock(tc.unpaired)
			assertChestState(t, data, singleSID, tc.wantName, facing.String(), "single", "false")
		})
	}
}

func TestPairedChestsInViewBlockUpdateAndViewChunk(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	data := javadata.Latest()
	reg := world.DefaultBlockRegistry
	bm := blockMapForProtocol(data, reg)
	waterRID := reg.BlockRuntimeID(block.Water{Still: true, Depth: 8})
	if waterRID == bm.airRID {
		t.Fatal("missing still water RID")
	}

	dryLeftPos := cube.Pos{2, 64, 3}
	dryRightPos := dryLeftPos.Side(cube.North.RotateRight().Face())
	wetLeftPos := cube.Pos{6, 64, 3}
	wetRightPos := wetLeftPos.Side(cube.North.RotateRight().Face())

	dryLeft := block.NewChest()
	dryLeft.Facing = cube.North
	dryLeftBlk := dryLeft.WithChestState(nil, dryLeftPos, "left")

	dryRight := block.NewTrappedChest()
	dryRight.Facing = cube.North
	dryRightBlk := dryRight.WithChestState(nil, dryRightPos, "right")

	wetLeft := block.NewCopperChest()
	wetLeft.Facing = cube.North
	wetLeftBlk := wetLeft.WithChestState(nil, wetLeftPos, "left")

	wetRight := block.NewChest()
	wetRight.Facing = cube.North
	wetRightBlk := wetRight.WithChestState(nil, wetRightPos, "right")

	c := chunk.New(reg, world.Overworld.Range())
	c.SetBlock(uint8(dryLeftPos[0]), int16(dryLeftPos[1]), uint8(dryLeftPos[2]), 0, reg.BlockRuntimeID(dryLeftBlk))
	c.SetBlock(uint8(dryRightPos[0]), int16(dryRightPos[1]), uint8(dryRightPos[2]), 0, reg.BlockRuntimeID(dryRightBlk))
	c.SetBlock(uint8(wetLeftPos[0]), int16(wetLeftPos[1]), uint8(wetLeftPos[2]), 0, reg.BlockRuntimeID(wetLeftBlk))
	c.SetBlock(uint8(wetLeftPos[0]), int16(wetLeftPos[1]), uint8(wetLeftPos[2]), 1, waterRID)
	c.SetBlock(uint8(wetRightPos[0]), int16(wetRightPos[1]), uint8(wetRightPos[2]), 0, reg.BlockRuntimeID(wetRightBlk))
	c.SetBlock(uint8(wetRightPos[0]), int16(wetRightPos[1]), uint8(wetRightPos[2]), 1, waterRID)

	col := &world.Column{
		Chunk: c,
		BlockEntities: map[cube.Pos]world.Block{
			dryLeftPos:  dryLeftBlk,
			dryRightPos: dryRightBlk,
			wetLeftPos:  wetLeftBlk,
			wetRightPos: wetRightBlk,
		},
	}

	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		r := java.NewReader(body)
		switch id {
		case v777.PlayS2CLevelChunkWithLight:
			pk := new(v777.PlayS2CLevelChunkWithLightPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CBlockUpdate:
			pk := new(v777.PlayS2CBlockUpdatePacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CSectionBlocksUpdate:
			pk := new(v777.PlayS2CSectionBlocksUpdatePacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		}
		return nil
	})
	s.dimMu.Lock()
	s.dim = world.Overworld
	s.dimMu.Unlock()

	// 1. Verify ViewChunk uses collectColumnBlockStateOverrides (dry and waterlogged).
	s.ViewChunk(world.ChunkPos{0, 0}, world.Overworld, col)
	s.flushPendingNow(t)
	var chunkPk *v777.PlayS2CLevelChunkWithLightPacket
	for _, pk := range pkts.drain() {
		if cp, ok := pk.(*v777.PlayS2CLevelChunkWithLightPacket); ok {
			chunkPk = cp
		}
	}
	if chunkPk == nil {
		t.Fatal("ViewChunk did not emit PlayS2CLevelChunkWithLightPacket")
	}
	sections, err := v777.DecodeChunkSections(chunkPk.ChunkData.Data, 24)
	if err != nil {
		t.Fatalf("DecodeChunkSections: %v", err)
	}
	subIdx := c.SubIndex(64)
	sec := sections[subIdx]
	directBits := bm.meta.directBlockBits
	assertChestState(t, data, decodeSectionBlockState(t, sec, directBits, dryLeftPos[0], dryLeftPos[1]&15, dryLeftPos[2]), "minecraft:chest", "north", "left", "false")
	assertChestState(t, data, decodeSectionBlockState(t, sec, directBits, dryRightPos[0], dryRightPos[1]&15, dryRightPos[2]), "minecraft:trapped_chest", "north", "right", "false")
	assertChestState(t, data, decodeSectionBlockState(t, sec, directBits, wetLeftPos[0], wetLeftPos[1]&15, wetLeftPos[2]), "minecraft:copper_chest", "north", "left", "true")
	assertChestState(t, data, decodeSectionBlockState(t, sec, directBits, wetRightPos[0], wetRightPos[1]&15, wetRightPos[2]), "minecraft:chest", "north", "right", "true")

	// 2. Verify ViewBlockUpdate and ViewBlockUpdates against a real loaded chunk (with water layer).
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(dryLeftPos, dryLeftBlk, nil)
		tx.SetBlock(wetLeftPos, wetLeftBlk, nil)
		tx.SetLiquid(wetLeftPos, block.Water{Still: true, Depth: 8})
		s.initChunkLoader(tx, mgl64.Vec3{0, 64, 0})
		s.chunkLoader.Load(tx, 9)
	})
	pkts.drain()

	s.ViewBlockUpdate(dryLeftPos, dryLeftBlk, 0)
	s.ViewBlockUpdate(wetLeftPos, wetLeftBlk, 0)
	// Unpaired reversion via ViewBlockUpdate.
	unpaired := block.Chest{Facing: cube.North}
	s.ViewBlockUpdate(dryLeftPos, unpaired, 0)
	s.flushPendingNow(t)

	var updates []*v777.PlayS2CBlockUpdatePacket
	for _, pk := range pkts.drain() {
		if bu, ok := pk.(*v777.PlayS2CBlockUpdatePacket); ok {
			updates = append(updates, bu)
		}
	}
	if len(updates) != 3 {
		t.Fatalf("got %d BlockUpdate packets, want 3", len(updates))
	}
	assertChestState(t, data, updates[0].BlockState, "minecraft:chest", "north", "left", "false")
	assertChestState(t, data, updates[1].BlockState, "minecraft:copper_chest", "north", "left", "true")
	assertChestState(t, data, updates[2].BlockState, "minecraft:chest", "north", "single", "false")

	// Verify batched ViewBlockUpdates uses resolveLayeredBlockStateCached.
	s.ViewBlockUpdates(&world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: dryLeftPos, Block: dryLeftBlk, Layer: 0},
			{Pos: wetLeftPos, Block: wetLeftBlk, Layer: 0},
		},
	})
	s.flushPendingNow(t)
	var batch *v777.PlayS2CSectionBlocksUpdatePacket
	for _, pk := range pkts.drain() {
		if sb, ok := pk.(*v777.PlayS2CSectionBlocksUpdatePacket); ok {
			batch = sb
		}
	}
	if batch == nil || len(batch.Blocks) != 2 {
		t.Fatalf("expected SectionBlocksUpdate with 2 entries, got %+v", batch)
	}
	gotByPos := make(map[cube.Pos]int32, 2)
	for _, e := range batch.Blocks {
		x := int((e.LocalPos >> 8) & 0xf)
		z := int((e.LocalPos >> 4) & 0xf)
		y := int(e.LocalPos&0xf) + int(batch.SectionPos.Y)*16
		gotByPos[cube.Pos{x, y, z}] = e.BlockState
	}
	assertChestState(t, data, gotByPos[dryLeftPos], "minecraft:chest", "north", "left", "false")
	assertChestState(t, data, gotByPos[wetLeftPos], "minecraft:copper_chest", "north", "left", "true")
}

type miningDirControllable struct {
	stubControllable
	faces []cube.Face
	pos   []cube.Pos
}

func (c *miningDirControllable) StartBreaking(pos cube.Pos, face cube.Face) {
	c.pos = append(c.pos, pos)
	c.faces = append(c.faces, face)
}

func TestMiningChangeDestroyDirAndSelfEchoSuppression(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		r := java.NewReader(body)
		switch id {
		case v777.PlayS2CBlockChangedAck:
			pk := new(v777.PlayS2CBlockChangedAckPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CSwingAnimation:
			pk := new(v777.PlayS2CSwingAnimationPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CBlockDestruction:
			pk := new(v777.PlayS2CBlockDestructionPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		}
		return nil
	})

	selfHandle := newFakeHandle("minecraft:player", mgl64.Vec3{0, 64, 0})
	otherHandle := newFakeHandle("minecraft:player", mgl64.Vec3{2, 64, 0})
	s.ent = selfHandle
	s.entityMu.Lock()
	s.entityRuntimeIDs[selfHandle] = selfEntityID
	s.entityRuntimeIDs[otherHandle] = 77
	s.entityMu.Unlock()

	ctrl := &miningDirControllable{stubControllable: stubControllable{handle: selfHandle}}
	otherEnt := &stubControllable{handle: otherHandle}
	pos := cube.Pos{3, 64, 3}

	// ActionChangeDestroyDir when not breaking still acks sequence without calling StartBreaking.
	if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionChangeDestroyDir,
		Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		Direction: uint8(cube.FaceEast),
		Sequence:  11,
	}, nil, ctrl); err != nil {
		t.Fatalf("handlePlayerAction(ActionChangeDestroyDir idle): %v", err)
	}
	if len(ctrl.faces) != 0 {
		t.Fatalf("expected no StartBreaking when idle, got %v", ctrl.faces)
	}

	// ActionChangeDestroyDir while breaking updates breakingFace, calls StartBreaking, and acks sequence.
	s.setBreaking(pos, cube.FaceUp)
	if err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionChangeDestroyDir,
		Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		Direction: uint8(cube.FaceSouth),
		Sequence:  12,
	}, nil, ctrl); err != nil {
		t.Fatalf("handlePlayerAction(ActionChangeDestroyDir active): %v", err)
	}
	if st := s.breaking.Load(); st == nil || st.face != cube.FaceSouth {
		t.Fatalf("breaking state = %+v, want face %v", st, cube.FaceSouth)
	}
	if len(ctrl.faces) != 1 || ctrl.faces[0] != cube.FaceSouth || ctrl.pos[0] != pos {
		t.Fatalf("StartBreaking calls = pos:%v faces:%v, want [%v] [%v]", ctrl.pos, ctrl.faces, pos, cube.FaceSouth)
	}

	// SwingArmAction suppressed for self while s.breaking=true, still sent for other entities.
	s.ViewEntityAction(ctrl, entity.SwingArmAction{})
	s.ViewEntityAction(otherEnt, entity.SwingArmAction{})

	// Crack actions suppressed for breaking player at s.breakingPos, still sent for another block.
	otherPos := cube.Pos{9, 64, 9}
	s.ViewBlockAction(pos, block.StartCrackAction{BreakTime: 100})
	s.ViewBlockAction(pos, block.ContinueCrackAction{BreakTime: 100})
	s.ViewBlockAction(pos, block.StopCrackAction{})
	s.ViewBlockAction(otherPos, block.StartCrackAction{BreakTime: 100})
	s.ViewBlockAction(otherPos, block.ContinueCrackAction{BreakTime: 100})

	// Another viewer session (not breaking pos) receives all crack packets normally.
	viewer, viewerPkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CBlockDestruction {
			return nil
		}
		pk := new(v777.PlayS2CBlockDestructionPacket)
		r := java.NewReader(body)
		pk.Decode(r)
		if r.Err() == nil {
			return pk
		}
		return nil
	})
	viewer.ViewBlockAction(pos, block.StartCrackAction{BreakTime: 100})
	viewer.ViewBlockAction(pos, block.ContinueCrackAction{BreakTime: 100})
	viewer.ViewBlockAction(pos, block.StopCrackAction{})

	s.flushPendingNow(t)
	viewer.flushPendingNow(t)

	var acks []int32
	var swings []int32
	var destroys []*v777.PlayS2CBlockDestructionPacket
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CBlockChangedAckPacket:
			acks = append(acks, p.Sequence)
		case *v777.PlayS2CSwingAnimationPacket:
			swings = append(swings, p.EntityID)
		case *v777.PlayS2CBlockDestructionPacket:
			destroys = append(destroys, p)
		}
	}
	if len(acks) != 2 || acks[0] != 11 || acks[1] != 12 {
		t.Fatalf("acks = %v, want [11 12]", acks)
	}
	if len(swings) != 1 || swings[0] != 77 {
		t.Fatalf("swings = %v, want [77] (self suppressed)", swings)
	}
	if len(destroys) != 2 {
		t.Fatalf("got %d BlockDestruction packets for breaker, want 2 (only otherPos)", len(destroys))
	}
	for _, d := range destroys {
		if d.Pos != (java.Position{X: int32(otherPos[0]), Y: int32(otherPos[1]), Z: int32(otherPos[2])}) {
			t.Fatalf("unexpected BlockDestruction pos %+v, want %v", d.Pos, otherPos)
		}
	}
	if got := len(viewerPkts.drain()); got != 3 {
		t.Fatalf("other viewer got %d BlockDestruction packets, want 3", got)
	}
}

func TestHandleUseItemArmorEmitsEquipSound(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CSound {
			return nil
		}
		pk := new(v777.PlayS2CSoundPacket)
		r := java.NewReader(body)
		pk.Decode(r)
		if r.Err() == nil {
			return pk
		}
		return nil
	})
	wantID, _, _, ok := s.table().ResolveSoundEvent("minecraft:item.armor.equip_diamond")
	if !ok {
		t.Fatal("missing minecraft:item.armor.equip_diamond sound event")
	}

	ctrl := &equipUseItemControllable{
		held: item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
		useItem: func() {
			s.emitSoundPacket(sound.EquipItem{Item: item.Chestplate{Tier: item.ArmourTierDiamond{}}}, mgl64.Vec3{0, 64, 0})
		},
	}
	if err := s.handleUseItem(&v777.PlayC2SUseItemPacket{Hand: v777.HandMain, Sequence: 5}, nil, ctrl); err != nil {
		t.Fatalf("handleUseItem err: %v", err)
	}
	s.flushPendingNow(t)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("handleUseItem armor equip emitted %d sound packets, want 1", len(got))
	}
	sp, ok := got[0].(*v777.PlayS2CSoundPacket)
	if !ok || sp.Sound.ID != wantID {
		t.Fatalf("got sound packet %+v, want ID=%d", got[0], wantID)
	}
}
