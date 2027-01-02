package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type testSelectorCmd struct {
	AllEntities cmd.Entities
	OneEnt      cmd.OneEntity
	AllPlayers  cmd.Players
	OnePl       cmd.OnePlayer
}

func (testSelectorCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

func TestEntitySelectorNodesDoNotUseAskServer(t *testing.T) {
	data := javadata.Latest()
	entityParserID, ok := data.RegistryID("minecraft:command_argument_type", "minecraft:entity")
	if !ok {
		t.Fatal("missing minecraft:entity command argument type in javadata")
	}

	// Verify paramToCommandNode directly for all selector types (including EntityFlag).
	directCases := []struct {
		name string
		val  any
		flag byte
	}{
		{"Targets", []cmd.Target(nil), 0x00},
		{"Entities", cmd.Entities{}, 0x00},
		{"OneEntity", cmd.OneEntity{}, 0x01},
		{"Players", cmd.Players{}, 0x02},
		{"OnePlayer", cmd.OnePlayer{}, 0x03},
	}
	for _, tc := range directCases {
		entry, _ := paramToCommandNode(data, cmd.ParamInfo{Name: tc.name, Value: tc.val})
		if entry.Argument.ParserID != entityParserID {
			t.Errorf("%s parser ID = %d, want %d", tc.name, entry.Argument.ParserID, entityParserID)
		}
		if entry.Argument.EntityFlag != tc.flag {
			t.Errorf("%s entity flag = %#x, want %#x", tc.name, entry.Argument.EntityFlag, tc.flag)
		}
		if entry.Flags&v777.CmdFlagCustomSuggestions != 0 || entry.SuggestionsType == "minecraft:ask_server" {
			t.Errorf("%s must use native Brigadier selector completion, got flags=%#x suggestions=%q",
				tc.name, entry.Flags, entry.SuggestionsType)
		}
	}

	// Also verify through buildCommandsPacket end-to-end.
	commands := map[string]cmd.Command{
		"sel": cmd.New("sel", "selector test", nil, testSelectorCmd{}),
	}
	pk := buildCommandsPacket(data, commands, fakeCmdSource{})
	wantNames := map[string]bool{"AllEntities": false, "OneEnt": false, "AllPlayers": false, "OnePl": false}
	for _, entry := range pk.Entries {
		if entry.Flags&v777.CmdNodeArgument == 0 {
			continue
		}
		if _, tracked := wantNames[entry.Name]; !tracked {
			continue
		}
		wantNames[entry.Name] = true
		if entry.Argument.ParserID != entityParserID {
			t.Errorf("%s parser ID = %d, want %d", entry.Name, entry.Argument.ParserID, entityParserID)
		}
		if entry.Flags&v777.CmdFlagCustomSuggestions != 0 || entry.SuggestionsType == "minecraft:ask_server" {
			t.Errorf("%s must use native Brigadier selector completion, got flags=%#x suggestions=%q",
				entry.Name, entry.Flags, entry.SuggestionsType)
		}
	}
	for name, seen := range wantNames {
		if !seen {
			t.Errorf("missing command argument node %q", name)
		}
	}
}

func TestViewChunkLightEmitsLightUpdatePacket(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CLightUpdate {
			return nil
		}
		pk := new(v777.PlayS2CLightUpdatePacket)
		pk.Decode(java.NewReader(body))
		return pk
	})
	s.dimMu.Lock()
	s.dim = world.Overworld
	s.dimMu.Unlock()

	w := world.New()
	t.Cleanup(func() { _ = w.Close() })
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, world.Overworld.Range())
	const subIdx = 4
	c.Sub()[subIdx].SetSkyLight(3, 2, 5, 13)
	col := &world.Column{Chunk: c}
	pos := world.ChunkPos{2, -3}
	s.loadedChunksMu.Lock()
	s.loadedChunks[pos] = struct{}{}
	s.loadedChunksMu.Unlock()

	s.ViewLightUpdate(pos, world.Overworld, col)
	got := pkts.drain()
	if len(got) != 1 {
		t.Fatalf("ViewLightUpdate emitted %d packets, want 1", len(got))
	}
	lp, ok := got[0].(*v777.PlayS2CLightUpdatePacket)
	if !ok {
		t.Fatalf("got packet type %T, want *v777.PlayS2CLightUpdatePacket", got[0])
	}
	if lp.X != 2 || lp.Z != -3 {
		t.Fatalf("light packet pos = (%d, %d), want (2, -3)", lp.X, lp.Z)
	}
	bit := subIdx + 1
	if len(lp.LightData.SkyYMask) == 0 || (lp.LightData.SkyYMask[bit>>6]&(1<<uint(bit&63))) == 0 {
		t.Fatalf("SkyYMask missing bit %d: %#v", bit, lp.LightData.SkyYMask)
	}
	if len(lp.LightData.SkyUpdates) == 0 {
		t.Fatal("expected non-empty SkyUpdates in PlayS2CLightUpdatePacket")
	}
	var nonZero bool
	for _, b := range lp.LightData.SkyUpdates[0] {
		if b != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("expected non-zero sky light bytes in SkyUpdates[0]")
	}
}

type dimSwitchControllable struct {
	stubControllable
	pos mgl64.Vec3
}

