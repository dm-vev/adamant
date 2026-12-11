package session

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/player/scoreboard"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type testModeEnum string

func (testModeEnum) Type() string                { return "TestMode" }
func (testModeEnum) Options(cmd.Source) []string { return []string{"fast", "fancy"} }

type testGraphSetCmd struct {
	Sub   cmd.SubCommand `cmd:"set"`
	Mode  testModeEnum
	Count cmd.Optional[int]
}

func (testGraphSetCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type testGraphClearCmd struct {
	Sub cmd.SubCommand `cmd:"clear"`
}

func (testGraphClearCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

type testRestrictedCmd struct {
	Secret bool
}

func (testRestrictedCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}
func (testRestrictedCmd) Allow(cmd.Source) bool                  { return false }

func (fakeCmdSource) Position() mgl64.Vec3          { return mgl64.Vec3{} }
func (fakeCmdSource) SendCommandOutput(*cmd.Output) {}

type fakeCmdSource struct{}

func TestBuildCommandsGraphAndSuggestions(t *testing.T) {
	commands := map[string]cmd.Command{
		"render": cmd.New("render", "render options", []string{"ren"}, testGraphSetCmd{}, testGraphClearCmd{}),
		"secret": cmd.New("secret", "hidden", nil, testRestrictedCmd{}),
	}
	pk := buildCommandsPacket(nil, commands, fakeCmdSource{})

	if pk.RootIndex != 0 || len(pk.Entries) == 0 {
		t.Fatalf("invalid root in %+v", pk)
	}
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("commands packet encode err: %v", w.Err())
	}
	var dec v777.PlayS2CCommandsPacket
	dec.Decode(java.NewReader(w.B))
	if len(dec.Entries) != len(pk.Entries) {
		t.Fatalf("decoded entries = %d, want %d", len(dec.Entries), len(pk.Entries))
	}

	root := dec.Entries[dec.RootIndex]
	var topNames []string
	for _, cid := range root.Children {
		topNames = append(topNames, dec.Entries[cid].Name)
	}
	if !slices.Contains(topNames, "render") || !slices.Contains(topNames, "ren") {
		t.Fatalf("missing render/ren in root children: %v", topNames)
	}
	if slices.Contains(topNames, "secret") {
		t.Fatalf("restricted command 'secret' leaked into graph: %v", topNames)
	}

	// Verify alias redirect and subcommands/enum/optional executable flags.
	var renderIdx, renIdx int32 = -1, -1
	for _, cid := range root.Children {
		switch dec.Entries[cid].Name {
		case "render":
			renderIdx = cid
		case "ren":
			renIdx = cid
		}
	}
	if dec.Entries[renIdx].Flags&v777.CmdFlagRedirect == 0 || dec.Entries[renIdx].RedirectNode != renderIdx {
		t.Fatalf("alias redirect mismatch: %+v, renderIdx=%d", dec.Entries[renIdx], renderIdx)
	}
	var subNames []string
	for _, cid := range dec.Entries[renderIdx].Children {
		subNames = append(subNames, dec.Entries[cid].Name)
		if dec.Entries[cid].Name == "set" {
			modeID := dec.Entries[cid].Children[0]
			if dec.Entries[modeID].Flags&v777.CmdFlagExecutable == 0 {
				t.Fatalf("expected Mode node executable because Count is optional, flags=%#x", dec.Entries[modeID].Flags)
			}
			if dec.Entries[modeID].Flags&v777.CmdFlagCustomSuggestions == 0 {
				t.Fatalf("expected ask_server suggestion flag on enum node")
			}
		}
	}
	if !slices.Contains(subNames, "set") || !slices.Contains(subNames, "clear") {
		t.Fatalf("subcommands = %v", subNames)
	}
}

func TestHUDAndScoreboardPackets(t *testing.T) {
	s, pkts := newCapturingSession(t)

	// Boss bar add -> update -> remove.
	s.SendBossBarID("raid", text.Literal("Raid Wave"), bossbar.Red(), 0.75)
	s.SendBossBarID("raid", text.Literal("Raid Wave 2"), bossbar.Blue(), 0.5)
	s.RemoveBossBarID("raid")

	// Scoreboard create + set display + 2 score entries -> remove.
	sb := scoreboard.New("Stats")
	sb.Set(0, "Kills: 5")
	sb.Set(1, "Coins: 10")
	s.SendScoreboard(sb)
	s.RemoveScoreboard()

	// Chat + Health + Food.
	s.SendMessage(text.Literal("Welcome!"))
	s.SendHealth(16, 20, 2)
	s.SendFood(18, 5, 0)

	got := pkts.drain()
	var ops []int32
	var objMethods []int8
	var seenDisplay, seenScore, seenChat, seenHealth, seenFood bool
	for _, pk := range got {
		switch p := pk.(type) {
		case *v777.PlayS2CBossEventPacket:
			ops = append(ops, p.Op)
		case *v777.PlayS2CSetObjectivePacket:
			objMethods = append(objMethods, p.Method)
		case *v777.PlayS2CSetDisplayObjectivePacket:
			seenDisplay = p.Slot == 1 && p.ObjectiveName == "sidebar"
		case *v777.PlayS2CSetScorePacket:
			seenScore = true
		case *v777.PlayS2CSystemChatPacket:
			seenChat = !p.Overlay
		case *v777.PlayS2CSetHealthPacket:
			if p.Health == 16 && p.Food == 20 {
				seenHealth = true
			}
			if p.Health == 16 && p.Food == 18 {
				seenFood = true
			}
		}
	}
	wantOps := []int32{v777.BossOpAdd, v777.BossOpUpdateName, v777.BossOpUpdateProgress, v777.BossOpUpdateStyle, v777.BossOpRemove}
	if !slices.Equal(ops, wantOps) {
		t.Fatalf("boss ops = %v, want %v", ops, wantOps)
	}
	wantObj := []int8{0, 1}
	if !slices.Equal(objMethods, wantObj) {
		t.Fatalf("objective methods = %v, want %v", objMethods, wantObj)
	}
	if !seenDisplay || !seenScore || !seenChat || !seenHealth || !seenFood {
		t.Fatalf("missing expected HUD packets: display=%v score=%v chat=%v health=%v food=%v",
			seenDisplay, seenScore, seenChat, seenHealth, seenFood)
	}
}

type testPosArgCmd struct {
	Pos mgl64.Vec3
}

func (testPosArgCmd) Run(cmd.Source, *cmd.Output, *world.Tx) {}

func TestBuildCommandsPacketPerProtocolParserIDs(t *testing.T) {
	commands := map[string]cmd.Command{
		"tp": cmd.New("tp", "teleport", nil, testPosArgCmd{}),
	}
	for _, proto := range []int32{775, 776, 777} {
		tbl, ok := javadata.ForProtocol(proto)
		if !ok {
			t.Fatalf("missing table %d", proto)
		}
		wantVec3, ok := tbl.RegistryID("minecraft:command_argument_type", "minecraft:vec3")
		if !ok {
			t.Fatalf("proto %d missing vec3 parser ID", proto)
		}
		pk := buildCommandsPacket(tbl, commands, fakeCmdSource{})
		var found bool
		for _, e := range pk.Entries {
			if e.Flags&v777.CmdNodeArgument != 0 && e.Name == "Pos" {
				found = true
				if e.Argument.ParserID != wantVec3 {
					t.Errorf("proto %d vec3 ParserID = %d, want %d", proto, e.Argument.ParserID, wantVec3)
				}
			}
		}
		if !found {
			t.Fatalf("proto %d missing Pos argument node", proto)
		}
	}
}
