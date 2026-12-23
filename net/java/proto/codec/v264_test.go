package codec

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func TestV264WireIDShifts(t *testing.T) {
	for _, c := range []*Codec{V778, V779} {
		if id, ok := c.WireID(StateLogin, LoginS2CApplyOptions); !ok || id != 0x06 {
			t.Errorf("v%d Login ApplyOptions = (%#x, %v)", c.Number, id, ok)
		}
		if id, ok := c.WireID(StateConfig, ConfigS2CCommands); !ok || id != 0x15 {
			t.Errorf("v%d Config Commands = (%#x, %v)", c.Number, id, ok)
		}
		for _, tc := range []struct{ in, want int32 }{{0, 0}, {1, 1}, {2, 3}, {v777.PlayS2CShowDialog, v777.PlayS2CShowDialog + 1}} {
			if id, ok := c.WireID(StatePlay, tc.in); !ok || id != tc.want {
				t.Errorf("v%d Play wireID(%#x) = (%#x, %v), want %#x", c.Number, tc.in, id, ok, tc.want)
			}
		}
	}
}

func TestV264PacketTranslations(t *testing.T) {
	// PlayS2CRespawn omits HashedSeed and IsDebug.
	resp := &v777.PlayS2CRespawnPacket{
		CommonPlayerSpawnInfo: v777.CommonPlayerSpawnInfo{
			DimensionTypeID: 1,
			Dimension:       "minecraft:overworld",
			HashedSeed:      0x0102030405060708,
			GameType:        0,
			IsDebug:         true,
			IsFlat:          true,
			PortalCooldown:  3,
			SeaLevel:        63,
		},
		DataToKeep: 2,
	}
	id, body, send, err := V778.EncodePacket(StatePlay, resp)
	if err != nil || !send || id != resp.ID()+1 {
		t.Fatalf("Respawn encode = (%#x, %v, %v)", id, send, err)
	}
	r := java.NewReader(body)
	if dimType := r.VarInt(); dimType != 1 {
		t.Fatalf("dimType = %d", dimType)
	}
	if dim := r.String(); dim != "minecraft:overworld" {
		t.Fatalf("dim = %q", dim)
	}
	if gt := r.VarInt(); gt != 0 {
		t.Fatalf("gameType = %d", gt)
	}
	if prev := v777.ReadOptionalVarInt(r); prev.Set {
		t.Fatalf("prev = %+v", prev)
	}
	if flat := r.Bool(); !flat {
		t.Fatalf("isFlat = %v", flat)
	}
	if hasDeath := r.Bool(); hasDeath {
		t.Fatalf("hasDeath = %v", hasDeath)
	}
	if pc := r.VarInt(); pc != 3 {
		t.Fatalf("portalCooldown = %d", pc)
	}
	if sea := r.VarInt(); sea != 63 {
		t.Fatalf("seaLevel = %d", sea)
	}
	if dtk := r.Byte(); dtk != 2 {
		t.Fatalf("dataToKeep = %d", dtk)
	}
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("Respawn trailing=%d err=%v", r.Len(), r.Err())
	}

	// Transfer appends VarInt(0) empty properties map.
	_, tbody, send, err := V779.EncodePacket(StatePlay, &v777.PlayS2CTransferPacket{Host: "example.com", Port: 25565})
	if err != nil || !send {
		t.Fatalf("Transfer encode failed: %v", err)
	}
	tr := java.NewReader(tbody)
	if tr.String() != "example.com" || tr.VarInt() != 25565 || tr.VarInt() != 0 || tr.Err() != nil || tr.Len() != 0 {
		t.Fatalf("Transfer decode mismatch: err=%v rem=%d", tr.Err(), tr.Len())
	}

	// Commands encodes minecraft:word (62) with NO StringMode varint.
	cmdPk := &v777.PlayS2CCommandsPacket{
		Entries: []v777.CommandNodeEntry{
			{Flags: v777.CmdNodeRoot, Children: []int32{1}},
			{Flags: v777.CmdNodeArgument | v777.CmdFlagExecutable, Name: "msg", Argument: v777.CommandArgumentProperties{ParserID: 62}},
		},
		RootIndex: 0,
	}
	_, cbody, send, err := V778.EncodePacket(StatePlay, cmdPk)
	if err != nil || !send {
		t.Fatalf("Commands encode failed: %v", err)
	}
	cr := java.NewReader(cbody)
	if cr.VarInt() != 2 {
		t.Fatalf("expected 2 nodes")
	}
	_ = cr.Byte() // root flags
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	_ = cr.Byte() // arg flags
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	if name := cr.String(); name != "msg" {
		t.Fatalf("arg name = %q", name)
	}
	if pid := cr.VarInt(); pid != 62 {
		t.Fatalf("parser id = %d, want 62", pid)
	}
	if root := cr.VarInt(); root != 0 || cr.Err() != nil || cr.Len() != 0 {
		t.Fatalf("Commands trailing=%d root=%d err=%v", cr.Len(), root, cr.Err())
	}
}

func TestV264ComponentMapping(t *testing.T) {
	if mapComponent778779(0) != 0 || mapComponent778779(44) != 44 {
		t.Fatalf("expected components < 45 unchanged")
	}
	if mapComponent778779(45) != -1 {
		t.Fatalf("expected dispense_behavior (45) skipped")
	}
	if mapComponent778779(46) != 45 || mapComponent778779(122) != 121 {
		t.Fatalf("expected components >= 46 shifted by -1")
	}
}