func (c *dimSwitchControllable) Position() mgl64.Vec3        { return c.pos }
func (c *dimSwitchControllable) Flying() bool                { return false }
func (c *dimSwitchControllable) FlightSpeed() float64        { return 0.05 }
func (c *dimSwitchControllable) Speed() float64              { return 0.1 }
func (c *dimSwitchControllable) Health() float64             { return 18 }
func (c *dimSwitchControllable) MaxHealth() float64          { return 20 }
func (c *dimSwitchControllable) Absorption() float64         { return 0 }
func (c *dimSwitchControllable) Food() int                   { return 14 }
func (c *dimSwitchControllable) ExperienceLevel() int        { return 0 }
func (c *dimSwitchControllable) ExperienceProgress() float64 { return 0.5 }
func (c *dimSwitchControllable) Effects() []effect.Effect    { return nil }

func TestSwitchWorldDimensionResyncsInventoryAndHeldSlotStub(t *testing.T) {
	w1 := world.Config{Dim: world.Overworld}.New()
	defer w1.Close()
	w2 := world.Config{Dim: world.Nether}.New()
	defer w2.Close()

	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		var pk v777.Packet
		switch id {
		case v777.PlayS2CRespawn:
			pk = new(v777.PlayS2CRespawnPacket)
		case v777.PlayS2CSetHeldSlot:
			pk = new(v777.PlayS2CSetHeldSlotPacket)
		case v777.PlayS2CSetHealth:
			pk = new(v777.PlayS2CSetHealthPacket)
		case v777.PlayS2CContainerSetContent:
			pk = new(v777.PlayS2CContainerSetContentPacket)
		default:
			return nil
		}
		pk.Decode(java.NewReader(body))
		return pk
	})
	inv := inventory.New(36, nil)
	diamond := item.NewStack(item.Diamond{}, 7)
	if err := inv.SetItem(0, diamond); err != nil {
		t.Fatalf("SetItem: %v", err)
	}
	s.inv = inv
	slot := uint32(3)
	s.heldSlot.Store(&slot)
	s.SendFood(14, 3.5, 0)
	pkts.drain()

	ctrl := &dimSwitchControllable{
		stubControllable: stubControllable{handle: newFakeHandle("minecraft:player", mgl64.Vec3{16, 64, 16})},
		pos:              mgl64.Vec3{16, 64, 16},
	}

	<-w1.Exec(func(tx *world.Tx) {
		s.initChunkLoader(tx, mgl64.Vec3{0, 64, 0})
	})
	pkts.drain()

	<-w2.Exec(func(tx *world.Tx) {
		s.switchWorldDimension(tx, w2, ctrl)
	})

	diamondID, ok := s.table().ItemID("minecraft:diamond")
	if !ok {
		t.Fatal("missing minecraft:diamond item ID")
	}

	var sawRespawn, sawHeldSlot, sawContent, sawHealth bool
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CRespawnPacket:
			sawRespawn = p.CommonPlayerSpawnInfo.Dimension == "minecraft:the_nether"
		case *v777.PlayS2CSetHeldSlotPacket:
			sawHeldSlot = p.Slot == 3
		case *v777.PlayS2CSetHealthPacket:
			sawHealth = p.Health == 18 && p.Food == 14 && p.Saturation == 3.5
		case *v777.PlayS2CContainerSetContentPacket:
			if p.ContainerID == 0 && len(p.Items) == 46 {
				hotbar0 := p.Items[36]
				sawContent = hotbar0.ItemID == diamondID && hotbar0.Count == 7
			}
		}
	}
	if !sawRespawn || !sawHeldSlot || !sawContent || !sawHealth {
		t.Fatalf("missing dimension-switch resync packets: respawn=%v heldSlot=%v content=%v health/food=%v",
			sawRespawn, sawHeldSlot, sawContent, sawHealth)
	}
}

func TestBug3AndBug4SoundMappingsAndCustomDefaults(t *testing.T) {
	data := javadata.Latest()
	cases := []struct {
		name      string
		snd       world.Sound
		wantEvent string
		wantSrc   int32
		wantVol   float32
		wantPitch float32
	}{
		{"TNT", sound.TNT{}, "minecraft:entity.tnt.primed", v777.SoundSourceBlocks, 1.0, 1.0},
		{"EnderEyePlaced", sound.EnderEyePlaced{}, "minecraft:block.end_portal_frame.fill", v777.SoundSourceBlocks, 1.0, 1.0},
		{"Teleport", sound.Teleport{}, "minecraft:entity.player.teleport", v777.SoundSourcePlayers, 1.0, 1.0},
		{"CustomZeroDefaults", sound.Custom{Name: "entity.ender_eye.death"}, "minecraft:entity.ender_eye.death", v777.SoundSourceMaster, 1.0, 1.0},
		{"CustomExplicit", sound.Custom{Name: "entity.ender_eye.death", Volume: 0.6, Pitch: 1.2}, "minecraft:entity.ender_eye.death", v777.SoundSourceMaster, 0.6, 1.2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantID, _, _, ok := data.ResolveSoundEvent(tc.wantEvent)
			if !ok {
				t.Fatalf("sound event %q not found in v777 javadata", tc.wantEvent)
			}
			holder, src, vol, pitch, ok := mapJavaSound(data, tc.snd)
			if !ok {
				t.Fatalf("mapJavaSound(%T) returned ok=false", tc.snd)
			}
			if holder.HasDirect || holder.ID != wantID {
				t.Fatalf("holder = %+v, want registry ID %d (%s)", holder, wantID, tc.wantEvent)
			}
			if src != tc.wantSrc {
				t.Fatalf("source = %d, want %d", src, tc.wantSrc)
			}
			if vol != tc.wantVol || pitch != tc.wantPitch {
				t.Fatalf("vol/pitch = %v/%v, want %v/%v", vol, pitch, tc.wantVol, tc.wantPitch)
			}
		})
	}
}
