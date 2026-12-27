package session

import (
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestMaceSmashAndBlockBreakLevelEvents(t *testing.T) {
	srvConn, cliConn := net.Pipe()
	sConn := java.NewConn(srvConn)
	cConn := java.NewConn(cliConn)
	s := New(sConn, Config{MaxChunkRadius: 8}, Options{
		Identity: client.Identity{Name: "Tester", UUID: uuid.New()},
		Protocol: versions.Model(),
	})
	var (
		mu  sync.Mutex
		got []*v777.PlayS2CLevelEventPacket
	)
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
			if id == v777.PlayS2CLevelEvent {
				pk := new(v777.PlayS2CLevelEventPacket)
				r := java.NewReader(body)
				pk.Decode(r)
				if r.Err() == nil {
					mu.Lock()
					got = append(got, pk)
					mu.Unlock()
				}
			}
		}
	}()

	s.breaking = true
	s.breakingPos = cube.Pos{5, 64, 5}

	// MaceSmash with explicit power -> LevelEvent 2013.
	s.ViewParticle(mgl64.Vec3{1, 64, 2}, particle.MaceSmash{Power: 320})
	// MaceSmash with <= 0 power -> defaults to 750.
	s.ViewParticle(mgl64.Vec3{1, 65, 2}, particle.MaceSmash{})
	// BlockBreak at breakingPos -> self-echo suppressed.
	s.ViewParticle(mgl64.Vec3{5, 64, 5}, particle.BlockBreak{Block: block.Stone{}})
	// BlockBreak for ItemFrame (sid == 0) -> suppressed.
	s.ViewParticle(mgl64.Vec3{6, 64, 6}, particle.BlockBreak{Block: block.ItemFrame{}})
	// BlockBreak at another pos -> LevelEvent 2001 with mapped block state ID.
	s.ViewParticle(mgl64.Vec3{7, 64, 8}, particle.BlockBreak{Block: block.Stone{}})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.CloseConnection()
	_ = cConn.Close()
	<-done
	s.clearTrackedPositions()

	if len(got) != 3 {
		t.Fatalf("got %d LevelEvent packets, want 3", len(got))
	}
	if ev := got[0]; ev.Type != 2013 || ev.Data != 320 || ev.Pos != (java.Position{X: 1, Y: 64, Z: 2}) {
		t.Fatalf("mace smash pk[0] = %#v, want LevelEvent 2013 data=320 pos={1,64,2}", ev)
	}
	if ev := got[1]; ev.Type != 2013 || ev.Data != 750 || ev.Pos != (java.Position{X: 1, Y: 65, Z: 2}) {
		t.Fatalf("mace smash pk[1] = %#v, want LevelEvent 2013 data=750 pos={1,65,2}", ev)
	}
	wantStone := blockMapForProtocol(s.table(), s.blockRegistry()).mapBlock(block.Stone{})
	if ev := got[2]; ev.Type != 2001 || ev.Data != wantStone || ev.Pos != (java.Position{X: 7, Y: 64, Z: 8}) {
		t.Fatalf("block break pk[2] = %#v, want LevelEvent 2001 data=%d pos={7,64,8}", ev, wantStone)
	}
}

