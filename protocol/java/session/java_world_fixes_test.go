package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type worldFixesControllable struct {
	stubControllable
	useOnFn      func(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3)
	punchAirCnt  int
	useOnCalls   []cube.Pos
	startBreaks  []cube.Pos
	abortBreaks  int
	destroyCalls []cube.Pos
	pickCalls    []cube.Pos
}

func (f *worldFixesControllable) UseItemOnBlock(pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) {
	f.useOnCalls = append(f.useOnCalls, pos)
	if f.useOnFn != nil {
		f.useOnFn(pos, face, clickPos)
	}
}

func (f *worldFixesControllable) PunchAir() { f.punchAirCnt++ }

func (f *worldFixesControllable) StartBreaking(pos cube.Pos, _ cube.Face) {
	f.startBreaks = append(f.startBreaks, pos)
}

func (f *worldFixesControllable) AbortBreaking() { f.abortBreaks++ }

func (f *worldFixesControllable) DestroyBlock(pos cube.Pos) {
	f.destroyCalls = append(f.destroyCalls, pos)
}

func (f *worldFixesControllable) PickBlock(pos cube.Pos) {
	f.pickCalls = append(f.pickCalls, pos)
}

func TestPistonBlockMapExtendedAndAction(t *testing.T) {
	data := javadata.Latest()
	bm := blockMapForProtocol(data, world.DefaultBlockRegistry)

	for _, sticky := range []bool{false, true} {
		wantName := "minecraft:piston"
		if sticky {
			wantName = "minecraft:sticky_piston"
		}
		for _, face := range cube.Faces() {
			for _, tc := range []struct {
				state uint8
				want  string
			}{
				{0, "false"},
				{1, "true"},
				{2, "true"},
				{3, "false"},
			} {
				p := block.Piston{Facing: face, Sticky: sticky, State: tc.state}
				sid := bm.mapBlock(p)
				name, props, ok := data.BlockStateByID(sid)
				if !ok {
					t.Fatalf("mapBlock(%+v) returned invalid sid %d", p, sid)
				}
				if name != wantName || props["facing"] != face.String() || props["extended"] != tc.want {
					t.Fatalf("mapBlock(%+v) = %s %v, want %s facing=%s extended=%s",
						p, name, props, wantName, face.String(), tc.want)
				}
			}
		}
	}

	// Verify chunk override also maps extended pistons.
	extPiston := block.Piston{Facing: cube.FaceEast, Sticky: true, State: 2}
	ov := collectBlockStateOverrides(data, map[cube.Pos]world.Block{{1, 64, 2}: extPiston})
	if got := ov[cube.Pos{1, 64, 2}]; got != bm.mapBlock(extPiston) {
		t.Fatalf("collectBlockStateOverrides extended piston = %d, want %d", got, bm.mapBlock(extPiston))
	}

	// Verify PistonAction emits PlayS2CBlockEventPacket for extend/retract, regular/sticky, all 6 faces.
	s, _ := newCapturingSession(t)
	s.BeginBatch()
	defer s.EndBatch()
	drainHeld := func() []v777.Packet {
		s.packetsMu.Lock()
		defer s.packetsMu.Unlock()
		out := append([]v777.Packet(nil), s.heldPackets...)
		s.heldPackets = s.heldPackets[:0]
		return out
	}
	pos := cube.Pos{10, 64, 20}
	for _, sticky := range []bool{false, true} {
		blockName := "minecraft:piston"
		if sticky {
			blockName = "minecraft:sticky_piston"
		}
		wantBlockID, _, _, ok := data.ResolveBlock(blockName)
		if !ok {
			t.Fatalf("missing block %s", blockName)
		}
		for _, extending := range []bool{true, false} {
			wantB0 := uint8(1)
			if extending {
				wantB0 = 0
			}
			for _, face := range cube.Faces() {
				s.ViewBlockAction(pos, block.PistonAction{
					Facing:    face,
					Sticky:    sticky,
					Extending: extending,
					Finished:  false,
				})
				pkts := drainHeld()
				var ev *v777.PlayS2CBlockEventPacket
				for _, pk := range pkts {
					if p, ok := pk.(*v777.PlayS2CBlockEventPacket); ok {
						ev = p
					}
				}
				if ev == nil {
					t.Fatalf("no BlockEvent emitted for sticky=%v ext=%v face=%v", sticky, extending, face)
				}
				if ev.B0 != wantB0 || ev.B1 != javaFaceOrdinal(face) || ev.BlockID != wantBlockID {
					t.Fatalf("BlockEvent = %+v, want B0=%d B1=%d BlockID=%d", ev, wantB0, javaFaceOrdinal(face), wantBlockID)
				}
				if ev.Pos != (java.Position{X: 10, Y: 64, Z: 20}) {
					t.Fatalf("BlockEvent pos = %+v, want {10 64 20}", ev.Pos)
				}

				// While animating, PistonHead (extending) or Air (retracting) at headPos must be deferred.
				headPos := pos.Side(face)
				var headBlock world.Block = block.Air{}
				if extending {
					headBlock = block.PistonHead{Facing: face, Sticky: sticky}
				}
				s.ViewBlockUpdate(headPos, headBlock, 0)
				if drained := drainHeld(); len(drained) != 0 {
					t.Fatalf("expected head update to be deferred while animating, got %v", drained)
				}
				s.blockUpdatesMu.Lock()
				_, queued := s.blockUpdates[headPos]
				s.blockUpdatesMu.Unlock()
				if queued {
					t.Fatalf("expected head update not to be queued in blockUpdates while animating")
				}

				// Finished flushes the deferred head update.
				s.ViewBlockAction(pos, block.PistonAction{
					Facing:    face,
					Sticky:    sticky,
					Extending: extending,
					Finished:  true,
				})
				flushed := drainHeld()
				foundHead := false
				for _, pk := range flushed {
					if bu, ok := pk.(*v777.PlayS2CBlockUpdatePacket); ok &&
						bu.Pos == (java.Position{X: int32(headPos[0]), Y: int32(headPos[1]), Z: int32(headPos[2])}) {
						foundHead = true
					}
				}
				if !foundHead {
					t.Fatalf("expected finished PistonAction to flush deferred head update for %v, got %v", headPos, flushed)
				}
			}
		}
	}

	// Verify MovingBlock belonging to an animating piston is suppressed by ViewBlockUpdates,
	// while the final moved block is delivered normally after PistonAction{Finished: true}.
	pistonPos := cube.Pos{12, 64, 22}
	pushedPos := cube.Pos{14, 64, 22}
	s.ViewBlockAction(pistonPos, block.PistonAction{
		Facing:    cube.FaceEast,
		Sticky:    true,
		Extending: true,
		Finished:  false,
	})
	_ = drainHeld()
	s.ViewBlockUpdates(&world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: pushedPos, Block: block.MovingBlock{Moving: block.Stone{}, PistonPos: pistonPos, Expanding: true}, Layer: 0},
		},
	})
	if pkts := drainHeld(); len(pkts) != 0 {
		t.Fatalf("expected ViewBlockUpdates to suppress MovingBlock for animating piston, got %v", pkts)
	}
	s.ViewBlockAction(pistonPos, block.PistonAction{
		Facing:    cube.FaceEast,
		Sticky:    true,
		Extending: true,
		Finished:  true,
	})
	_ = drainHeld()
	s.ViewBlockUpdates(&world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: pushedPos, Block: block.Stone{}, Layer: 0},
		},
	})
	stoneSID := bm.mapBlock(block.Stone{})
	foundStone := false
	for _, pk := range drainHeld() {
		if bu, ok := pk.(*v777.PlayS2CBlockUpdatePacket); ok &&
			bu.Pos == (java.Position{X: int32(pushedPos[0]), Y: int32(pushedPos[1]), Z: int32(pushedPos[2])}) &&
			bu.BlockState == stoneSID {
			foundStone = true
		}
	}
	if !foundStone {
		t.Fatalf("expected final moved Stone update at %v after finished PistonAction", pushedPos)
	}

	// Also verify MovingBlock at headPos during sticky retract is suppressed without dropping the final block.
	retractHeadPos := pistonPos.Side(cube.FaceEast)
	s.ViewBlockAction(pistonPos, block.PistonAction{
		Facing:    cube.FaceEast,
		Sticky:    true,
		Extending: false,
		Finished:  false,
	})
	_ = drainHeld()
	s.ViewBlockUpdates(&world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: retractHeadPos, Block: block.MovingBlock{Moving: block.Stone{}, PistonPos: pistonPos, Expanding: false}, Layer: 0},
		},
	})
	if pkts := drainHeld(); len(pkts) != 0 {
		t.Fatalf("expected ViewBlockUpdates to suppress MovingBlock at headPos during sticky retract, got %v", pkts)
	}
	s.ViewBlockAction(pistonPos, block.PistonAction{
		Facing:    cube.FaceEast,
		Sticky:    true,
		Extending: false,
		Finished:  true,
	})
	_ = drainHeld()
	s.ViewBlockUpdates(&world.BlockUpdates{
		Updates: []world.BlockUpdate{
			{Pos: retractHeadPos, Block: block.Stone{}, Layer: 0},
		},
	})
	foundRetractedStone := false
	for _, pk := range drainHeld() {
		if bu, ok := pk.(*v777.PlayS2CBlockUpdatePacket); ok &&
			bu.Pos == (java.Position{X: int32(retractHeadPos[0]), Y: int32(retractHeadPos[1]), Z: int32(retractHeadPos[2])}) &&
			bu.BlockState == stoneSID {
			foundRetractedStone = true
		}
	}
	if !foundRetractedStone {
		t.Fatalf("expected final retracted Stone update at %v after finished PistonAction", retractHeadPos)
	}

	// Verify MovingBlock NBT translation.
	got := translateBlockEntityNBT("minecraft:piston", map[string]any{
		"id":        "MovingBlock",
		"expanding": uint8(1),
		"facing":    int32(3),
		"progress":  float32(0.5),
		"movingBlock": map[string]any{
			"name":   "minecraft:frame",
			"states": map[string]any{"facing_direction": int32(2)},
		},
	})
	if got["extending"] != uint8(1) || got["facing"] != int32(3) || got["progress"] != float32(0.5) {
		t.Fatalf("unexpected MovingBlock NBT: %#v", got)
	}
	bs, ok := got["blockState"].(map[string]any)
	if !ok || bs["Name"] != "minecraft:item_frame" {
		t.Fatalf("unexpected MovingBlock blockState: %#v", got["blockState"])
	}
}

