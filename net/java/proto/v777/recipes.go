package v777

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
)

const (
	maxRecipePropertySets = 256
	maxRecipeItems        = 4096
	maxStonecutterRecipes = 4096
	maxRecipeBookEntries  = 16384
	maxSlotDisplays       = 256
)

// RecipeDisplay registry IDs (minecraft:recipe_display).
const (
	RecipeDisplayCraftingShapeless int32 = 0
	RecipeDisplayCraftingShaped    int32 = 1
)

// RecipeBookCategory registry IDs (minecraft:recipe_book_category).
const (
	RecipeBookCatCraftingBuildingBlocks int32 = 0
	RecipeBookCatCraftingRedstone       int32 = 1
	RecipeBookCatCraftingEquipment      int32 = 2
	RecipeBookCatCraftingMisc           int32 = 3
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
// Supported TypeIDs: SlotDisplayEmpty (0), SlotDisplayItem (4),
// SlotDisplayItemStack (5), SlotDisplayTag (6), and SlotDisplayComposite (10).
type SlotDisplay struct {
	TypeID   int32
	ItemID   int32
	Stack    ItemStack
	Tag      string
	Contents []SlotDisplay
}

func (d SlotDisplay) encodeWith(w *java.Writer, mapComp func(int32) int32) {
	w.VarInt(d.TypeID)
	switch d.TypeID {
	case SlotDisplayEmpty:
	case SlotDisplayItem:
		w.VarInt(d.ItemID)
	case SlotDisplayItemStack:
		EncodeItemStackTemplateWith(w, d.Stack, mapComp)
	case SlotDisplayTag:
		// TagSlotDisplay uses ByteBufCodecs.holderSet(Registries.ITEM):
		// VarInt(0) marks a named tag followed by its Identifier.
		w.VarInt(0)
		w.String(d.Tag)
	case SlotDisplayComposite:
		java.WriteSlice(w, d.Contents, func(w *java.Writer, child SlotDisplay) {
			child.encodeWith(w, mapComp)
		})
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
	case SlotDisplayTag:
		if n := r.VarInt(); n != 0 {
			r.Failf("v777: expected named tag holder set (0) for SlotDisplayTag, got %d", n)
			return SlotDisplay{TypeID: typeID}
		}
		return SlotDisplay{TypeID: typeID, Tag: r.String()}
	case SlotDisplayComposite:
		contents := java.ReadSlice(r, maxSlotDisplays, func(r *java.Reader) SlotDisplay {
			return decodeSlotDisplayWith(r, mapComp)
		})
		return SlotDisplay{TypeID: typeID, Contents: contents}
	default:
		r.Failf("v777: unsupported slot display type %d", typeID)
		return SlotDisplay{TypeID: typeID}
	}
}

// RecipeDisplay encodes RecipeDisplay.STREAM_CODEC (crafting_shapeless / crafting_shaped).
type RecipeDisplay struct {
	TypeID          int32
	Width           int32
	Height          int32
	Ingredients     []SlotDisplay
	Result          SlotDisplay
	CraftingStation SlotDisplay
}

func (d RecipeDisplay) encodeWith(w *java.Writer, mapComp func(int32) int32) {
	w.VarInt(d.TypeID)
	switch d.TypeID {
	case RecipeDisplayCraftingShapeless:
		java.WriteSlice(w, d.Ingredients, func(w *java.Writer, sd SlotDisplay) {
			sd.encodeWith(w, mapComp)
		})
		d.Result.encodeWith(w, mapComp)
		d.CraftingStation.encodeWith(w, mapComp)
	case RecipeDisplayCraftingShaped:
		w.VarInt(d.Width)
		w.VarInt(d.Height)
		java.WriteSlice(w, d.Ingredients, func(w *java.Writer, sd SlotDisplay) {
			sd.encodeWith(w, mapComp)
		})
		d.Result.encodeWith(w, mapComp)
		d.CraftingStation.encodeWith(w, mapComp)
	default:
		w.Fail(fmt.Errorf("v777: unsupported recipe display type %d", d.TypeID))
	}
}

func decodeRecipeDisplayWith(r *java.Reader, mapComp func(int32) int32) RecipeDisplay {
	typeID := r.VarInt()
	if r.Err() != nil {
		return RecipeDisplay{}
	}
	d := RecipeDisplay{TypeID: typeID}
	switch typeID {
	case RecipeDisplayCraftingShapeless:
		d.Ingredients = java.ReadSlice(r, maxSlotDisplays, func(r *java.Reader) SlotDisplay {
			return decodeSlotDisplayWith(r, mapComp)
		})
		d.Result = decodeSlotDisplayWith(r, mapComp)
		d.CraftingStation = decodeSlotDisplayWith(r, mapComp)
	case RecipeDisplayCraftingShaped:
		d.Width = r.VarInt()
		d.Height = r.VarInt()
		d.Ingredients = java.ReadSlice(r, maxSlotDisplays, func(r *java.Reader) SlotDisplay {
			return decodeSlotDisplayWith(r, mapComp)
		})
		d.Result = decodeSlotDisplayWith(r, mapComp)
		d.CraftingStation = decodeSlotDisplayWith(r, mapComp)
	default:
		r.Failf("v777: unsupported recipe display type %d", typeID)
	}
	return d
}

// RecipeDisplayEntry encodes RecipeDisplayEntry.STREAM_CODEC.
type RecipeDisplayEntry struct {
	ID                   int32
	Display              RecipeDisplay
	Group                java.Optional[int32]
	Category             int32
	CraftingRequirements java.Optional[[]RecipeIngredient]
}

// RecipeBookEntry encodes ClientboundRecipeBookAddPacket.Entry.
type RecipeBookEntry struct {
	Contents RecipeDisplayEntry
	Flags    byte
}

// PlayS2CRecipeBookAddPacket is Play S2C 0x4B (ClientboundRecipeBookAddPacket).
type PlayS2CRecipeBookAddPacket struct {
	Entries []RecipeBookEntry
	Replace bool
}

func (p *PlayS2CRecipeBookAddPacket) ID() int32 { return PlayS2CRecipeBookAdd }

func (p *PlayS2CRecipeBookAddPacket) Encode(w *java.Writer) { p.EncodeWith(w, nil) }

// EncodeWith encodes p using an optional component-ID mapper for nested ItemStackTemplates.
func (p *PlayS2CRecipeBookAddPacket) EncodeWith(w *java.Writer, mapComp func(int32) int32) {
	java.WriteSlice(w, p.Entries, func(w *java.Writer, e RecipeBookEntry) {
		w.VarInt(e.Contents.ID)
		e.Contents.Display.encodeWith(w, mapComp)
		WriteOptionalVarInt(w, e.Contents.Group)
		w.VarInt(e.Contents.Category)
		java.WriteOptional(w, e.Contents.CraftingRequirements, func(w *java.Writer, reqs []RecipeIngredient) {
			java.WriteSlice(w, reqs, func(w *java.Writer, ing RecipeIngredient) {
				ing.encode(w)
			})
		})
		w.Byte(e.Flags)
	})
	w.Bool(p.Replace)
}

func (p *PlayS2CRecipeBookAddPacket) Decode(r *java.Reader) { p.DecodeWith(r, nil) }

// DecodeWith decodes p using an optional component-ID mapper for nested ItemStackTemplates.
func (p *PlayS2CRecipeBookAddPacket) DecodeWith(r *java.Reader, mapComp func(int32) int32) {
	p.Entries = java.ReadSlice(r, maxRecipeBookEntries, func(r *java.Reader) RecipeBookEntry {
		id := r.VarInt()
		disp := decodeRecipeDisplayWith(r, mapComp)
		grp := ReadOptionalVarInt(r)
		cat := r.VarInt()
		reqs := java.ReadOptional(r, func(r *java.Reader) []RecipeIngredient {
			return java.ReadSlice(r, maxSlotDisplays, decodeRecipeIngredient)
		})
		flags := r.Byte()
		return RecipeBookEntry{
			Contents: RecipeDisplayEntry{
				ID:                   id,
				Display:              disp,
				Group:                grp,
				Category:             cat,
				CraftingRequirements: reqs,
			},
			Flags: flags,
		}
	})
	p.Replace = r.Bool()
}

// PlayS2CRecipeBookRemovePacket is Play S2C 0x4C (ClientboundRecipeBookRemovePacket).
type PlayS2CRecipeBookRemovePacket struct {
	Recipes []int32
}

func (p *PlayS2CRecipeBookRemovePacket) ID() int32 { return PlayS2CRecipeBookRemove }
func (p *PlayS2CRecipeBookRemovePacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Recipes, (*java.Writer).VarInt)
}
func (p *PlayS2CRecipeBookRemovePacket) Decode(r *java.Reader) {
	p.Recipes = java.ReadSlice(r, maxRecipeBookEntries, (*java.Reader).VarInt)
}