func TestBug27122SoundMappingsAndItemFramePlaceNoSuppress(t *testing.T) {
	data := javadata.Latest()
	cases := []struct {
		name    string
		snd     world.Sound
		wantID  string
		wantSrc int32
	}{
		{"attack_damage", sound.Attack{Damage: true}, "minecraft:entity.player.attack.strong", v777.SoundSourcePlayers},
		{"attack_nodamage", sound.Attack{Damage: false}, "minecraft:entity.player.attack.nodamage", v777.SoundSourcePlayers},
		{"frame_place", sound.BlockPlace{Block: block.ItemFrame{}}, "minecraft:entity.item_frame.place", v777.SoundSourceBlocks},
		{"glow_frame_place", sound.BlockPlace{Block: block.ItemFrame{Glowing: true}}, "minecraft:entity.glow_item_frame.place", v777.SoundSourceBlocks},
		{"item_add", sound.ItemAdd{}, "minecraft:entity.item_frame.add_item", v777.SoundSourceBlocks},
		{"frame_rotate", sound.ItemFrameRotate{}, "minecraft:entity.item_frame.rotate_item", v777.SoundSourceBlocks},
		{"frame_remove", sound.ItemFrameRemove{}, "minecraft:entity.item_frame.remove_item", v777.SoundSourceBlocks},
		{"campfire_crackle", sound.CampfireCrackle{}, "minecraft:block.campfire.crackle", v777.SoundSourceBlocks},
		{"wind_charge_impact", sound.WindChargeImpact{}, "minecraft:entity.wind_charge.wind_burst", v777.SoundSourceNeutral},
		{"equip_elytra", sound.EquipItem{Item: item.Elytra{}}, "minecraft:item.armor.equip_elytra", v777.SoundSourcePlayers},
		{"equip_turtle", sound.EquipItem{Item: item.TurtleShell{}}, "minecraft:item.armor.equip_turtle", v777.SoundSourcePlayers},
		{"equip_leather", sound.EquipItem{Item: item.Helmet{Tier: item.ArmourTierLeather{}}}, "minecraft:item.armor.equip_leather", v777.SoundSourcePlayers},
		{"equip_chain", sound.EquipItem{Item: item.Chestplate{Tier: item.ArmourTierChain{}}}, "minecraft:item.armor.equip_chain", v777.SoundSourcePlayers},
		{"equip_iron", sound.EquipItem{Item: item.Leggings{Tier: item.ArmourTierIron{}}}, "minecraft:item.armor.equip_iron", v777.SoundSourcePlayers},
		{"equip_gold", sound.EquipItem{Item: item.Boots{Tier: item.ArmourTierGold{}}}, "minecraft:item.armor.equip_gold", v777.SoundSourcePlayers},
		{"equip_diamond", sound.EquipItem{Item: item.Helmet{Tier: item.ArmourTierDiamond{}}}, "minecraft:item.armor.equip_diamond", v777.SoundSourcePlayers},
		{"equip_netherite", sound.EquipItem{Item: item.Chestplate{Tier: item.ArmourTierNetherite{}}}, "minecraft:item.armor.equip_netherite", v777.SoundSourcePlayers},
		{"equip_copper", sound.EquipItem{Item: item.Boots{Tier: item.ArmourTierCopper{}}}, "minecraft:item.armor.equip_copper", v777.SoundSourcePlayers},
		{"equip_generic", sound.EquipItem{Item: item.Feather{}}, "minecraft:item.armor.equip_generic", v777.SoundSourcePlayers},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotSrc := mapTypedSoundName(tc.snd)
			if gotName != tc.wantID || gotSrc != tc.wantSrc {
				t.Fatalf("mapTypedSoundName(%T) = (%q, %d), want (%q, %d)", tc.snd, gotName, gotSrc, tc.wantID, tc.wantSrc)
			}
			if _, _, _, ok := data.ResolveSoundEvent(gotName); !ok {
				t.Fatalf("sound event %q not present in v777 javadata", gotName)
			}
		})
	}

	// Self-echo MUST NOT be suppressed for ItemFrame BlockPlace.
	s, cap := newCapturingSession(t)
	s.extras().placingBlock.Store(true)
	s.ViewSound(mgl64.Vec3{1, 64, 1}, sound.BlockPlace{Block: block.Stone{}})
	s.ViewSound(mgl64.Vec3{1, 64, 1}, sound.BlockPlace{Block: block.ItemFrame{}})
	s.ViewSound(mgl64.Vec3{1, 64, 1}, sound.BlockPlace{Block: block.ItemFrame{Glowing: true}})

	pkts := waitForPackets(t, cap, 2)
	if len(pkts) != 2 {
		t.Fatalf("got %d packets, want 2 (stone suppressed, both item frames sent)", len(pkts))
	}
	wantFrame, _, _, _ := data.ResolveSoundEvent("minecraft:entity.item_frame.place")
	wantGlow, _, _, _ := data.ResolveSoundEvent("minecraft:entity.glow_item_frame.place")
	if sp, ok := pkts[0].(*v777.PlayS2CSoundPacket); !ok || sp.Sound.ID != wantFrame {
		t.Fatalf("pk[0] = %#v, want item_frame.place (%d)", pkts[0], wantFrame)
	}
	if sp, ok := pkts[1].(*v777.PlayS2CSoundPacket); !ok || sp.Sound.ID != wantGlow {
		t.Fatalf("pk[1] = %#v, want glow_item_frame.place (%d)", pkts[1], wantGlow)
	}
}

