package session

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type opLevelControllable struct {
	dimSwitchControllable
	level         cmd.Level
	gameMode      world.GameMode
	startCalls    []cube.Pos
	destroyCalls  []cube.Pos
	startFaceLast cube.Face
}

func (c *opLevelControllable) PermissionLevel() cmd.Level { return c.level }
func (c *opLevelControllable) Food() int                  { return 20 }
func (c *opLevelControllable) GameMode() world.GameMode {
	if c.gameMode != nil {
		return c.gameMode
	}
	return world.GameModeSurvival
}
func (c *opLevelControllable) StartBreaking(pos cube.Pos, face cube.Face) {
	c.startCalls = append(c.startCalls, pos)
	c.startFaceLast = face
}
func (c *opLevelControllable) DestroyBlock(pos cube.Pos) {
	c.destroyCalls = append(c.destroyCalls, pos)
}

func decodePermAndAttrPackets(id int32, body []byte) v777.Packet {
	switch id {
	case v777.PlayS2CEntityEvent:
		pk := new(v777.PlayS2CEntityEventPacket)
		pk.Decode(java.NewReader(body))
		return pk
	case v777.PlayS2CUpdateAttributes:
		pk := new(v777.PlayS2CUpdateAttributesPacket)
		pk.Decode(java.NewReader(body))
		return pk
	case v777.PlayS2CRespawn:
		pk := new(v777.PlayS2CRespawnPacket)
		pk.Decode(java.NewReader(body))
		return pk
	default:
		return nil
	}
}

func findAttrValue(pkts []v777.Packet, attrID int32) (float64, bool) {
	for _, pk := range pkts {
		up, ok := pk.(*v777.PlayS2CUpdateAttributesPacket)
		if !ok || up.EntityID != selfEntityID {
			continue
		}
		for _, a := range up.Attributes {
			if a.AttributeID == attrID {
				return a.Base, true
			}
		}
	}
	return 0, false
}

func hasPermEvent(pkts []v777.Packet, wantEvent int8) bool {
	for _, pk := range pkts {
		ev, ok := pk.(*v777.PlayS2CEntityEventPacket)
		if ok && ev.EntityID == selfEntityID && ev.EventID == wantEvent {
			return true
		}
	}
	return false
}

func TestSwitchWorldDimensionAndRespawnSendPermissionsAndArmor(t *testing.T) {
	armorID, ok := javadata.Latest().RegistryID("minecraft:attribute", "minecraft:armor")
	if !ok {
		t.Fatal("missing minecraft:armor attribute ID")
	}

	t.Run("switchWorldDimension", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })

		s, pkts := newRawPacketSession(t, decodePermAndAttrPackets)
		s.armour = inventory.NewArmour(nil)
		s.armour.Set(item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1), item.Stack{}, item.Stack{}, item.Stack{})

		<-w.Exec(func(tx *world.Tx) {
			p := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
			s.ent = p.H()
			s.initChunkLoader(tx, mgl64.Vec3{0, 64, 0})
			c := &opLevelControllable{
				dimSwitchControllable: dimSwitchControllable{stubControllable: stubControllable{handle: p.H()}},
				level:                 cmd.LevelOwner,
			}
			s.switchWorldDimension(tx, w, c)
		})

		got := pkts.drain()
		if !hasPermEvent(got, 28) {
			t.Fatalf("switchWorldDimension missing PlayS2CEntityEvent(28) in %+v", got)
		}
		if v, ok := findAttrValue(got, armorID); !ok || v != 3 {
			t.Fatalf("switchWorldDimension minecraft:armor = (%v, %v), want (3, true)", v, ok)
		}
	})

	t.Run("resyncPlayerAfterRespawn", func(t *testing.T) {
		s, pkts := newRawPacketSession(t, decodePermAndAttrPackets)
		s.armour = inventory.NewArmour(nil)
		s.armour.Set(item.Stack{}, item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1), item.Stack{}, item.Stack{})
		c := &opLevelControllable{level: cmd.LevelOwner}

		s.resyncPlayerAfterRespawn(mgl64.Vec3{0, 64, 0}, c)
		got := pkts.drain()
		if !hasPermEvent(got, 28) {
			t.Fatalf("resyncPlayerAfterRespawn missing PlayS2CEntityEvent(28) in %+v", got)
		}
		if v, ok := findAttrValue(got, armorID); !ok || v != 8 {
			t.Fatalf("resyncPlayerAfterRespawn minecraft:armor = (%v, %v), want (8, true)", v, ok)
		}
	})
}

