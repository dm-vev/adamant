package session

import (
	"testing"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/net/bedrock/wire"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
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

	javaHandle := entity.NewText("JavaOne", mgl64.Vec3{})
	javaUUID := javaHandle.UUID()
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

	abPk, ok := packetOf(bedrockSess.testPacket()).(*mc.UpdateAbilitiesPacket)
	if !ok || abPk.AbilityData.EntityUniqueID != javaHandle.UniqueID() {
		t.Fatalf("expected UpdateAbilitiesPacket for foreign handle %d, got %#v", javaHandle.UniqueID(), abPk)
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

type foreignViewControllable struct {
	Controllable
	handle *world.EntityHandle
	id     uuid.UUID
	name   string
}

func (f *foreignViewControllable) H() *world.EntityHandle          { return f.handle }
func (f *foreignViewControllable) UUID() uuid.UUID                 { return f.id }
func (f *foreignViewControllable) Name() string                    { return f.name }
func (f *foreignViewControllable) Skin() skin.Skin                 { return skin.Skin{} }
func (f *foreignViewControllable) GameMode() world.GameMode        { return world.GameModeSurvival }
func (f *foreignViewControllable) Position() mgl64.Vec3            { return mgl64.Vec3{} }
func (f *foreignViewControllable) Rotation() cube.Rotation         { return cube.Rotation{} }
func (f *foreignViewControllable) Velocity() mgl64.Vec3            { return mgl64.Vec3{} }
func (f *foreignViewControllable) OnGround() bool                  { return true }
func (f *foreignViewControllable) Health() float64                 { return 20 }
func (f *foreignViewControllable) MaxHealth() float64              { return 20 }
func (f *foreignViewControllable) Scale() float64                  { return 1 }
func (f *foreignViewControllable) Sneaking() bool                  { return false }
func (f *foreignViewControllable) Sprinting() bool                 { return false }
func (f *foreignViewControllable) Swimming() bool                  { return false }
func (f *foreignViewControllable) Flying() bool                    { return false }
func (f *foreignViewControllable) Gliding() bool                   { return false }
func (f *foreignViewControllable) Crawling() bool                  { return false }
func (f *foreignViewControllable) Breathing() bool                 { return true }
func (f *foreignViewControllable) Invisible() bool                 { return false }
func (f *foreignViewControllable) Immobile() bool                  { return false }
func (f *foreignViewControllable) FireProof() bool                 { return false }
func (f *foreignViewControllable) OnFireDuration() int64           { return 0 }
func (f *foreignViewControllable) UsingItem() bool                 { return false }
func (f *foreignViewControllable) Effects() []effect.Effect        { return nil }
func (f *foreignViewControllable) NameTag() string                 { return f.name }
func (f *foreignViewControllable) ScoreTag() string                { return "" }
func (f *foreignViewControllable) FlightSpeed() float64            { return 0.05 }
func (f *foreignViewControllable) VerticalFlightSpeed() float64    { return 1.0 }
func (f *foreignViewControllable) Inventory() *inventory.Inventory { return inventory.New(36, nil) }
func (f *foreignViewControllable) Armour() *inventory.Armour       { return inventory.NewArmour(nil) }
func (f *foreignViewControllable) HeldItems() (item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}
}
func (f *foreignViewControllable) AirSupply() int64      { return 300 }
func (f *foreignViewControllable) MaxAirSupply() int64   { return 300 }
func (f *foreignViewControllable) SailedWith() string    { return "" }
func (f *foreignViewControllable) Sleeping() bool        { return false }
func (f *foreignViewControllable) SleepPos() cube.Pos    { return cube.Pos{} }
func (f *foreignViewControllable) SleepingPos() cube.Pos { return cube.Pos{} }

func TestViewEntityPreservesListedForeignPlayer(t *testing.T) {
	t.Parallel()
	r := new(client.Roster)
	bedrockSess := testSession("BedrockOne")
	bedrockSess.conf.Roster = r
	r.List(listedOf(bedrockSess))
	drainPackets(bedrockSess)

	javaHandle := entity.NewText("JavaOne", mgl64.Vec3{})
	javaUUID := javaHandle.UUID()
	foreignClient := foreignJoiningClient{}
	r.List(client.Listed{
		Identity: client.Identity{Name: "JavaOne", UUID: javaUUID, Authenticated: true},
		Handle:   javaHandle,
		Client:   foreignClient,
	})
	drainPackets(bedrockSess)

	bedrockSess.ViewEntity(&foreignViewControllable{
		handle: javaHandle,
		id:     javaUUID,
		name:   "JavaOne",
	})
	pkts := drainPackets(bedrockSess)
	var sawAddPlayer bool
	for _, raw := range pkts {
		switch p := packetOf(raw).(type) {
		case *mc.AddPlayerPacket:
			sawAddPlayer = true
		case *mc.PlayerListPacket:
			t.Fatalf("ViewEntity unexpectedly sent PlayerListPacket (%+v) for listed foreign player", p.Entries)
		}
	}
	if !sawAddPlayer {
		t.Fatal("expected AddPlayerPacket from ViewEntity")
	}
}
