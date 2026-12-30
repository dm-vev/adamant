package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestSwitchWorldDimensionResyncsInventoryAndHeldSlot(t *testing.T) {
	overworld := world.Config{Dim: world.Overworld, Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = overworld.Close() })
	nether := world.Config{Dim: world.Nether, Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = nether.Close() })

	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		r := java.NewReader(body)
		var pk v777.Packet
		switch id {
		case v777.PlayS2CRespawn:
			pk = new(v777.PlayS2CRespawnPacket)
		case v777.PlayS2CContainerSetContent:
			pk = new(v777.PlayS2CContainerSetContentPacket)
		case v777.PlayS2CSetHeldSlot:
			pk = new(v777.PlayS2CSetHeldSlotPacket)
		default:
			return nil
		}
		pk.Decode(r)
		if r.Err() != nil {
			return nil
		}
		return pk
	})

	start := mgl64.Vec3{0.5, 64, 0.5}
	var h *world.EntityHandle
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{Position: start, ID: uuid.New()}.New(player.Type, player.Config{
			Position: start,
			GameMode: world.GameModeSurvival,
			Client:   s,
		})).(*player.Player)
		h = p.H()
		s.ent = h
		s.chunkRadius.Store(2)
		s.initChunkLoader(tx, start)
		t.Cleanup(func() {
			if cur := s.chunkLoader.World(); cur != nil {
				<-cur.Exec(func(tx *world.Tx) { s.closeChunkLoader(tx) })
			}
		})

		_ = p.Inventory().SetItem(3, item.NewStack(item.Diamond{}, 12))
		_ = p.Inventory().SetItem(12, item.NewStack(item.Apple{}, 5))
		p.Armour().SetHelmet(item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1))
		p.SetHeldItems(item.NewStack(item.Diamond{}, 12), item.NewStack(item.Shield{}, 1))
		_ = p.SetHeldSlot(3)
	})
	s.flushPendingNow(t)
	_ = pkts.drain()

	// Simulate a portal dimension transfer where the entity enters Nether and
	// tickWorld calls switchWorldDimension without SendRespawn.
	<-overworld.Exec(func(tx *world.Tx) {
		pEnt, _ := h.Entity(tx)
		tx.RemoveEntity(pEnt)
	})
	<-nether.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(h).(*player.Player)
		s.switchWorldDimension(tx, nether, p)
	})
	s.flushPendingNow(t)

	var sawRespawn, sawContent, sawHeld bool
	for _, pk := range pkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CRespawnPacket:
			if p.CommonPlayerSpawnInfo.Dimension == "minecraft:the_nether" {
				sawRespawn = true
			}
		case *v777.PlayS2CContainerSetContentPacket:
			if !sawRespawn {
				continue
			}
			if p.ContainerID != 0 || len(p.Items) != 46 {
				t.Fatalf("ContainerSetContent after Respawn: id=%d len=%d", p.ContainerID, len(p.Items))
			}
			// Helmet = slot 5, main inv index 12 = slot 12, hotbar slot 3 = slot 39 (36+3), offhand = slot 45.
			if p.Items[5].Count != 1 || p.Items[12].Count != 5 || p.Items[39].Count != 12 || p.Items[45].Count != 1 {
				t.Fatalf("inventory not preserved after Respawn: helmet=%d main12=%d hotbar3=%d offhand=%d",
					p.Items[5].Count, p.Items[12].Count, p.Items[39].Count, p.Items[45].Count)
			}
			sawContent = true
		case *v777.PlayS2CSetHeldSlotPacket:
			if sawRespawn && p.Slot == 3 {
				sawHeld = true
			}
		}
	}
	if !sawRespawn || !sawContent || !sawHeld {
		t.Fatalf("dimension switch sync incomplete: respawn=%v content=%v held=%v", sawRespawn, sawContent, sawHeld)
	}
}