func TestCampfireNBTAndRecipePropertySets(t *testing.T) {
	raw := map[string]any{
		"Item1":     map[string]any{"Name": "minecraft:beef", "Count": byte(1)},
		"ItemTime1": int32(250),
		"Item3":     map[string]any{"Name": "minecraft:potato", "Count": byte(1)},
		"ItemTime3": int32(600),
		"ItemTime4": int32(0),
	}
	got := translateBlockEntityNBT("minecraft:campfire", raw)
	items, ok := got["Items"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("campfire Items = %#v, want 2 entries", got["Items"])
	}
	if items[0]["Slot"] != byte(0) || items[0]["id"] != "minecraft:beef" || items[0]["count"] != int32(1) {
		t.Fatalf("campfire items[0] = %#v, want slot 0 beef x1", items[0])
	}
	if items[1]["Slot"] != byte(2) || items[1]["id"] != "minecraft:potato" || items[1]["count"] != int32(1) {
		t.Fatalf("campfire items[1] = %#v, want slot 2 potato x1", items[1])
	}
	times, ok := got["CookingTimes"].([]int32)
	if !ok || !slices.Equal(times, []int32{250, 0, 600, 0}) {
		t.Fatalf("campfire CookingTimes = %#v, want [250 0 600 0]", got["CookingTimes"])
	}
	totals, ok := got["CookingTotalTimes"].([]int32)
	if !ok || !slices.Equal(totals, []int32{600, 600, 600, 600}) {
		t.Fatalf("campfire CookingTotalTimes = %#v, want [600 600 600 600]", got["CookingTotalTimes"])
	}

	// Verify NBT wire round-trip.
	w := java.NewWriter()
	w.NetworkNBT(got)
	if w.Err() != nil {
		t.Fatalf("encode campfire NBT: %v", w.Err())
	}
	r := java.NewReader(w.B)
	dec := r.NetworkNBT()
	if r.Err() != nil {
		t.Fatalf("decode campfire NBT: %v", r.Err())
	}
	if _, ok := dec.(map[string]any)["CookingTimes"]; !ok {
		t.Fatalf("decoded campfire NBT missing CookingTimes: %#v", dec)
	}

	// Verify PlayS2CUpdateRecipesPacket PropertySets include campfire_input and are sorted/deduplicated.
	data := javadata.Latest()
	pk := stonecutterUpdateRecipesPacket(data)
	byKey := make(map[string][]int32, len(pk.PropertySets))
	for _, ps := range pk.PropertySets {
		if !slices.IsSorted(ps.Items) {
			t.Fatalf("property set %q items not sorted", ps.Key)
		}
		for i := 1; i < len(ps.Items); i++ {
			if ps.Items[i] == ps.Items[i-1] {
				t.Fatalf("property set %q has duplicate item ID %d", ps.Key, ps.Items[i])
			}
		}
		byKey[ps.Key] = ps.Items
	}
	beefID, ok := data.ItemID("minecraft:beef")
	if !ok {
		t.Fatal("missing minecraft:beef item ID")
	}
	campfireItems := byKey["minecraft:campfire_input"]
	if len(campfireItems) == 0 || !slices.Contains(campfireItems, beefID) {
		t.Fatalf("campfire_input property set = %v, want non-empty containing beef (%d)", campfireItems, beefID)
	}
	for _, key := range []string{"minecraft:furnace_input", "minecraft:blast_furnace_input", "minecraft:smoker_input"} {
		if len(byKey[key]) == 0 {
			t.Fatalf("expected non-empty property set %q", key)
		}
	}
}