func TestSpawnClearsCommandsDirty(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })

	s, _ := newRawPacketSession(t, decodePermAndAttrPackets)
	c := &opLevelControllable{level: cmd.LevelOwner}
	<-w.Exec(func(tx *world.Tx) {
		s.Spawn(c, tx)
	})
	if s.commandsDirty.Load() {
		t.Fatal("Spawn left commandsDirty=true after initial sendCommands")
	}
}

type testItemEnum string

func (testItemEnum) Type() string                { return "Item" }
func (testItemEnum) Options(cmd.Source) []string { return []string{"diamond", "stone"} }

type testBlockEnum string

func (testBlockEnum) Type() string                { return "Block" }
func (testBlockEnum) Options(cmd.Source) []string { return []string{"stone", "dirt"} }

type testSetblockModeEnum string

func (testSetblockModeEnum) Type() string                { return "SetblockMode" }
func (testSetblockModeEnum) Options(cmd.Source) []string { return []string{"replace", "destroy", "keep"} }

type testFillModeEnum string

func (testFillModeEnum) Type() string                { return "FillMode" }
func (testFillModeEnum) Options(cmd.Source) []string { return []string{"replace", "destroy", "hollow", "keep", "outline"} }

type testSetblockCmd struct {
	Pos   mgl64.Vec3
	Block testBlockEnum
	Mode  testSetblockModeEnum
}