// PlayS2CRecipeBookSettingsPacket is Play S2C 0x4D (ClientboundRecipeBookSettingsPacket).
type PlayS2CRecipeBookSettingsPacket struct {
	CraftingOpen          bool
	CraftingFiltering     bool
	FurnaceOpen           bool
	FurnaceFiltering      bool
	BlastFurnaceOpen      bool
	BlastFurnaceFiltering bool
	SmokerOpen            bool
	SmokerFiltering       bool
}

func (p *PlayS2CRecipeBookSettingsPacket) ID() int32 { return PlayS2CRecipeBookSettings }
func (p *PlayS2CRecipeBookSettingsPacket) Encode(w *java.Writer) {
	w.Bool(p.CraftingOpen)
	w.Bool(p.CraftingFiltering)
	w.Bool(p.FurnaceOpen)
	w.Bool(p.FurnaceFiltering)
	w.Bool(p.BlastFurnaceOpen)
	w.Bool(p.BlastFurnaceFiltering)
	w.Bool(p.SmokerOpen)
	w.Bool(p.SmokerFiltering)
}
func (p *PlayS2CRecipeBookSettingsPacket) Decode(r *java.Reader) {
	p.CraftingOpen = r.Bool()
	p.CraftingFiltering = r.Bool()
	p.FurnaceOpen = r.Bool()
	p.FurnaceFiltering = r.Bool()
	p.BlastFurnaceOpen = r.Bool()
	p.BlastFurnaceFiltering = r.Bool()
	p.SmokerOpen = r.Bool()
	p.SmokerFiltering = r.Bool()
}

