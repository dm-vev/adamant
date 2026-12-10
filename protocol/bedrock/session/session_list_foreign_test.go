package session

import (
	"testing"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type foreignJoiningClient struct {
	client.Joining
}

func (foreignJoiningClient) ListPlayer(client.Listed)   {}
func (foreignJoiningClient) UnlistPlayer(client.Listed) {}

// TestRosterListsAndUnlistsForeignPlayer verifies that when a non-*Session
// player (such as a Java Edition player) joins and leaves the shared Roster,
// Bedrock sessions map/unmap p.Handle's runtime ID and send valid add/remove
// PlayerListPackets with p.Identity and a fallback Steve skin.
func TestRosterListsAndUnlistsForeignPlayer(t *testing.T) {
	t.Parallel()
	r := new(client.Roster)
	bedrockSess := testSession("BedrockOne")
	r.List(listedOf(bedrockSess))
	drainPackets(bedrockSess)

	javaUUID := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	javaHandle := entity.NewText("JavaOne", mgl64.Vec3{})
	foreign := client.Listed{
		Identity: client.Identity{Name: "JavaOne", UUID: javaUUID, Authenticated: true},
		Handle:   javaHandle,
		Client:   foreignJoiningClient{},
	}

	r.List(foreign)

	bedrockSess.entityMutex.Lock()
	rid, mapped := bedrockSess.entityRuntimeIDs[javaHandle]
	rev, hasRev := bedrockSess.entities[rid]
	bedrockSess.entityMutex.Unlock()
	if !mapped || rid == 0 || !hasRev || rev != javaHandle {
		t.Fatalf("foreign handle runtime ID not mapped: mapped=%t rid=%d rev=%v", mapped, rid, rev)
	}

	addPk, ok := packetOf(bedrockSess.testPacket()).(*mc.PlayerListPacket)
	if !ok || len(addPk.Entries) != 1 {
		t.Fatalf("expected PlayerListPacket add, got %T", addPk)
	}
	e := addPk.Entries[0]
	if e.ActionType != mc.PlayerListActionAdd || e.UUID != javaUUID || e.EntityUniqueID != javaHandle.UniqueID() || e.Username != "JavaOne" || e.XUID != "" {
		t.Fatalf("unexpected add entry: %+v", e)
	}
	if e.Skin.SkinImageWidth != 64 || e.Skin.SkinImageHeight != 64 || len(e.Skin.SkinData) != 64*64*4 {
		t.Fatalf("unexpected fallback skin dimensions: %dx%d data=%d", e.Skin.SkinImageWidth, e.Skin.SkinImageHeight, len(e.Skin.SkinData))
	}
	// Ensure the skin bytes are valid and wire-encodable.
	var w wire.Writer
	addPk.Encode(&w)
	var decoded mc.PlayerListPacket
	decoded.Decode(wire.NewReader(w.B))
	if len(decoded.Entries) != 1 || decoded.Entries[0].UUID != javaUUID || len(decoded.Entries[0].Skin.SkinData) != 64*64*4 {
		t.Fatalf("wire round-trip mismatch: %+v", decoded)
	}

	r.Unlist(foreign.Client)

	bedrockSess.entityMutex.Lock()
	_, stillMapped := bedrockSess.entityRuntimeIDs[javaHandle]
	_, stillRev := bedrockSess.entities[rid]
	bedrockSess.entityMutex.Unlock()
	if stillMapped || stillRev {
		t.Fatalf("foreign handle runtime ID remained after unlist: mapped=%t rev=%t", stillMapped, stillRev)
	}

	remPk, ok := packetOf(bedrockSess.testPacket()).(*mc.PlayerListPacket)
	if !ok || len(remPk.Entries) != 1 {
		t.Fatalf("expected PlayerListPacket remove, got %T", remPk)
	}
	if remPk.Entries[0].ActionType != mc.PlayerListActionRemove || remPk.Entries[0].UUID != javaUUID {
		t.Fatalf("unexpected remove entry: %+v", remPk.Entries[0])
	}
}