func (testSetblockCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type testFillCmd struct {
	From  mgl64.Vec3
	To    mgl64.Vec3
	Block testBlockEnum
	Mode  testFillModeEnum
}

func (testFillCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

func TestCommandArgumentPropsItemAndBlockAcrossProtocols(t *testing.T) {
	for _, proto := range []int32{775, 776, 777, 778, 779} {
		tbl, ok := javadata.ForProtocol(proto)
		if !ok {
			t.Fatalf("missing javadata table for protocol %d", proto)
		}
		wantItem, ok := tbl.RegistryID("minecraft:command_argument_type", "minecraft:item_stack")
		if !ok {
			t.Fatalf("proto %d missing minecraft:item_stack parser", proto)
		}
		wantBlock, ok := tbl.RegistryID("minecraft:command_argument_type", "minecraft:block_state")
		if !ok {
			t.Fatalf("proto %d missing minecraft:block_state parser", proto)
		}

		itemProps, itemAsk := commandArgumentProps(tbl, testItemEnum(""))
		if itemProps.ParserID != wantItem || itemAsk {
			t.Errorf("proto %d Item enum = (parser=%d ask=%v), want (parser=%d ask=false)",
				proto, itemProps.ParserID, itemAsk, wantItem)
		}
		blockProps, blockAsk := commandArgumentProps(tbl, testBlockEnum(""))
		if blockProps.ParserID != wantBlock || blockAsk {
			t.Errorf("proto %d Block enum = (parser=%d ask=%v), want (parser=%d ask=false)",
				proto, blockProps.ParserID, blockAsk, wantBlock)
		}
	}
}

func TestCompleteCommandArgAfterVec3(t *testing.T) {
	s := newTestSession(t)
	c := &opLevelControllable{level: cmd.LevelOwner}

	// Inside Vec3 (token indices 0, 1, 2): no enum suggestions.
	sbCmd := cmd.New("setblock", "test", nil, testSetblockCmd{})
	for i := range 3 {
		if got := s.completeCommandArg(sbCmd, c, []string{"1", "64", "1"}, i, ""); len(got) != 0 {
			t.Errorf("setblock argIdx=%d got %v, want empty", i, got)
		}
	}
	// Right after Vec3 -> Block enum.
	gotBlocks := s.completeCommandArg(sbCmd, c, []string{"1", "64", "1"}, 3, "")
	if !slices.Equal(gotBlocks, []string{"dirt", "stone"}) {
		t.Fatalf("setblock block suggestions = %v, want [dirt stone]", gotBlocks)
	}
	// After Vec3 + Block -> Mode enum.
	gotModes := s.completeCommandArg(sbCmd, c, []string{"1", "64", "1", "stone"}, 4, "")
	if !slices.Equal(gotModes, []string{"destroy", "keep", "replace"}) {
		t.Fatalf("setblock mode suggestions = %v, want [destroy keep replace]", gotModes)
	}

	// /fill 1 64 1 2 64 2 stone <mode>
	fillCmd := cmd.New("fill", "test", nil, testFillCmd{})
	gotFillModes := s.completeCommandArg(fillCmd, c, []string{"1", "64", "1", "2", "64", "2", "stone"}, 7, "")
	wantFillModes := []string{"destroy", "hollow", "keep", "outline", "replace"}
	if !slices.Equal(gotFillModes, wantFillModes) {
		t.Fatalf("fill mode suggestions = %v, want %v", gotFillModes, wantFillModes)
	}
}

type mockGhast struct {
	world.Entity
	charging bool
}

func (m *mockGhast) Charging() bool { return m.charging }

type mockBlaze struct {
	world.Entity
	burning bool
}

func (m *mockBlaze) Burning() bool { return m.burning }

func TestGhastChargingAndBlazeBurningMetadata(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newTestSession(t)
	data := javadata.Latest()

	<-w.Exec(func(tx *world.Tx) {
		gh := tx.AddEntity(entity.NewGhast(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
		entries := appendMobMetadata(data, nil, nil, &mockGhast{Entity: gh, charging: false})
		if e, ok := findMetaEntry(entries, 16); !ok || e.Serializer != v777.SerBoolean || e.Value != false {
			t.Fatalf("ghast charging=false entry 16 = (%+v, %v), want SerBoolean false", e, ok)
		}
		entries = appendMobMetadata(data, nil, nil, &mockGhast{Entity: gh, charging: true})
		if e, ok := findMetaEntry(entries, 16); !ok || e.Serializer != v777.SerBoolean || e.Value != true {
			t.Fatalf("ghast charging=true entry 16 = (%+v, %v), want SerBoolean true", e, ok)
		}

		bl := tx.AddEntity(entity.NewBlaze(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}}))
		entries = appendMobMetadata(data, nil, nil, &mockBlaze{Entity: bl, burning: false})
		if e, ok := findMetaEntry(entries, 16); !ok || e.Serializer != v777.SerByte || e.Value != byte(0x00) {
			t.Fatalf("blaze burning=false entry 16 = (%+v, %v), want SerByte 0x00", e, ok)
		}
		entries = appendMobMetadata(data, nil, nil, &mockBlaze{Entity: bl, burning: true})
		if e, ok := findMetaEntry(entries, 16); !ok || e.Serializer != v777.SerByte || e.Value != byte(0x01) {
			t.Fatalf("blaze burning=true entry 16 = (%+v, %v), want SerByte 0x01", e, ok)
		}

		// Also verify through full buildEntityMetadata path on real entities.
		if e, ok := findMetaEntry(s.buildEntityMetadata(gh), 16); !ok || e.Serializer != v777.SerBoolean {
			t.Fatalf("real ghast buildEntityMetadata entry 16 = (%+v, %v), want SerBoolean", e, ok)
		}
		if e, ok := findMetaEntry(s.buildEntityMetadata(bl), 16); !ok || e.Serializer != v777.SerByte {
			t.Fatalf("real blaze buildEntityMetadata entry 16 = (%+v, %v), want SerByte", e, ok)
		}
	})
}

func TestSendArmorAttributesDedupAndUpdates(t *testing.T) {
	data := javadata.Latest()
	armorID, _ := data.RegistryID("minecraft:attribute", "minecraft:armor")
	toughID, _ := data.RegistryID("minecraft:attribute", "minecraft:armor_toughness")
	kbID, _ := data.RegistryID("minecraft:attribute", "minecraft:knockback_resistance")

	s, pkts := newRawPacketSession(t, decodePermAndAttrPackets)
	s.armour = inventory.NewArmour(nil)
	s.armour.Set(
		item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1),
		item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
		item.NewStack(item.Leggings{Tier: item.ArmourTierDiamond{}}, 1),
		item.NewStack(item.Boots{Tier: item.ArmourTierDiamond{}}, 1),
	)

	s.sendArmorAttributes(false)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("initial sendArmorAttributes emitted %d packets, want 1", len(got))
	}
	if v, ok := findAttrValue(got, armorID); !ok || v != 20 {
		t.Fatalf("diamond armor = (%v, %v), want (20, true)", v, ok)
	}
	if v, ok := findAttrValue(got, toughID); !ok || v != 8 {
		t.Fatalf("diamond toughness = (%v, %v), want (8, true)", v, ok)
	}
	if v, ok := findAttrValue(got, kbID); !ok || v != 0 {
		t.Fatalf("diamond knockback_resistance = (%v, %v), want (0, true)", v, ok)
	}

	// Unchanged with force=false is deduplicated.
	s.sendArmorAttributes(false)
	if extra := pkts.drain(); len(extra) != 0 {
		t.Fatalf("unchanged sendArmorAttributes(false) emitted %d packets, want 0", len(extra))
	}

	// Force=true resends even when unchanged.
	s.sendArmorAttributes(true)
	if forced := pkts.drain(); len(forced) != 1 {
		t.Fatalf("sendArmorAttributes(true) emitted %d packets, want 1", len(forced))
	}

	// Switching to full netherite sends updated toughness (12) and kb resistance (0.4).
	s.armour.Set(
		item.NewStack(item.Helmet{Tier: item.ArmourTierNetherite{}}, 1),
		item.NewStack(item.Chestplate{Tier: item.ArmourTierNetherite{}}, 1),
		item.NewStack(item.Leggings{Tier: item.ArmourTierNetherite{}}, 1),
		item.NewStack(item.Boots{Tier: item.ArmourTierNetherite{}}, 1),
	)

	s.sendArmorAttributes(false)
	got = pkts.drain()
	if len(got) != 1 {
		t.Fatalf("updated sendArmorAttributes emitted %d packets, want 1", len(got))
	}
	if v, ok := findAttrValue(got, armorID); !ok || v != 20 {
		t.Fatalf("netherite armor = (%v, %v), want (20, true)", v, ok)
	}
	if v, ok := findAttrValue(got, toughID); !ok || v != 12 {
		t.Fatalf("netherite toughness = (%v, %v), want (12, true)", v, ok)
	}
	if v, ok := findAttrValue(got, kbID); !ok || v < 0.399 || v > 0.401 {
		t.Fatalf("netherite knockback_resistance = (%v, %v), want (~0.4, true)", v, ok)
	}
}

