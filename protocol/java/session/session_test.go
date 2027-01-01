package session

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type packetCapture struct {
	mu      sync.Mutex
	packets []v777.Packet
}

func (c *packetCapture) drain() []v777.Packet {
	// Briefly yield to allow session's flushLoop goroutine to push queued packets across net.Pipe.
	time.Sleep(15 * time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]v777.Packet, len(c.packets))
	copy(out, c.packets)
	c.packets = c.packets[:0]
	return out
}

func newTestSession(t *testing.T) *Session {
	t.Helper()
	s, _ := newCapturingSession(t)
	return s
}

func newCapturingSession(t *testing.T) (*Session, *packetCapture) {
	t.Helper()
	srvConn, cliConn := net.Pipe()
	sConn := java.NewConn(srvConn)
	cConn := java.NewConn(cliConn)
	cap := &packetCapture{}

	s := New(sConn, Config{MaxChunkRadius: 8}, Options{
		Identity: client.Identity{Name: "Tester", UUID: uuid.New()},
		Protocol: versions.Model(),
	})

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
			pk := decodeCapturedS2C(id, body)
			if pk != nil {
				cap.mu.Lock()
				cap.packets = append(cap.packets, pk)
				cap.mu.Unlock()
			}
		}
	}()

	t.Cleanup(func() {
		s.CloseConnection()
		_ = cConn.Close()
		<-done
		s.clearTrackedPositions()
	})
	return s, cap
}

func decodeCapturedS2C(id int32, body []byte) v777.Packet {
	var pk v777.Packet
	switch id {
	case v777.PlayS2CAddEntity:
		pk = new(v777.PlayS2CAddEntityPacket)
	case v777.PlayS2CRemoveEntities:
		pk = new(v777.PlayS2CRemoveEntitiesPacket)
	case v777.PlayS2CSetEntityData:
		pk = new(v777.PlayS2CSetEntityDataPacket)
	case v777.PlayS2CMoveEntityPos:
		pk = new(v777.PlayS2CMoveEntityPosPacket)
	case v777.PlayS2CMoveEntityPosRot:
		pk = new(v777.PlayS2CMoveEntityPosRotPacket)
	case v777.PlayS2CMoveEntityRot:
		pk = new(v777.PlayS2CMoveEntityRotPacket)
	case v777.PlayS2CRotateHead:
		pk = new(v777.PlayS2CRotateHeadPacket)
	case v777.PlayS2CEntityPositionSync:
		pk = new(v777.PlayS2CEntityPositionSyncPacket)
	case v777.PlayS2CTeleportEntity:
		pk = new(v777.PlayS2CTeleportEntityPacket)
	case v777.PlayS2CSetEquipment:
		pk = new(v777.PlayS2CSetEquipmentPacket)
	case v777.PlayS2CContainerSetContent:
		pk = new(v777.PlayS2CContainerSetContentPacket)
	case v777.PlayS2CContainerSetSlot:
		pk = new(v777.PlayS2CContainerSetSlotPacket)
	case v777.PlayS2CContainerSetData:
		pk = new(v777.PlayS2CContainerSetDataPacket)
	case v777.PlayS2COpenScreen:
		pk = new(v777.PlayS2COpenScreenPacket)
	case v777.PlayS2CContainerClose:
		pk = new(v777.PlayS2CContainerClosePacket)
	case v777.PlayS2CMerchantOffers:
		pk = new(v777.PlayS2CMerchantOffersPacket)
	case v777.PlayS2CMountScreenOpen:
		pk = new(v777.PlayS2CMountScreenOpenPacket)
	case v777.PlayS2CPlayerInfoUpdate:
		pk = new(v777.PlayS2CPlayerInfoUpdatePacket)
	case v777.PlayS2CPlayerInfoRemove:
		pk = new(v777.PlayS2CPlayerInfoRemovePacket)
	case v777.PlayS2CBlockChangedAck:
		pk = new(v777.PlayS2CBlockChangedAckPacket)
	case v777.PlayS2CSetHeldSlot:
		pk = new(v777.PlayS2CSetHeldSlotPacket)
	case v777.PlayS2CBossEvent:
		pk = new(v777.PlayS2CBossEventPacket)
	case v777.PlayS2CSetObjective:
		pk = new(v777.PlayS2CSetObjectivePacket)
	case v777.PlayS2CSetScore:
		pk = new(v777.PlayS2CSetScorePacket)
	case v777.PlayS2CSetDisplayObjective:
		pk = new(v777.PlayS2CSetDisplayObjectivePacket)
	case v777.PlayS2CSystemChat:
		pk = new(v777.PlayS2CSystemChatPacket)
	case v777.PlayS2CSetHealth:
		pk = new(v777.PlayS2CSetHealthPacket)
	case v777.PlayS2CHurtAnimation:
		pk = new(v777.PlayS2CHurtAnimationPacket)
	case v777.PlayS2CSound:
		pk = new(v777.PlayS2CSoundPacket)
	case v777.PlayS2CLevelParticles:
		pk = new(v777.PlayS2CLevelParticlesPacket)
	case v777.PlayS2CEntityEvent:
		pk = new(v777.PlayS2CEntityEventPacket)
	case v777.PlayS2CPlayerPosition:
		pk = new(v777.PlayS2CPlayerPositionPacket)
	case v777.PlayS2CSetPassengers:
		pk = new(v777.PlayS2CSetPassengersPacket)
	case v777.PlayS2CLightUpdate:
		pk = new(v777.PlayS2CLightUpdatePacket)
	case v777.PlayS2CRecipeBookAdd:
		pk = new(v777.PlayS2CRecipeBookAddPacket)
	case v777.PlayS2CRecipeBookSettings:
		pk = new(v777.PlayS2CRecipeBookSettingsPacket)
	case v777.PlayS2CPlaceGhostRecipe:
		pk = new(v777.PlayS2CPlaceGhostRecipePacket)
	default:
		return nil
	}
	r := java.NewReader(body)
	pk.Decode(r)
	if r.Err() != nil {
		return nil
	}
	return pk
}

