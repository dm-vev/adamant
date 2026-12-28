package session

import (
	"fmt"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

// MobEquipmentHandler handles the MobEquipment packet.
type MobEquipmentHandler struct{}

// Handle ...
func (*MobEquipmentHandler) Handle(p proto.Packet, s *Session, tx *world.Tx, c Controllable) error {
	pk := p.(*mc.MobEquipmentPacket)

	if pk.EntityRuntimeID != selfEntityRuntimeID {
		return errSelfRuntimeID
	}
	switch pk.WindowID {
	case mc.WindowIDOffHand:
		// This window ID is expected, but we don't handle it.
		return nil
	case mc.WindowIDInventory:
		if pk.InventorySlot > 8 {
			return fmt.Errorf("slot exceeds hotbar range 0-8: slot is %v", pk.InventorySlot)
		}
		return s.VerifyAndSetHeldSlot(int(pk.InventorySlot), stackToItem(s.tables(), pk.NewItem.Stack), c)
	default:
		return fmt.Errorf("only main inventory should be involved in slot change, got window ID %v", pk.WindowID)
	}
}