func TestPaintingTagsEmptyAndCreativeForbiddenItems(t *testing.T) {
	data := javadata.Latest()

	// Snapshot original tag entry to confirm buildUpdateTagsPacket does not mutate VanillaTags().
	var origLen int
	for _, tr := range data.VanillaTags() {
		if tr.Registry == "minecraft:painting_variant" {
			for _, tag := range tr.Tags {
				if tag.Name == "minecraft:placeable" {
					origLen = len(tag.IDs)
				}
			}
		}
	}
	if origLen == 0 {
		t.Fatal("expected vanilla painting_variant #minecraft:placeable tag to be non-empty before override")
	}

	tagsPk := buildUpdateTagsPacket(data)
	found := false
	for _, tr := range tagsPk.Registries {
		if tr.Registry == "minecraft:painting_variant" {
			for _, tag := range tr.Tags {
				if tag.Name == "minecraft:placeable" {
					found = true
					if len(tag.IDs) != 0 {
						t.Fatalf("wire #minecraft:placeable entries = %v, want empty", tag.IDs)
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("minecraft:painting_variant #minecraft:placeable tag missing from UpdateTags packet")
	}
	// Ensure shared table wasn't mutated.
	for _, tr := range data.VanillaTags() {
		if tr.Registry == "minecraft:painting_variant" {
			for _, tag := range tr.Tags {
				if tag.Name == "minecraft:placeable" && len(tag.IDs) != origLen {
					t.Fatalf("VanillaTags() mutated: len=%d, want %d", len(tag.IDs), origLen)
				}
			}
		}
	}

	// Creative mode slot rejection tests.
	spectralID, ok := data.ItemID("minecraft:spectral_arrow")
	if !ok {
		t.Fatal("missing minecraft:spectral_arrow")
	}
	paintingID, ok := data.ItemID("minecraft:painting")
	if !ok {
		t.Fatal("missing minecraft:painting")
	}
	fireworkID, ok := data.ItemID("minecraft:firework_rocket")
	if !ok {
		t.Fatal("missing minecraft:firework_rocket")
	}
	variantCompID, ok := data.RegistryID("minecraft:data_component_type", "minecraft:painting/variant")
	if !ok {
		t.Fatal("missing data component minecraft:painting/variant")
	}
	fireworksCompID, ok := data.RegistryID("minecraft:data_component_type", "minecraft:fireworks")
	if !ok {
		t.Fatal("missing data component minecraft:fireworks")
	}

	makeFirework := func(flight int32) v777.ItemStack {
		fw := java.NewWriter()
		fw.VarInt(flight)
		fw.VarInt(0) // 0 explosions
		return v777.ItemStack{
			ItemID: fireworkID,
			Count:  1,
			Patch: v777.DataComponentPatch{
				Added: []v777.DataComponent{{TypeID: fireworksCompID, Raw: fw.B}},
			},
		}
	}
	presetPainting := v777.ItemStack{
		ItemID: paintingID,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{TypeID: variantCompID, Raw: []byte{1}}},
		},
	}
	randomPainting := v777.ItemStack{ItemID: paintingID, Count: 1}

	s, pkts, w, c := newBundleTestEnv(t, world.GameModeCreative)
	forbidden := []v777.ItemStack{
		{ItemID: spectralID, Count: 1},
		presetPainting,
		makeFirework(2),
		makeFirework(3),
	}
	for i, bad := range forbidden {
		<-w.Exec(func(tx *world.Tx) {
			c.tx = tx
			pkts.drain()
			if err := s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
				SlotNum: 36,
				Item:    bad,
			}, tx, c); err != nil {
				t.Fatalf("forbidden[%d]: %v", i, err)
			}
		})
		if got, _ := s.inv.Item(0); !got.Empty() {
			t.Fatalf("forbidden[%d] mutated hotbar slot 0 to %v", i, got)
		}
		s.flushPendingNow(t)
		sent := pkts.drain()
		if len(sent) != 1 {
			t.Fatalf("forbidden[%d] sent %d packets, want 1 slot clear", i, len(sent))
		}
		if slotPk, ok := sent[0].(*v777.PlayS2CContainerSetSlotPacket); !ok || slotPk.Slot != 36 || slotPk.Item.Count != 0 {
			t.Fatalf("forbidden[%d] sent %#v, want empty slot 36", i, sent[0])
		}
	}

	// Sanitizer strips forbidden components too.
	san := sanitizeCreativeWirePatch(data, v777.DataComponentPatch{
		Added: []v777.DataComponent{
			{TypeID: variantCompID, Raw: []byte{1}},
			makeFirework(2).Patch.Added[0],
			makeFirework(1).Patch.Added[0],
		},
	})
	if len(san.Added) != 1 || san.Added[0].TypeID != fireworksCompID {
		t.Fatalf("sanitizeCreativeWirePatch kept %#v, want only flight-1 fireworks component", san.Added)
	}

	// Random painting and flight-1 firework are allowed.
	for _, allowed := range []v777.ItemStack{randomPainting, makeFirework(1)} {
		if isForbiddenCreativeWireItem(data, allowed) {
			t.Fatalf("expected %#v to be allowed", allowed)
		}
	}
}