func encodeC2S(t *testing.T, pk v777.Packet) []byte {
	t.Helper()
	var w java.Writer
	pk.Encode(&w)
	if w.Err() != nil {
		t.Fatalf("encode %T: %v", pk, w.Err())
	}
	return w.B
}

type testPlayerEntityType struct{}

func (testPlayerEntityType) Open(*world.Tx, *world.EntityHandle, *world.EntityData) world.Entity {
	return nil
}
func (testPlayerEntityType) EncodeEntity() string { return "minecraft:player" }
func (testPlayerEntityType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (testPlayerEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (testPlayerEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (testPlayerEntityType) Apply(*world.EntityData)                     {}

func newFakeHandle(entityTypeName string, pos mgl64.Vec3) *world.EntityHandle {
	opts := world.EntitySpawnOpts{Position: pos}
	switch entityTypeName {
	case "minecraft:player":
		return opts.New(testPlayerEntityType{}, testPlayerEntityType{})
	case "minecraft:zombie":
		return entity.NewZombie(opts)
	default:
		return entity.NewPig(opts)
	}
}

type stubControllable struct {
	Controllable
	s         *Session
	handle    *world.EntityHandle
	inv       *inventory.Inventory
	offHand   *inventory.Inventory
	armour    *inventory.Armour
	ui        *inventory.Inventory
	moves     []client.Move
	chats     []string
	commands  []string
	heldSlots []int
	breaks    []cube.Pos
}

func (f *stubControllable) H() *world.EntityHandle      { return f.handle }
func (f *stubControllable) Position() mgl64.Vec3        { return mgl64.Vec3{} }
func (f *stubControllable) Rotation() cube.Rotation     { return cube.Rotation{} }
func (f *stubControllable) Close() error                { return nil }
func (f *stubControllable) Name() string                { return "Stub" }
func (f *stubControllable) GameMode() world.GameMode    { return world.GameModeSurvival }
func (f *stubControllable) Dead() bool                  { return false }
func (f *stubControllable) CanReach(mgl64.Vec3) bool    { return true }
func (f *stubControllable) ExperienceLevel() int        { return 0 }
func (f *stubControllable) SetExperienceLevel(int)      {}
func (f *stubControllable) EnchantmentSeed() int64      { return 0 }
func (f *stubControllable) ResetEnchantmentSeed()       {}
func (f *stubControllable) Drop(s item.Stack) int       { return s.Count() }
func (f *stubControllable) UnlockedRecipeIDs() []string { return nil }
func (f *stubControllable) Message(...any)              {}
func (f *stubControllable) CloseMenu(bool)              {}
func (f *stubControllable) Sprinting() bool             { return false }
func (f *stubControllable) Sneaking() bool              { return false }
func (f *stubControllable) Swimming() bool              { return false }
func (f *stubControllable) Crawling() bool              { return false }
func (f *stubControllable) Gliding() bool               { return false }
func (f *stubControllable) ClientMove(m client.Move) client.MoveResult {
	f.moves = append(f.moves, m)
	return client.MoveApplied
}
func (f *stubControllable) StartBreaking(pos cube.Pos, _ cube.Face) {
	f.breaks = append(f.breaks, pos)
}
func (f *stubControllable) AbortBreaking()            {}
func (f *stubControllable) FinishBreaking()           {}
func (f *stubControllable) Chat(msg ...any)           { f.chats = append(f.chats, msg[0].(string)) }
func (f *stubControllable) ExecuteCommand(cmd string) { f.commands = append(f.commands, cmd) }
func (f *stubControllable) SetHeldSlot(slot int) error {
	f.heldSlots = append(f.heldSlots, slot)
	return nil
}
func (f *stubControllable) BeginMenu(namer menu.Namer) *menu.Tx {
	return menu.Begin(menu.Opts{
		Owner:  f,
		Inv:    menu.Inventories{Main: f.inv, OffHand: f.offHand, Armour: f.armour, UI: f.ui},
		Viewer: f.s,
		Name:   namer,
	})
}