type stubSoundBlock struct {
	block.Stone
	id string
}

func (b stubSoundBlock) EncodeBlock() (string, map[string]any) { return b.id, nil }

func TestBlockPlaceSoundsAndSelfEchoSuppression(t *testing.T) {
	data := javadata.Latest()
	cases := []struct {
		name string
		blk  world.Block
		want string
	}{
		{"stone", block.Stone{}, "minecraft:block.stone.place"},
		{"wood", block.Planks{}, "minecraft:block.wood.place"},
		{"cherry_planks", stubSoundBlock{id: "minecraft:cherry_planks"}, "minecraft:block.cherry_wood.place"},
		{"shelf", block.Shelf{}, "minecraft:block.wood.place"},
		{"grass", block.Grass{}, "minecraft:block.grass.place"},
		{"leaf_litter", stubSoundBlock{id: "minecraft:leaf_litter"}, "minecraft:block.grass.place"},
		{"glass", block.Glass{}, "minecraft:block.glass.place"},
		{"wool", block.Wool{}, "minecraft:block.wool.place"},
		{"honey", stubSoundBlock{id: "minecraft:honey_block"}, "minecraft:block.honey_block.place"},
		{"slime", block.Slime{}, "minecraft:block.slime_block.place"},
		{"snow", block.Snow{}, "minecraft:block.snow.place"},
		{"deepslate", block.Deepslate{}, "minecraft:block.deepslate.place"},
		{"tuff", block.Tuff{}, "minecraft:block.tuff.place"},
		{"basalt", block.Basalt{}, "minecraft:block.basalt.place"},
		{"netherrack", block.Netherrack{}, "minecraft:block.netherrack.place"},
		{"soul_sand", block.SoulSand{}, "minecraft:block.soul_sand.place"},
		{"soul_soil", block.SoulSoil{}, "minecraft:block.soul_soil.place"},
		{"bone_block", stubSoundBlock{id: "minecraft:bone_block"}, "minecraft:block.bone_block.place"},
		{"amethyst", block.Amethyst{}, "minecraft:block.amethyst_block.place"},
		{"mud", block.Mud{}, "minecraft:block.mud.place"},
		{"bamboo", block.Bamboo{}, "minecraft:block.bamboo.place"},
		{"copper", block.Copper{}, "minecraft:block.copper.place"},
		{"netherite", block.Netherite{}, "minecraft:block.netherite_block.place"},
		{"iron", block.Iron{}, "minecraft:block.metal.place"},
		{"moss", block.MossBlock{}, "minecraft:block.moss.place"},
		{"sculk", block.Sculk{}, "minecraft:block.sculk.place"},
		{"froglight", stubSoundBlock{id: "minecraft:ochre_froglight"}, "minecraft:block.froglight.place"},
		{"decorated_pot", block.DecoratedPot{}, "minecraft:block.decorated_pot.place"},
		{"coral", stubSoundBlock{id: "minecraft:tube_coral_block"}, "minecraft:block.coral_block.place"},
		{"chain", stubSoundBlock{id: "minecraft:iron_chain"}, "minecraft:block.chain.place"},
	}
	for _, tc := range cases {
		got, src := mapTypedBlockSoundName(sound.BlockPlace{Block: tc.blk})
		if src != v777.SoundSourceBlocks {
			t.Fatalf("%s: source = %d, want %d", tc.name, src, v777.SoundSourceBlocks)
		}
		if got != tc.want {
			t.Fatalf("%s: place sound = %q, want %q", tc.name, got, tc.want)
		}
		if _, _, _, ok := data.ResolveSoundEvent(got); !ok {
			t.Errorf("%s: sound event %q not found in v777 registry", tc.name, got)
		}
	}

	// Verify self-echo suppression during handleUseItemOn.
	s, cap := newCapturingSession(t)
	ctrl := &worldFixesControllable{}
	ctrl.useOnFn = func(pos cube.Pos, _ cube.Face, _ mgl64.Vec3) {
		s.ViewSound(pos.Vec3Centre(), sound.BlockPlace{Block: block.Planks{}})
		s.ViewSound(pos.Vec3Centre(), sound.ChestOpen{})
	}
	err := s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandMain,
		Hit: v777.BlockHitResult{
			Pos:       java.Position{X: 1, Y: 64, Z: 2},
			Direction: int32(cube.FaceUp),
			CursorX:   0.5,
			CursorY:   0.5,
			CursorZ:   0.5,
		},
	}, nil, ctrl)
	if err != nil {
		t.Fatalf("handleUseItemOn err: %v", err)
	}
	// Only ChestOpen should be emitted; BlockPlace must be suppressed.
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CSoundPacket)
		return ok
	}, 1)
	pkts := cap.drain()
	chestOpenID, _, _, _ := data.ResolveSoundEvent("minecraft:block.chest.open")
	for _, pk := range pkts {
		if sp, ok := pk.(*v777.PlayS2CSoundPacket); ok {
			if sp.Sound.ID != chestOpenID {
				t.Fatalf("expected only ChestOpen sound, got %+v", sp.Sound)
			}
		}
	}

	// After handleUseItemOn returns, BlockPlace must NOT be suppressed.
	s.ViewSound(mgl64.Vec3{1, 64, 2}, sound.BlockPlace{Block: block.Planks{}})
	woodPlaceID, _, _, _ := data.ResolveSoundEvent("minecraft:block.wood.place")
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		sp, ok := pk.(*v777.PlayS2CSoundPacket)
		return ok && sp.Sound.ID == woodPlaceID
	}, 1)
}