func TestSendFoodDeduplication(t *testing.T) {
	s, cap := newCapturingSession(t)

	// First call always sends even if matching default cached values (20, 5).
	s.SendFood(20, 5, 0)
	// Identical repeat is suppressed.
	s.SendFood(20, 5, 0)
	// Changed food sends.
	s.SendFood(18, 5, 0)
	// Identical repeat is suppressed.
	s.SendFood(18, 5, 0)
	// Changed saturation sends.
	s.SendFood(18, 3.5, 0)

	pkts := waitForPackets(t, cap, 3)
	if len(pkts) != 3 {
		t.Fatalf("got %d packets, want 3", len(pkts))
	}
	want := [][2]float32{{20, 5}, {18, 5}, {18, 3.5}}
	for i, w := range want {
		hp, ok := pkts[i].(*v777.PlayS2CSetHealthPacket)
		if !ok || hp.Food != int32(w[0]) || hp.Saturation != w[1] {
			t.Fatalf("pk[%d] = %#v, want food=%v sat=%v", i, pkts[i], w[0], w[1])
		}
	}
}

type testTimeSpecEnum string

func (testTimeSpecEnum) Type() string                { return "TimeSpec" }
func (testTimeSpecEnum) Options(cmd.Source) []string { return []string{"day", "noon", "sunset", "night", "midnight", "sunrise"} }

type testEffectEnum string

func (testEffectEnum) Type() string                { return "Effect" }
func (testEffectEnum) Options(cmd.Source) []string { return []string{"speed"} }

type testWeatherEnum string

func (testWeatherEnum) Type() string                { return "Weather" }
func (testWeatherEnum) Options(cmd.Source) []string { return []string{"clear", "rain", "thunder"} }

type testDifficultyEnum string

func (testDifficultyEnum) Type() string                { return "Difficulty" }
func (testDifficultyEnum) Options(cmd.Source) []string { return []string{"peaceful", "easy", "normal", "hard"} }

type testEntityTypeEnum string

func (testEntityTypeEnum) Type() string                { return "EntityType" }
func (testEntityTypeEnum) Options(cmd.Source) []string { return []string{"pig"} }

type testHelpDynEnum string

func (testHelpDynEnum) Type() string                { return "CommandName" }
func (testHelpDynEnum) Dynamic() bool               { return true }
func (testHelpDynEnum) Options(cmd.Source) []string { return []string{"time"} }

type testObjectiveDynEnum string

func (testObjectiveDynEnum) Type() string                { return "ObjectiveName" }
func (testObjectiveDynEnum) Dynamic() bool               { return true }
func (testObjectiveDynEnum) Options(cmd.Source) []string { return []string{"kills"} }

type stubTimeSetInt struct {
	Set   cmd.SubCommand `cmd:"set"`
	Value int            `cmd:"value"`
}

func (stubTimeSetInt) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubTimeSetPreset struct {
	Set   cmd.SubCommand   `cmd:"set"`
	Value testTimeSpecEnum `cmd:"value"`
}

func (stubTimeSetPreset) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubEffectCmd struct{ Value testEffectEnum `cmd:"effect"` }

