package session

import (
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

// slotName returns the name of the slot of a container of item stack
// requests: the container ID and the slot as the client names them.
func slotName(container, slot byte) menu.Name {
	return menu.Name(container)<<8 | menu.Name(slot)
}

// nameParts returns the container ID and the slot of a name.
func nameParts(n menu.Name) (container, slot byte) {
	return byte(n >> 8), byte(n)
}

// roleContainers are the containers the session names the slots a menu
// changes of its own accord by, as the session wrote those slots: the slot
// is the index of the slot in its inventory. Both inputs of a trade are
// named as the first, as handleMerchantCraft wrote them.
var roleContainers = map[menu.Role]byte{
	menu.RoleInventory:             mc.ContainerCombinedHotBarAndInventory,
	menu.RoleCraftingGrid:          mc.ContainerCraftingInput,
	menu.RoleCartographyInput:      mc.ContainerCartographyInput,
	menu.RoleCartographyAdditional: mc.ContainerCartographyAdditional,
	menu.RoleResult:                mc.ContainerCreatedOutput,
	menu.RoleEnchantingInput:       mc.ContainerEnchantingInput,
	menu.RoleEnchantingLapis:       mc.ContainerEnchantingMaterial,
	menu.RoleAnvilInput:            mc.ContainerAnvilInput,
	menu.RoleAnvilMaterial:         mc.ContainerAnvilMaterial,
	menu.RoleGrindstoneFirst:       mc.ContainerGrindstoneInput,
	menu.RoleGrindstoneSecond:      mc.ContainerGrindstoneAdditional,
	menu.RoleSmithingInput:         mc.ContainerSmithingTableInput,
	menu.RoleSmithingMaterial:      mc.ContainerSmithingTableMaterial,
	menu.RoleSmithingTemplate:      mc.ContainerSmithingTableTemplate,
	menu.RoleLoomBanner:            mc.ContainerLoomInput,
	menu.RoleLoomDye:               mc.ContainerLoomDye,
	menu.RoleStonecutterInput:      mc.ContainerStonecutterInput,
	menu.RoleBeaconPayment:         mc.ContainerBeaconPayment,
	menu.RoleTradeInput:            mc.ContainerTradeTwoIngredientOne,
}

// nameSlot is the menu.Namer of the session.
func (s *Session) nameSlot(sl menu.Slot, r menu.Role) menu.Name {
	return slotName(roleContainers[r], byte(sl.Index))
}

// ref returns the slot a slot of an item stack request names, with the
// name the client gave it: the inventory as invByID finds it, the off hand
// at index 0 whatever slot the client names it by. It reports false for a
// container that is not there or a slot index outside the container's valid
// slots for the currently open menu.
func (s *Session) ref(slot mc.StackRequestSlotInfo, tx *world.Tx) (menu.Ref, bool) {
	inv, ok := s.invByID(int32(slot.Container.ContainerID), tx)
	if !ok {
		return menu.Ref{}, false
	}
	index := int(slot.Slot)
	if inv == s.offHand {
		index = 0
	}
	if !s.validSlot(slot.Container.ContainerID, inv, index) {
		return menu.Ref{}, false
	}
	return menu.Ref{Slot: menu.Slot{Inv: inv, Index: index}, Name: slotName(slot.Container.ContainerID, slot.Slot)}, true
}

func (s *Session) validSlot(containerID byte, inv *inventory.Inventory, index int) bool {
	if index < 0 || index >= inv.Size() {
		return false
	}
	if inv == s.inv {
		if containerID == mc.ContainerHotBar {
			return index < 9
		}
		return true
	}
	if inv != s.ui {
		return true
	}
	return s.validUISlot(containerID, index)
}

func (s *Session) validUISlot(containerID byte, index int) bool {
	switch containerID {
	case mc.ContainerCursor:
		return index == menu.UICursor
	case mc.ContainerCreatedOutput:
		return index == menu.UIResult
	case mc.ContainerCraftingInput:
		if s.menu.Load() != nil && s.openedContainerID.Load() == uint32(mc.ContainerTypeWorkbench) {
			return index >= menu.UICraftingLarge && index < menu.UICraftingLarge+9
		}
		return index >= menu.UICraftingSmall && index < menu.UICraftingSmall+4
	case mc.ContainerTradeIngredientOne, mc.ContainerTradeIngredientTwo,
		mc.ContainerTradeTwoIngredientOne, mc.ContainerTradeTwoIngredientTwo:
		return index == menu.UITradeInputA || index == menu.UITradeInputB
	case mc.ContainerBeaconPayment:
		return index == menu.UIBeaconPayment
	case mc.ContainerAnvilInput:
		return index == menu.UIAnvilInput
	case mc.ContainerAnvilMaterial:
		return index == menu.UIAnvilMaterial
	case mc.ContainerSmithingTableInput:
		return index == menu.UISmithingInput
	case mc.ContainerSmithingTableMaterial:
		return index == menu.UISmithingMaterial
	case mc.ContainerSmithingTableTemplate:
		return index == menu.UISmithingTemplate
	case mc.ContainerLoomInput:
		return index == menu.UILoomBanner
	case mc.ContainerLoomDye:
		return index == menu.UILoomDye
	case mc.ContainerLoomMaterial:
		return index == menu.UILoomPattern
	case mc.ContainerCartographyInput:
		return index == menu.UICartographyInput
	case mc.ContainerCartographyAdditional:
		return index == menu.UICartographyAdditional
	case mc.ContainerStonecutterInput:
		return index == menu.UIStonecutterInput
	case mc.ContainerGrindstoneInput:
		return index == menu.UIGrindstoneFirst
	case mc.ContainerGrindstoneAdditional:
		return index == menu.UIGrindstoneSecond
	case mc.ContainerEnchantingInput:
		return index == menu.UIEnchantingInput
	case mc.ContainerEnchantingMaterial:
		return index == menu.UIEnchantingLapis
	default:
		return false
	}
}