func TestShelfBlockEntityNBTTranslation(t *testing.T) {
	data := javadata.Latest()
	shelf := block.Shelf{
		Facing: cube.South,
		Items: [3]item.Stack{
			item.NewStack(item.Diamond{}, 3),
			{},
			item.NewStack(block.ItemFrame{}, 2),
		},
	}
	info, ok := toJavaBlockEntityInfo(data, cube.Pos{4, 65, 6}, shelf)
	if !ok {
		t.Fatalf("toJavaBlockEntityInfo failed for block.Shelf")
	}
	wantTypeID, _, _, ok := data.ResolveBlockEntityType("minecraft:shelf")
	if !ok || info.TypeID != wantTypeID {
		t.Fatalf("shelf TypeID = %d, want %d", info.TypeID, wantTypeID)
	}
	tag, ok := info.Tag.(map[string]any)
	if !ok {
		t.Fatalf("shelf tag type = %T, want map[string]any", info.Tag)
	}
	items, ok := tag["Items"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("shelf Items = %#v, want []map[string]any with 2 entries", tag["Items"])
	}
	first := items[0]
	if first["Slot"] != byte(0) || first["id"] != "minecraft:diamond" || first["count"] != int32(3) {
		t.Fatalf("shelf item[0] = %#v, want Slot=0 id=minecraft:diamond count=3", first)
	}
	second := items[1]
	if second["Slot"] != byte(2) || second["id"] != "minecraft:item_frame" || second["count"] != int32(2) {
		t.Fatalf("shelf item[1] = %#v, want Slot=2 id=minecraft:item_frame count=2", second)
	}

	// Emptying a shelf must still emit an empty Items list to clear the client display.
	emptyInfo, ok := toJavaBlockEntityInfo(data, cube.Pos{4, 65, 6}, block.Shelf{Facing: cube.South})
	if !ok {
		t.Fatalf("toJavaBlockEntityInfo failed for empty block.Shelf")
	}
	emptyTag, ok := emptyInfo.Tag.(map[string]any)
	if !ok {
		t.Fatalf("empty shelf tag = %#v, want map[string]any with empty Items", emptyInfo.Tag)
	}
	emptyItems, ok := emptyTag["Items"].([]map[string]any)
	if !ok || len(emptyItems) != 0 {
		t.Fatalf("empty shelf Items = %#v, want empty []map[string]any", emptyTag["Items"])
	}

	// Wire round-trip both populated and empty shelf BlockEntityData packets.
	for _, tc := range []struct {
		name      string
		info      v777.BlockEntityInfo
		wantCount int
	}{
		{"populated", info, 2},
		{"empty", emptyInfo, 0},
	} {
		orig := &v777.PlayS2CBlockEntityDataPacket{
			Pos:    java.Position{X: 4, Y: 65, Z: 6},
			TypeID: tc.info.TypeID,
			Tag:    tc.info.Tag,
		}
		w := java.NewWriter()
		orig.Encode(w)
		if err := w.Err(); err != nil {
			t.Fatalf("%s shelf encode error: %v", tc.name, err)
		}
		var dec v777.PlayS2CBlockEntityDataPacket
		r := java.NewReader(w.B)
		dec.Decode(r)
		if err := r.Err(); err != nil {
			t.Fatalf("%s shelf decode error: %v", tc.name, err)
		}
		if dec.Pos != orig.Pos || dec.TypeID != orig.TypeID {
			t.Fatalf("%s shelf header mismatch: got pos=%+v type=%d, want pos=%+v type=%d",
				tc.name, dec.Pos, dec.TypeID, orig.Pos, orig.TypeID)
		}
		decTag, ok := dec.Tag.(map[string]any)
		if !ok {
			t.Fatalf("%s shelf decoded tag type = %T, want map[string]any", tc.name, dec.Tag)
		}
		decItems, ok := decTag["Items"].([]any)
		if !ok || len(decItems) != tc.wantCount {
			t.Fatalf("%s shelf decoded Items = %#v, want %d items", tc.name, decTag["Items"], tc.wantCount)
		}
	}
}

