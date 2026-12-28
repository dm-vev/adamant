package v777

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
)

const (
	maxRecipePropertySets = 256
	maxRecipeItems        = 4096
	maxStonecutterRecipes = 4096
)

// RecipePropertySet maps a recipe_property_set ResourceKey identifier to its
// allowed minecraft:item registry IDs.
type RecipePropertySet struct {
	Key   string
	Items []int32
}

// RecipeIngredient encodes Ingredient.CONTENTS_STREAM_CODEC (HolderSet<Item>).
// A non-empty Tag encodes as VarInt(0) followed by the tag identifier (without '#');
// otherwise Items encodes as VarInt(len(Items)+1) followed by each item ID.
type RecipeIngredient struct {
	Tag   string
	Items []int32
}

func (i RecipeIngredient) encode(w *java.Writer) {
	if i.Tag != "" {
		w.VarInt(0)
		w.String(i.Tag)
		return
	}
	if len(i.Items) > maxRecipeItems {
		w.Fail(fmt.Errorf("v777: recipe ingredient item count %d exceeds %d", len(i.Items), maxRecipeItems))
		return
	}
	w.VarInt(int32(len(i.Items) + 1))
	for _, id := range i.Items {
		w.VarInt(id)
	}
}

func decodeRecipeIngredient(r *java.Reader) RecipeIngredient {
	n := r.VarInt()
	if r.Err() != nil {
		return RecipeIngredient{}
	}
	if n == 0 {
		return RecipeIngredient{Tag: r.String()}
	}
	if n < 0 {
		r.Failf("v777: negative recipe ingredient holder set size %d", n)
		return RecipeIngredient{}
	}
	count := int(n - 1)
	if count > maxRecipeItems {
		r.Failf("v777: recipe ingredient item count %d exceeds %d", count, maxRecipeItems)
		return RecipeIngredient{}
	}
	if count == 0 {
		return RecipeIngredient{}
	}
	items := make([]int32, count)
	for idx := range items {
		items[idx] = r.VarInt()
	}
	return RecipeIngredient{Items: items}
}

// SlotDisplay encodes SlotDisplay.STREAM_CODEC for recipes.
// Currently supported TypeIDs: SlotDisplayEmpty (0), SlotDisplayItem (4),
// and SlotDisplayItemStack (5, encoded using Java 26.1+ ItemStackTemplate
// wire order: ItemID, Count, non-delimited DataComponentPatch).
type SlotDisplay struct {
	TypeID int32
	ItemID int32
	Stack  ItemStack
}

func (d SlotDisplay) encodeWith(w *java.Writer, mapComp func(int32) int32) {
	w.VarInt(d.TypeID)
	switch d.TypeID {
	case SlotDisplayEmpty:
	case SlotDisplayItem:
		w.VarInt(d.ItemID)
	case SlotDisplayItemStack:
		EncodeItemStackTemplateWith(w, d.Stack, mapComp)
	default:
		w.Fail(fmt.Errorf("v777: unsupported slot display type %d", d.TypeID))
	}
}

func decodeSlotDisplayWith(r *java.Reader, mapComp func(int32) int32) SlotDisplay {
	typeID := r.VarInt()
	if r.Err() != nil {
		return SlotDisplay{}
	}
	switch typeID {
	case SlotDisplayEmpty:
		return SlotDisplay{TypeID: typeID}
	case SlotDisplayItem:
		return SlotDisplay{TypeID: typeID, ItemID: r.VarInt()}
	case SlotDisplayItemStack:
		return SlotDisplay{TypeID: typeID, Stack: decodeItemStackTemplateWith(r, mapComp, 0)}
	default:
		r.Failf("v777: unsupported slot display type %d", typeID)
		return SlotDisplay{TypeID: typeID}
	}
}

// StonecutterRecipeDisplay encodes SelectableRecipe.SingleInputEntry.noRecipeCodec()
// for StonecutterRecipe (input Ingredient + option SlotDisplay).
type StonecutterRecipeDisplay struct {
	Input  RecipeIngredient
	Result SlotDisplay
}

// PlayS2CUpdateRecipesPacket is Play S2C 0x88 (ClientboundUpdateRecipesPacket).
type PlayS2CUpdateRecipesPacket struct {
	PropertySets       []RecipePropertySet
	StonecutterRecipes []StonecutterRecipeDisplay
}

func (p *PlayS2CUpdateRecipesPacket) ID() int32 { return PlayS2CUpdateRecipes }

func (p *PlayS2CUpdateRecipesPacket) Encode(w *java.Writer) {
	p.EncodeWith(w, nil)
}

// EncodeWith encodes p using an optional component-ID mapper for nested ItemStackTemplates.
func (p *PlayS2CUpdateRecipesPacket) EncodeWith(w *java.Writer, mapComp func(int32) int32) {
	java.WriteSlice(w, p.PropertySets, func(w *java.Writer, ps RecipePropertySet) {
		w.String(ps.Key)
		java.WriteSlice(w, ps.Items, (*java.Writer).VarInt)
	})
	java.WriteSlice(w, p.StonecutterRecipes, func(w *java.Writer, sr StonecutterRecipeDisplay) {
		sr.Input.encode(w)
		sr.Result.encodeWith(w, mapComp)
	})
}

func (p *PlayS2CUpdateRecipesPacket) Decode(r *java.Reader) {
	p.DecodeWith(r, nil)
}

// DecodeWith decodes p using an optional component-ID mapper for nested ItemStackTemplates.
func (p *PlayS2CUpdateRecipesPacket) DecodeWith(r *java.Reader, mapComp func(int32) int32) {
	p.PropertySets = java.ReadSlice(r, maxRecipePropertySets, func(r *java.Reader) RecipePropertySet {
		return RecipePropertySet{
			Key:   r.String(),
			Items: java.ReadSlice(r, maxRecipeItems, (*java.Reader).VarInt),
		}
	})
	p.StonecutterRecipes = java.ReadSlice(r, maxStonecutterRecipes, func(r *java.Reader) StonecutterRecipeDisplay {
		return StonecutterRecipeDisplay{
			Input:  decodeRecipeIngredient(r),
			Result: decodeSlotDisplayWith(r, mapComp),
		}
	})
}