func TestActionStartDestroyBlockDirectFireCallsStartBreaking(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })

	firePos := cube.Pos{0, 65, 0}
	for _, tc := range []struct {
		name string
		gm   world.GameMode
		pos  cube.Pos
		face cube.Face
	}{
		{"survival direct fire", world.GameModeSurvival, firePos, cube.FaceUp},
		{"creative direct fire", world.GameModeCreative, firePos, cube.FaceUp},
		{"creative adjacent fire", world.GameModeCreative, cube.Pos{0, 64, 0}, cube.FaceUp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t)
			c := &opLevelControllable{gameMode: tc.gm}
			pk := &v777.PlayC2SPlayerActionPacket{
				Action:    v777.ActionStartDestroyBlock,
				Pos:       java.Position{X: int32(tc.pos[0]), Y: int32(tc.pos[1]), Z: int32(tc.pos[2])},
				Direction: uint8(tc.face),
				Sequence:  1,
			}
			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(cube.Pos{0, 64, 0}, block.Netherrack{}, nil)
				tx.SetBlock(firePos, block.Fire{}, nil)
				if err := s.handlePlayerAction(pk, tx, c); err != nil {
					t.Fatalf("handlePlayerAction error: %v", err)
				}
			})
			if len(c.destroyCalls) != 0 {
				t.Fatalf("DestroyBlock called (%v), want StartBreaking instead", c.destroyCalls)
			}
			if len(c.startCalls) != 1 || c.startCalls[0] != tc.pos || c.startFaceLast != tc.face {
				t.Fatalf("startCalls=%v face=%v, want [%v] face=%v", c.startCalls, c.startFaceLast, tc.pos, tc.face)
			}
			if s.isBreaking() {
				t.Fatal("s.breaking should be false when clicking fire")
			}
		})
	}
}