func TestVirtualItemFrameLifecycleAndHandlers(t *testing.T) {
	data := javadata.Latest()
	s, cap := newCapturingSession(t)
	pos := cube.Pos{5, 64, 7}

	// Facing North = from frame to supporting wall; outward = South (Java ordinal 3).
	frame := block.ItemFrame{
		Facing:    cube.FaceNorth,
		Item:      item.NewStack(item.Diamond{}, 1),
		Rotations: 2,
	}
	s.ViewBlockUpdate(pos, frame, 0)
	var addPk *v777.PlayS2CAddEntityPacket
	var metaPk *v777.PlayS2CSetEntityDataPacket
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		switch p := pk.(type) {
		case *v777.PlayS2CAddEntityPacket:
			addPk = p
		case *v777.PlayS2CSetEntityDataPacket:
			metaPk = p
		}
		return addPk != nil && metaPk != nil
	}, 2)
	cap.drain()

	wantFrameTypeID, _, _, _ := data.ResolveEntityType("minecraft:item_frame")
	if addPk.TypeID != wantFrameTypeID {
		t.Fatalf("item frame TypeID = %d, want %d", addPk.TypeID, wantFrameTypeID)
	}
	if addPk.Data != int32(javaFaceOrdinal(cube.FaceSouth)) {
		t.Fatalf("item frame outward Data = %d, want %d (South)", addPk.Data, javaFaceOrdinal(cube.FaceSouth))
	}
	if addPk.Pos != (v777.Vec3{X: 5, Y: 64, Z: 7}) {
		t.Fatalf("item frame Pos = %+v, want {5 64 7}", addPk.Pos)
	}
	frameID := addPk.EntityID
	if dirEntry, ok := findMetaEntry(metaPk.Items, 8); !ok || dirEntry.Serializer != v777.SerDirection || dirEntry.Value != int32(3) {
		t.Fatalf("item frame DATA_DIRECTION = %+v (ok=%v), want dir 3", dirEntry, ok)
	}
	wantDiamondID, _ := data.ItemID("minecraft:diamond")
	if itemEntry, ok := findMetaEntry(metaPk.Items, 9); !ok || itemEntry.Serializer != v777.SerItemStack || itemEntry.Value.(v777.ItemStack).ItemID != wantDiamondID {
		t.Fatalf("item frame DATA_ITEM = %+v (ok=%v), want diamond(%d)", itemEntry, ok, wantDiamondID)
	}
	if rotEntry, ok := findMetaEntry(metaPk.Items, 10); !ok || rotEntry.Serializer != v777.SerInt || rotEntry.Value != int32(2) {
		t.Fatalf("item frame DATA_ROTATION = %+v (ok=%v), want 2", rotEntry, ok)
	}

	// Update rotation without despawning.
	frame.Rotations = 5
	s.ViewBlockUpdate(pos, frame, 0)
	metaPk = nil
	respawned := false
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		if _, ok := pk.(*v777.PlayS2CAddEntityPacket); ok {
			respawned = true
		}
		if p, ok := pk.(*v777.PlayS2CSetEntityDataPacket); ok && p.EntityID == frameID {
			metaPk = p
			return true
		}
		return false
	}, 1)
	cap.drain()
	if respawned {
		t.Fatalf("item frame should not respawn on rotation change")
	}
	if rotEntry, ok := findMetaEntry(metaPk.Items, 10); !ok || rotEntry.Value != int32(5) {
		t.Fatalf("updated DATA_ROTATION = %+v, want 5", rotEntry)
	}

	// Interact, Attack (with item -> StartBreaking+AbortBreaking, empty -> DestroyBlock), Pick.
	w := world.Config{}.New()
	t.Cleanup(func() { _ = w.Close() })
	ctrl := &worldFixesControllable{}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, frame, nil)
		if err := s.handleInteract(&v777.PlayC2SInteractPacket{EntityID: frameID, Hand: v777.HandMain}, tx, ctrl); err != nil {
			t.Fatalf("handleInteract err: %v", err)
		}
		if err := s.handleAttack(&v777.PlayC2SAttackPacket{EntityID: frameID}, tx, ctrl); err != nil {
			t.Fatalf("handleAttack (with item) err: %v", err)
		}
		tx.SetBlock(pos, block.ItemFrame{Facing: cube.FaceNorth}, nil)
		if err := s.handleAttack(&v777.PlayC2SAttackPacket{EntityID: frameID}, tx, ctrl); err != nil {
			t.Fatalf("handleAttack (empty) err: %v", err)
		}
		if err := s.handlePickItemFromEntity(&v777.PlayC2SPickItemFromEntityPacket{EntityID: frameID}, tx, ctrl); err != nil {
			t.Fatalf("handlePickItemFromEntity err: %v", err)
		}
	})
	if len(ctrl.useOnCalls) != 1 || ctrl.useOnCalls[0] != pos {
		t.Fatalf("interact useOnCalls = %v, want [%v]", ctrl.useOnCalls, pos)
	}
	if len(ctrl.startBreaks) != 1 || ctrl.startBreaks[0] != pos || ctrl.abortBreaks != 1 {
		t.Fatalf("attack with item: startBreaks=%v abortBreaks=%d, want [%v], 1", ctrl.startBreaks, ctrl.abortBreaks, pos)
	}
	if len(ctrl.destroyCalls) != 1 || ctrl.destroyCalls[0] != pos {
		t.Fatalf("attack empty: destroyCalls=%v, want [%v]", ctrl.destroyCalls, pos)
	}
	if len(ctrl.pickCalls) != 1 || ctrl.pickCalls[0] != pos {
		t.Fatalf("pickCalls = %v, want [%v]", ctrl.pickCalls, pos)
	}

	// Changing to glowing frame despawns old ID and spawns glow_item_frame.
	glowFrame := block.ItemFrame{Facing: cube.FaceNorth, Glowing: true}
	s.ViewBlockUpdate(pos, glowFrame, 0)
	var remPk *v777.PlayS2CRemoveEntitiesPacket
	addPk = nil
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		switch p := pk.(type) {
		case *v777.PlayS2CRemoveEntitiesPacket:
			remPk = p
		case *v777.PlayS2CAddEntityPacket:
			addPk = p
		}
		return remPk != nil && addPk != nil
	}, 2)
	cap.drain()
	wantGlowTypeID, _, _, _ := data.ResolveEntityType("minecraft:glow_item_frame")
	if addPk.TypeID != wantGlowTypeID {
		t.Fatalf("glow item frame TypeID = %d, want %d", addPk.TypeID, wantGlowTypeID)
	}
	glowID := addPk.EntityID

	// Removing on chunk unload emits RemoveEntities.
	s.removeVirtualItemFramesInChunk(itemFrameChunkPos(pos))
	remPk = nil
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		if p, ok := pk.(*v777.PlayS2CRemoveEntitiesPacket); ok {
			remPk = p
			return true
		}
		return false
	}, 1)
	if len(remPk.EntityIDs) != 1 || remPk.EntityIDs[0] != glowID {
		t.Fatalf("chunk unload RemoveEntities = %v, want [%d]", remPk.EntityIDs, glowID)
	}
}

