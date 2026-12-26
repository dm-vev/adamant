package playerdb

import (
	"bytes"
	"fmt"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// InventoryData is a struct that contains all data of the player inventories.
type InventoryData struct {
	// Items contains all the items in the player's main inventory.
	// This excludes armour and offhand.
	Items []item.Stack
	// Boots, Leggings, Chestplate, Helmet are armour pieces that belong to the slot corresponding to the name.
	Boots      item.Stack
	Leggings   item.Stack
	Chestplate item.Stack
	Helmet     item.Stack
	// OffHand is what the player is carrying in their non-main hand, like a shield or arrows.
	OffHand item.Stack
	// MainHandSlot saves the slot in the hotbar that the player is currently switched to.
	// Should be between 0-8.
	MainHandSlot uint32
}

func invToData(data InventoryData) (jsonInventoryData, error) {
	d := jsonInventoryData{
		MainHandSlot: data.MainHandSlot,
	}
	var err error
	if d.OffHand, err = encodeItem(data.OffHand); err != nil {
		return jsonInventoryData{}, fmt.Errorf("offhand: %w", err)
	}
	if d.Items, err = encodeItems(data.Items); err != nil {
		return jsonInventoryData{}, err
	}
	if d.Boots, err = encodeItem(data.Boots); err != nil {
		return jsonInventoryData{}, fmt.Errorf("boots: %w", err)
	}
	if d.Leggings, err = encodeItem(data.Leggings); err != nil {
		return jsonInventoryData{}, fmt.Errorf("leggings: %w", err)
	}
	if d.Chestplate, err = encodeItem(data.Chestplate); err != nil {
		return jsonInventoryData{}, fmt.Errorf("chestplate: %w", err)
	}
	if d.Helmet, err = encodeItem(data.Helmet); err != nil {
		return jsonInventoryData{}, fmt.Errorf("helmet: %w", err)
	}
	return d, nil
}

func dataToInv(data jsonInventoryData, br world.BlockRegistry) InventoryData {
	d := InventoryData{
		MainHandSlot: data.MainHandSlot,
		OffHand:      decodeItem(data.OffHand, br),
		Items:        make([]item.Stack, 36),
	}
	decodeItems(data.Items, d.Items, br)
	d.Boots = decodeItem(data.Boots, br)
	d.Leggings = decodeItem(data.Leggings, br)
	d.Chestplate = decodeItem(data.Chestplate, br)
	d.Helmet = decodeItem(data.Helmet, br)
	return d
}

func encodeItems(items []item.Stack) ([]jsonSlot, error) {
	encoded := make([]jsonSlot, 0, len(items))
	for slot, i := range items {
		data, err := encodeItem(i)
		if err != nil {
			return nil, fmt.Errorf("slot %d: %w", slot, err)
		}
		if data == nil {
			continue
		}
		encoded = append(encoded, jsonSlot{Slot: slot, Item: data})
	}
	return encoded, nil
}

func decodeItems(encoded []jsonSlot, items []item.Stack, br world.BlockRegistry) {
	for _, i := range encoded {
		if i.Slot < 0 || i.Slot >= len(items) {
			// Skip invalid slots to avoid panics on corrupted data.
			continue
		}
		items[i.Slot] = decodeItem(i.Item, br)
	}
}

func encodeItem(stack item.Stack) ([]byte, error) {
	if stack.Empty() {
		return nil, nil
	}

	var b bytes.Buffer
	itemNBT := item.WriteNBT(stack)
	encoder := nbt.NewEncoderWithEncoding(&b, nbt.LittleEndian)
	if err := encoder.Encode(itemNBT); err != nil {
		return nil, fmt.Errorf("encode item nbt: %w", err)
	}
	return b.Bytes(), nil
}

func decodeItem(data []byte, br world.BlockRegistry) item.Stack {
	var itemNBT map[string]any
	decoder := nbt.NewDecoderWithEncoding(bytes.NewBuffer(data), nbt.LittleEndian)
	err := decoder.Decode(&itemNBT)
	if err != nil {
		return item.Stack{}
	}
	return item.ReadNBT(itemNBT, br)
}