func TestSoundEndPortalCreatedMapping(t *testing.T) {
	name, src := mapTypedBlockSoundName(sound.EndPortalCreated{})
	if name != "minecraft:block.end_portal.spawn" || src != v777.SoundSourceBlocks {
		t.Fatalf("EndPortalCreated mapped to (%q, %d), want (%q, %d)",
			name, src, "minecraft:block.end_portal.spawn", v777.SoundSourceBlocks)
	}
	if _, _, _, ok := javadata.Latest().ResolveSoundEvent(name); !ok {
		t.Fatalf("sound event %q did not resolve in latest javadata", name)
	}
}

func decodePortalBlockAndSoundPackets(id int32, body []byte) v777.Packet {
	switch id {
	case v777.PlayS2CBlockUpdate:
		pk := new(v777.PlayS2CBlockUpdatePacket)
		pk.Decode(java.NewReader(body))
		return pk
	case v777.PlayS2CSectionBlocksUpdate:
		pk := new(v777.PlayS2CSectionBlocksUpdatePacket)
		pk.Decode(java.NewReader(body))
		return pk
	case v777.PlayS2CSound:
		pk := new(v777.PlayS2CSoundPacket)
		pk.Decode(java.NewReader(body))
		return pk
	default:
		return nil
	}
}