func TestActionStabTriggersPunchAir(t *testing.T) {
	s, _ := newCapturingSession(t)
	ctrl := &worldFixesControllable{}
	err := s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionStab}, nil, ctrl)
	if err != nil {
		t.Fatalf("handlePlayerAction(ActionStab) err: %v", err)
	}
	if ctrl.punchAirCnt != 1 {
		t.Fatalf("PunchAir count = %d, want 1", ctrl.punchAirCnt)
	}
}

func TestSendEntityMovementGroundAndYHeadRot(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.BeginBatch()
	defer s.EndBatch()
	drainHeld := func() []v777.Packet {
		s.packetsMu.Lock()
		defer s.packetsMu.Unlock()
		out := append([]v777.Packet(nil), s.heldPackets...)
		s.heldPackets = s.heldPackets[:0]
		return out
	}
	const id int32 = 42
	pos := mgl64.Vec3{10, 64, 10}
	rot := cube.Rotation{90, 15}

	// First authoritative sync must carry YHeadRot (encoded on v778+ / 26.4+).
	s.sendEntityMovement(id, pos, rot, 120, true, false)
	var syncPk *v777.PlayS2CEntityPositionSyncPacket
	for _, pk := range drainHeld() {
		if p, ok := pk.(*v777.PlayS2CEntityPositionSyncPacket); ok {
			syncPk = p
		}
	}
	if syncPk == nil {
		t.Fatalf("expected PlayS2CEntityPositionSyncPacket")
	}
	if syncPk.YHeadRot != 120 {
		t.Fatalf("EntityPositionSync.YHeadRot = %v, want 120", syncPk.YHeadRot)
	}

	// Sub-LSB rotation jitter that packs to identical wire byte must be dropped.
	jitterRot := cube.Rotation{90.1, 15.05}
	if java.PackAngle(float32(jitterRot.Yaw())) != java.PackAngle(float32(rot.Yaw())) ||
		java.PackAngle(float32(jitterRot.Pitch())) != java.PackAngle(float32(rot.Pitch())) {
		t.Fatalf("test assumption failed: jitter rot packed differently")
	}
	s.sendEntityMovement(id, pos, jitterRot, 120.1, true, false)
	if pkts := drainHeld(); len(pkts) != 0 {
		t.Fatalf("expected sub-LSB rotation jitter to be ignored, got %v", pkts)
	}

	// onGround-only change must NOT be dropped.
	s.sendEntityMovement(id, pos, rot, 120, false, false)
	var rotPk *v777.PlayS2CMoveEntityRotPacket
	for _, pk := range drainHeld() {
		if p, ok := pk.(*v777.PlayS2CMoveEntityRotPacket); ok {
			rotPk = p
		}
	}
	if rotPk == nil {
		t.Fatalf("expected MoveEntityRot packet on onGround-only transition")
	}
	if rotPk.OnGround {
		t.Fatalf("expected MoveEntityRot.OnGround = false")
	}
}