// PlayS2CPlaceGhostRecipePacket is Play S2C 0x40 (ClientboundPlaceGhostRecipePacket).
type PlayS2CPlaceGhostRecipePacket struct {
	ContainerID int32
	Display     RecipeDisplay
}

func (p *PlayS2CPlaceGhostRecipePacket) ID() int32             { return PlayS2CPlaceGhostRecipe }
func (p *PlayS2CPlaceGhostRecipePacket) Encode(w *java.Writer) { p.EncodeWith(w, nil) }
func (p *PlayS2CPlaceGhostRecipePacket) EncodeWith(w *java.Writer, mapComp func(int32) int32) {
	w.VarInt(p.ContainerID)
	p.Display.encodeWith(w, mapComp)
}
func (p *PlayS2CPlaceGhostRecipePacket) Decode(r *java.Reader) { p.DecodeWith(r, nil) }
func (p *PlayS2CPlaceGhostRecipePacket) DecodeWith(r *java.Reader, mapComp func(int32) int32) {
	p.ContainerID = r.VarInt()
	p.Display = decodeRecipeDisplayWith(r, mapComp)
}

// PlayC2SPlaceRecipePacket is Play C2S 0x27 (ServerboundPlaceRecipePacket).
type PlayC2SPlaceRecipePacket struct {
	ContainerID int32
	RecipeID    int32
	UseMaxItems bool
}

func (p *PlayC2SPlaceRecipePacket) ID() int32 { return PlayC2SPlaceRecipe }
func (p *PlayC2SPlaceRecipePacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.RecipeID)
	w.Bool(p.UseMaxItems)
}
func (p *PlayC2SPlaceRecipePacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.RecipeID = r.VarInt()
	p.UseMaxItems = r.Bool()
}

// PlayC2SRecipeBookChangeSettingsPacket is Play C2S 0x2F (ServerboundRecipeBookChangeSettingsPacket).
type PlayC2SRecipeBookChangeSettingsPacket struct {
	BookType  int32
	Open      bool
	Filtering bool
}

func (p *PlayC2SRecipeBookChangeSettingsPacket) ID() int32 { return PlayC2SRecipeBookChangeSettings }
func (p *PlayC2SRecipeBookChangeSettingsPacket) Encode(w *java.Writer) {
	w.VarInt(p.BookType)
	w.Bool(p.Open)
	w.Bool(p.Filtering)
}
func (p *PlayC2SRecipeBookChangeSettingsPacket) Decode(r *java.Reader) {
	p.BookType = r.VarInt()
	p.Open = r.Bool()
	p.Filtering = r.Bool()
}

// PlayC2SRecipeBookSeenRecipePacket is Play C2S 0x30 (ServerboundRecipeBookSeenRecipePacket).
type PlayC2SRecipeBookSeenRecipePacket struct {
	RecipeID int32
}

func (p *PlayC2SRecipeBookSeenRecipePacket) ID() int32             { return PlayC2SRecipeBookSeenRecipe }
func (p *PlayC2SRecipeBookSeenRecipePacket) Encode(w *java.Writer) { w.VarInt(p.RecipeID) }
func (p *PlayC2SRecipeBookSeenRecipePacket) Decode(r *java.Reader) { p.RecipeID = r.VarInt() }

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