func TestJavaManualEndPortalCreationAndIntegrityBreak(t *testing.T) {
	data := javadata.Latest()
	bm := blockMapForProtocol(data, world.DefaultBlockRegistry)

	// 1. Verify EndPortal and all 8 EndPortalFrame states map to distinct non-zero Java state IDs.
	endPortalSID := bm.mapBlock(block.EndPortal{})
	if endPortalSID <= 0 {
		t.Fatalf("mapBlock(EndPortal{}) = %d, want > 0", endPortalSID)
	}
	wantEndPortalSID, ok := data.BlockStateID("minecraft:end_portal", nil)
	if !ok || endPortalSID != wantEndPortalSID {
		t.Fatalf("mapBlock(EndPortal{}) = %d, want minecraft:end_portal (%d, ok=%t)", endPortalSID, wantEndPortalSID, ok)
	}
	seen := map[int32]block.EndPortalFrame{endPortalSID: {}}
	for _, dir := range cube.Directions() {
		for _, eye := range []bool{false, true} {
			f := block.EndPortalFrame{Facing: dir, Eye: eye}
			sid := bm.mapBlock(f)
			if sid <= 0 {
				t.Fatalf("mapBlock(%+v) = %d, want > 0", f, sid)
			}
			eyeStr := "false"
			if eye {
				eyeStr = "true"
			}
			wantSID, ok := data.BlockStateID("minecraft:end_portal_frame", map[string]string{
				"eye":    eyeStr,
				"facing": dir.String(),
			})
			if !ok || sid != wantSID {
				t.Fatalf("mapBlock(%+v) = %d, want minecraft:end_portal_frame[eye=%s,facing=%s] (%d, ok=%t)",
					f, sid, eyeStr, dir.String(), wantSID, ok)
			}
			if prev, dup := seen[sid]; dup {
				t.Fatalf("duplicate Java state ID %d for %+v (already used by %+v)", sid, f, prev)
			}
			seen[sid] = f
		}
	}

	spawnSoundID, _, _, ok := data.ResolveSoundEvent("minecraft:block.end_portal.spawn")
	if !ok {
		t.Fatal("missing minecraft:block.end_portal.spawn sound event in latest javadata")
	}

	// 2. Full real world + player.Player + Java Session flow.
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })

	s, pkts := newRawPacketSession(t, decodePortalBlockAndSoundPackets)
	s.chunkRadius.Store(1)

	center := cube.Pos{0, 64, 0}
	type framePlacement struct {
		pos cube.Pos
		yaw float64
	}
	// Standing inside the 3x3 ring looking outward: North (180), East (-90), South (0), West (90).
	placements := []framePlacement{
		{center.Add(cube.Pos{-1, 0, -2}), 180}, {center.Add(cube.Pos{0, 0, -2}), 180}, {center.Add(cube.Pos{1, 0, -2}), 180},
		{center.Add(cube.Pos{2, 0, -1}), -90}, {center.Add(cube.Pos{2, 0, 0}), -90}, {center.Add(cube.Pos{2, 0, 1}), -90},
		{center.Add(cube.Pos{1, 0, 2}), 0}, {center.Add(cube.Pos{0, 0, 2}), 0}, {center.Add(cube.Pos{-1, 0, 2}), 0},
		{center.Add(cube.Pos{-2, 0, 1}), 90}, {center.Add(cube.Pos{-2, 0, 0}), 90}, {center.Add(cube.Pos{-2, 0, -1}), 90},
	}

	var pH *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{Position: center.Vec3Centre()}.New(player.Type, player.Config{
			Client:   s,
			Name:     "Tester",
			Position: center.Vec3Centre(),
			GameMode: world.GameModeSurvival,
		})).(*player.Player)
		pH = p.H()
		s.ent = pH
		s.initChunkLoader(tx, center.Vec3Centre())
		s.chunkLoader.Load(tx, 9)
	})
	// Ensure all 9 surrounding chunks (including chunk (0,0)) are fully loaded and sent to the client.
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		s.chunkLoader.Load(tx, 9)
		if _, ok := s.chunkLoader.Chunk(world.ChunkPos{0, 0}); !ok {
			t.Fatal("chunk (0,0) not loaded in session chunkLoader before test actions")
		}
		ent, ok := pH.Entity(tx)
		if !ok {
			t.Fatal("player handle missing from world")
		}
		p := ent.(*player.Player)

		// Prepare stone floor underneath each frame position.
		for _, fp := range placements {
			tx.SetBlock(fp.pos.Side(cube.FaceDown), block.Stone{}, nil)
		}

		// Place all 12 EndPortalFrame blocks via handleUseItemOn.
		p.SetHeldItems(item.NewStack(block.EndPortalFrame{}, 12), item.Stack{})
		seq := int32(1)
		for i, fp := range placements {
			curYaw := p.Rotation().Yaw()
			p.Move(mgl64.Vec3{}, fp.yaw-curYaw, 0)
			floor := fp.pos.Side(cube.FaceDown)
			pk := &v777.PlayC2SUseItemOnPacket{
				Hand: v777.HandMain,
				Hit: v777.BlockHitResult{
					Pos:       java.Position{X: int32(floor[0]), Y: int32(floor[1]), Z: int32(floor[2])},
					Direction: int32(cube.FaceUp),
					CursorX:   0.5,
					CursorY:   1.0,
					CursorZ:   0.5,
				},
				Sequence: seq,
			}
			seq++
			if err := s.handleUseItemOn(pk, tx, p); err != nil {
				t.Fatalf("handleUseItemOn frame %d (%v) error: %v", i, fp.pos, err)
			}
			if _, ok := tx.Block(fp.pos).(block.EndPortalFrame); !ok {
				t.Fatalf("frame %d at %v = %T, want block.EndPortalFrame", i, fp.pos, tx.Block(fp.pos))
			}
		}

		// Discard pre-eye block updates so we clearly observe the 9 portal updates + spawn sound.
		pkts.drain()

		// Insert all 12 EnderEyes via handleUseItemOn.
		p.SetHeldItems(item.NewStack(item.EnderEye{}, 12), item.Stack{})
		for i, fp := range placements {
			pk := &v777.PlayC2SUseItemOnPacket{
				Hand: v777.HandMain,
				Hit: v777.BlockHitResult{
					Pos:       java.Position{X: int32(fp.pos[0]), Y: int32(fp.pos[1]), Z: int32(fp.pos[2])},
					Direction: int32(cube.FaceUp),
					CursorX:   0.5,
					CursorY:   0.8125,
					CursorZ:   0.5,
				},
				Sequence: seq,
			}
			seq++
			if err := s.handleUseItemOn(pk, tx, p); err != nil {
				t.Fatalf("handleUseItemOn eye %d (%v) error: %v", i, fp.pos, err)
			}
			f, ok := tx.Block(fp.pos).(block.EndPortalFrame)
			if !ok || !f.Eye {
				t.Fatalf("frame %d at %v = %#v, want EndPortalFrame with Eye=true", i, fp.pos, tx.Block(fp.pos))
			}
		}

		// Verify all 9 interior blocks became block.EndPortal{} in the world.
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				pos := center.Add(cube.Pos{dx, 0, dz})
				if _, ok := tx.Block(pos).(block.EndPortal); !ok {
					t.Fatalf("interior %v = %T, want block.EndPortal", pos, tx.Block(pos))
				}
			}
		}
	})

	// Flush tick so batched block updates and sounds reach the Java client.
	w.AdvanceTick()
	// Give the pipe reader goroutine a brief moment by closing nothing; wait by synchronizing via a ping or small poll.
	gotPortal := make(map[cube.Pos]int32)
	spawnSounds := 0
	collect := func() {
		for _, pk := range pkts.drain() {
			switch p := pk.(type) {
			case *v777.PlayS2CBlockUpdatePacket:
				pos := cube.Pos{int(p.Pos.X), int(p.Pos.Y), int(p.Pos.Z)}
				if p.BlockState == endPortalSID {
					gotPortal[pos] = p.BlockState
				}
			case *v777.PlayS2CSectionBlocksUpdatePacket:
				baseX := int(p.SectionPos.X) << 4
				baseY := int(p.SectionPos.Y) << 4
				baseZ := int(p.SectionPos.Z) << 4
				for _, entry := range p.Blocks {
					lx := int((entry.LocalPos >> 8) & 0xF)
					lz := int((entry.LocalPos >> 4) & 0xF)
					ly := int(entry.LocalPos & 0xF)
					pos := cube.Pos{baseX + lx, baseY + ly, baseZ + lz}
					if entry.BlockState == endPortalSID {
						gotPortal[pos] = entry.BlockState
					}
				}
			case *v777.PlayS2CSoundPacket:
				if p.Source == v777.SoundSourceBlocks && ((!p.Sound.HasDirect && p.Sound.ID == spawnSoundID) || (p.Sound.HasDirect && p.Sound.Location == "minecraft:block.end_portal.spawn")) {
					spawnSounds++
				}
			}
		}
	}
	// Close chunk loader isn't desired yet; write a dummy sync or poll briefly.
	for range 50 {
		collect()
		if len(gotPortal) == 9 && spawnSounds >= 1 {
			break
		}
		<-w.Exec(func(*world.Tx) {})
	}
	if len(gotPortal) != 9 {
		t.Fatalf("Java client received %d end_portal block updates (%v), want 9", len(gotPortal), gotPortal)
	}
	if spawnSounds != 1 {
		t.Fatalf("Java client received %d minecraft:block.end_portal.spawn sounds, want 1", spawnSounds)
	}

	// Break one EndPortalFrame (creative mode so indestructible frame breaks), advance a tick,
	// and assert all 9 EndPortal blocks are destroyed.
	<-w.Exec(func(tx *world.Tx) {
		ent, ok := pH.Entity(tx)
		if !ok {
			t.Fatal("player handle missing from world")
		}
		p := ent.(*player.Player)
		p.SetGameMode(world.GameModeCreative)
		target := placements[0].pos
		pk := &v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(target[0]), Y: int32(target[1]), Z: int32(target[2])},
			Direction: uint8(cube.FaceUp),
			Sequence:  100,
		}
		if err := s.handlePlayerAction(pk, tx, p); err != nil {
			t.Fatalf("handlePlayerAction break frame error: %v", err)
		}
		if _, isFrame := tx.Block(target).(block.EndPortalFrame); isFrame {
			t.Fatalf("frame at %v was not broken", target)
		}
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				pos := center.Add(cube.Pos{dx, 0, dz})
				if _, isPortal := tx.Block(pos).(block.EndPortal); isPortal {
					t.Fatalf("interior %v is still block.EndPortal after breaking frame", pos)
				}
			}
		}
	})
}
