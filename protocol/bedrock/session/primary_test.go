package session

import (
	"testing"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/dm-vev/adamant/server/player/skin"
)

// TestPrimaryGatesFeatures checks the features of 2225 and 2259 are gated by
// the session's primary protocol: off below each protocol, on once the primary
// is that protocol or newer (which nil defaults to), and skins tell the version
// of the primary.
func TestPrimaryGatesFeatures(t *testing.T) {
	ids2225 := []uint32{mc.IDServerboundStonecutterSetRecipe, mc.IDServerboundCursorItemDrag, mc.IDServerboundMatchmakingCancel,
		mc.IDServerboundRegisterAudioContent, mc.IDSetPassengerOfBlock}
	ids2259 := []uint32{mc.IDChat, mc.IDServerboundRequestOnlineMusicPlayback,
		mc.IDPlayerToggleArmorVisibilityRequest, mc.IDVirtualContainerClose}
	p2225, _ := versions.ByNumber(2225)
	for _, c := range []struct {
		primary    *versions.Protocol
		speaks2225 bool
		speaks2259 bool
		engine     string
	}{
		{nil, true, true, "1.26.70"},
		{oldProtocol(), false, false, "1.26.50"},
		{p2225, true, false, "1.26.60"},
		{versions.Model(), true, true, "1.26.70"},
	} {
		s := testSession("Primary")
		s.conf.Primary = c.primary
		s.registerHandlers()
		if s.speaks(protocol2225) != c.speaks2225 {
			t.Errorf("primary %v: speaks 2225 %v", c.primary, s.speaks(protocol2225))
		}
		if s.speaks(protocol2259) != c.speaks2259 {
			t.Errorf("primary %v: speaks 2259 %v", c.primary, s.speaks(protocol2259))
		}
		for _, id := range ids2225 {
			if _, known := s.handlers[id]; known != c.speaks2225 {
				t.Errorf("primary %v: packet %d known %v", c.primary, id, known)
			}
		}
		for _, id := range ids2259 {
			if _, known := s.handlers[id]; known != c.speaks2259 {
				t.Errorf("primary %v: packet %d known %v", c.primary, id, known)
			}
		}
		entry := s.newListEntry(skin.New(64, 32)).Packet.(*mc.PlayerListPacket).Entries[0]
		if got := string(entry.Skin.GeometryDataEngineVersion); got != c.engine {
			t.Errorf("primary %v: skins of the engine of %s", c.primary, got)
		}
	}
}