func (stubEffectCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubWeatherCmd struct{ Value testWeatherEnum `cmd:"weather"` }

func (stubWeatherCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubDifficultyCmd struct{ Value testDifficultyEnum `cmd:"difficulty"` }

func (stubDifficultyCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubSummonCmd struct{ Value testEntityTypeEnum `cmd:"entity"` }

func (stubSummonCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubHelpCmd struct{ Name testHelpDynEnum `cmd:"command"` }

func (stubHelpCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type stubScoreboardCmd struct{ Name testObjectiveDynEnum `cmd:"objective"` }

func (stubScoreboardCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

func TestCommandTreeSiblingDeduplicationAndAskServer(t *testing.T) {
	data := javadata.Latest()
	commands := map[string]cmd.Command{
		"time":       cmd.New("time", "time", nil, stubTimeSetInt{}, stubTimeSetPreset{}),
		"effect":     cmd.New("effect", "effect", nil, stubEffectCmd{}),
		"weather":    cmd.New("weather", "weather", nil, stubWeatherCmd{}),
		"difficulty": cmd.New("difficulty", "difficulty", nil, stubDifficultyCmd{}),
		"summon":     cmd.New("summon", "summon", nil, stubSummonCmd{}),
		"help":       cmd.New("help", "help", nil, stubHelpCmd{}),
		"scoreboard": cmd.New("scoreboard", "scoreboard", nil, stubScoreboardCmd{}),
	}

	pk := buildCommandsPacket(data, commands, fakeCmdSource{})

	// Verify NO node has duplicate child names.
	for i, entry := range pk.Entries {
		seen := make(map[string]struct{}, len(entry.Children))
		for _, ci := range entry.Children {
			name := pk.Entries[ci].Name
			if _, dup := seen[name]; dup {
				t.Fatalf("node %d (%q) has duplicate sibling child name %q", i, entry.Name, name)
			}
			seen[name] = struct{}{}
		}
	}

	// Verify `time set` has both int node and ask_server preset node with distinct names.
	var timeIdx int32 = -1
	for _, ci := range pk.Entries[0].Children {
		if pk.Entries[ci].Name == "time" {
			timeIdx = ci
		}
	}
	if timeIdx < 0 {
		t.Fatal("missing time command node")
	}
	var setIdx int32 = -1
	for _, ci := range pk.Entries[timeIdx].Children {
		if pk.Entries[ci].Name == "set" {
			setIdx = ci
		}
	}
	if setIdx < 0 {
		t.Fatal("missing time set node")
	}
	if len(pk.Entries[setIdx].Children) != 2 {
		t.Fatalf("time set children = %d, want 2 (int + preset enum)", len(pk.Entries[setIdx].Children))
	}
	foundAskServer := false
	for _, ci := range pk.Entries[setIdx].Children {
		if pk.Entries[ci].SuggestionsType == "minecraft:ask_server" {
			foundAskServer = true
		}
	}
	if !foundAskServer {
		t.Fatal("time set missing minecraft:ask_server suggestion node")
	}

	// Verify all enum/dynamic-enum commands emit minecraft:ask_server.
	for _, name := range []string{"effect", "weather", "difficulty", "summon", "help", "scoreboard"} {
		var cmdIdx int32 = -1
		for _, ci := range pk.Entries[0].Children {
			if pk.Entries[ci].Name == name {
				cmdIdx = ci
			}
		}
		if cmdIdx < 0 || len(pk.Entries[cmdIdx].Children) == 0 {
			t.Fatalf("command %q missing argument node", name)
		}
		arg := pk.Entries[pk.Entries[cmdIdx].Children[0]]
		if arg.SuggestionsType != "minecraft:ask_server" || (arg.Flags&v777.CmdFlagCustomSuggestions) == 0 {
			t.Fatalf("command %q arg = %#v, want minecraft:ask_server", name, arg)
		}
	}

	// Verify completeCommandArg returns all time presets.
	s, _ := newCapturingSession(t)
	got := s.completeCommandArg(commands["time"], nil, []string{"set"}, 1, "")
	want := []string{"day", "midnight", "night", "noon", "sunrise", "sunset"}
	if !slices.Equal(got, want) {
		t.Fatalf("time set suggestions = %v, want %v", got, want)
	}
}
