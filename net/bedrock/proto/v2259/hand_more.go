package v2259

import (
	"reflect"
	"slices"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/wire"
)

// GameRule is a game rule of StartGame and GameRulesChanged. Value is a
// bool, a uint32, a float32, or nil for a rule without a value.
type GameRule struct {
	Name                  string
	CanBeModifiedByPlayer bool
	Value                 any
}

func writeGameRule(w *wire.Writer, x *GameRule) {
	w.String(x.Name)
	w.Bool(x.CanBeModifiedByPlayer)
	switch v := x.Value.(type) {
	case nil:
		w.Varuint32(0)
	case bool:
		w.Varuint32(1)
		w.Bool(v)
	case uint32:
		w.Varuint32(2)
		w.Uint32(v)
	case float32:
		w.Varuint32(3)
		w.Float32(v)
	default:
		panic("v2259: game rule value of no type")
	}
}

func readGameRule(r *wire.Reader, x *GameRule) {
	x.Name = r.String()
	x.CanBeModifiedByPlayer = r.Bool()
	switch t := r.Varuint32(); t {
	case 0:
		x.Value = nil
	case 1:
		x.Value = r.Bool()
	case 2:
		x.Value = r.Uint32()
	case 3:
		x.Value = r.Float32()
	default:
		r.Failf("v2259: game rule type %d", t)
	}
}

// InputFlags holds the IDs of the flags a PlayerAuthInput sets.
type InputFlags []int32

// Has reports whether the flag of an ID is set.
func (x InputFlags) Has(id int) bool { return slices.Contains(x, int32(id)) }

func writeInputFlags(w *wire.Writer, x *InputFlags, count int) {
	w.Varuint32(uint32(len(*x)))
	for _, id := range *x {
		w.Varint32(id)
	}
}

func readInputFlags(r *wire.Reader, x *InputFlags, count int) {
	n := r.Varuint32()
	if n > uint32(count) {
		r.Failf("v2259: %d input flags", n)
		return
	}
	ids := make(InputFlags, n)
	for i := range ids {
		id := r.Varint32()
		if id < 0 || int(id) >= count || slices.Contains(ids[:i], id) {
			r.Failf("v2259: input flag %d", id)
			return
		}
		ids[i] = id
	}
	*x = ids
}

// HeightMap holds the heights of a sub-chunk by z then x, each row
// prefixed with its length of 16.
type HeightMap [16][16]int8

func (x *HeightMap) Encode(w *wire.Writer) {
	for z := range x {
		w.Varuint32(16)
		for i := range x[z] {
			w.Int8(x[z][i])
		}
	}
}

func (x *HeightMap) Decode(r *wire.Reader) {
	for z := range x {
		if n := r.Varuint32(); n != 16 {
			r.Failf("v2259: height map row of %d heights", n)
			return
		}
		for i := range x[z] {
			x[z][i] = r.Int8()
		}
	}
}

// StackRequestItem is an item of the deprecated crafting results of an
// ItemStackRequest, named by identifier.
type StackRequestItem struct {
	Identifier     string
	MetadataValue  uint32
	BlockRuntimeID int32
	Count          uint16
	NBTData        map[string]any
	CanBePlacedOn  []string
	CanBreak       []string
	BlockingTick   int64
}

func writeStackRequestItem(w *wire.Writer, x *StackRequestItem) {
	hasItem := x.Identifier != ""
	variant := uint32(0)
	if hasItem {
		variant = 1
	}
	// The descriptor type goes twice: once as the selector.
	w.Varuint32(variant)
	w.Uint8(uint8(variant))
	if hasItem {
		w.String(x.Identifier)
		w.Varint32(int32(x.MetadataValue))
	}
	w.Int16(int16(x.Count))
	w.Varuint32(uint32(x.BlockRuntimeID))
	writeItemData(w, hasItem, x.Identifier == "minecraft:shield", x.NBTData, x.CanBePlacedOn, x.CanBreak, x.BlockingTick)
}

func readStackRequestItem(r *wire.Reader, x *StackRequestItem) {
	variant := r.Varuint32()
	r.Uint8()
	if variant > 1 {
		r.Failf("v2259: stack request item descriptor %d", variant)
		return
	}
	x.Identifier, x.MetadataValue = "", 0
	if variant == 1 {
		x.Identifier = r.String()
		x.MetadataValue = uint32(r.Varint32())
	}
	x.Count = uint16(r.Int16())
	x.BlockRuntimeID = int32(r.Varuint32())
	x.NBTData, x.CanBePlacedOn, x.CanBreak, x.BlockingTick = readItemData(r, x.Identifier == "minecraft:shield")
}

// StackRequestAction is an action of an ItemStackRequest, one of the
// *StackRequestAction types.
type StackRequestAction interface {
	Encode(w *wire.Writer)
	Decode(r *wire.Reader)
}

// The IDs of the actions. Place in and take out of a container have IDs
// but no variant: the variant of the later ones is their ID less two. 2225
// adds the reserved craft as 18, which moves the two after it to 19 and 20
// (ItemStackRequestActionType.json of Mojang, v1.26.60).
const (
	actionTakeOutContainer = 8
	actionLast             = 20
)

func newStackRequestAction(id uint8) StackRequestAction {
	switch id {
	case 0:
		return &TakeStackRequestAction{}
	case 1:
		return &PlaceStackRequestAction{}
	case 2:
		return &SwapStackRequestAction{}
	case 3:
		return &DropStackRequestAction{}
	case 4:
		return &DestroyStackRequestAction{}
	case 5:
		return &ConsumeStackRequestAction{}
	case 6:
		return &CreateStackRequestAction{}
	case 9:
		return &LabTableCombineStackRequestAction{}
	case 10:
		return &BeaconPaymentStackRequestAction{}
	case 11:
		return &MineBlockStackRequestAction{}
	case 12:
		return &CraftRecipeStackRequestAction{}
	case 13:
		return &AutoCraftRecipeStackRequestAction{}
	case 14:
		return &CraftCreativeStackRequestAction{}
	case 15:
		return &CraftRecipeOptionalStackRequestAction{}
	case 16:
		return &CraftGrindstoneRecipeStackRequestAction{}
	case 17:
		return &CraftLoomRecipeStackRequestAction{}
	case 18:
		return &CraftDiscPressStackRequestAction{}
	case 19:
		return &CraftNonImplementedStackRequestAction{}
	case 20:
		return &CraftResultsDeprecatedStackRequestAction{}
	}
	return nil
}

func stackRequestActionID(a StackRequestAction) uint8 {
	switch a.(type) {
	case *TakeStackRequestAction:
		return 0
	case *PlaceStackRequestAction:
		return 1
	case *SwapStackRequestAction:
		return 2
	case *DropStackRequestAction:
		return 3
	case *DestroyStackRequestAction:
		return 4
	case *ConsumeStackRequestAction:
		return 5
	case *CreateStackRequestAction:
		return 6
	case *LabTableCombineStackRequestAction:
		return 9
	case *BeaconPaymentStackRequestAction:
		return 10
	case *MineBlockStackRequestAction:
		return 11
	case *CraftRecipeStackRequestAction:
		return 12
	case *AutoCraftRecipeStackRequestAction:
		return 13
	case *CraftCreativeStackRequestAction:
		return 14
	case *CraftRecipeOptionalStackRequestAction:
		return 15
	case *CraftGrindstoneRecipeStackRequestAction:
		return 16
	case *CraftLoomRecipeStackRequestAction:
		return 17
	case *CraftDiscPressStackRequestAction:
		return 18
	case *CraftNonImplementedStackRequestAction:
		return 19
	case *CraftResultsDeprecatedStackRequestAction:
		return 20
	}
	panic("v2259: stack request action of no type")
}

func writeStackRequestAction(w *wire.Writer, x *StackRequestAction) {
	id := stackRequestActionID(*x)
	variant := uint32(id)
	if id > actionTakeOutContainer {
		variant -= 2
	}
	w.Varuint32(variant)
	w.Uint8(id)
	(*x).Encode(w)
}

func readStackRequestAction(r *wire.Reader, x *StackRequestAction) {
	variant := r.Varuint32()
	r.Uint8()
	if variant > actionLast-2 {
		r.Failf("v2259: stack request action variant %d", variant)
		return
	}
	id := uint8(variant)
	if variant >= actionTakeOutContainer-1 {
		id += 2
	}
	// An action takes a byte or two to send and a struct to hold.
	a := newStackRequestAction(id)
	if !r.Alloc(int(reflect.TypeOf(a).Elem().Size())) {
		return
	}
	a.Decode(r)
	*x = a
}

// TextPacket carries a message of chat, a popup, a tip or a translation.
type TextPacket struct {
	TextType         uint8
	NeedsTranslation bool
	SourceName       string
	Message          string
	Parameters       []string
	Queue            bool
	XUID             string
	PlatformChatID   string
	FilteredMessage  proto.Optional[string]
}

func (*TextPacket) ID() uint32 { return 9 }

// Types of text.
const (
	TextTypeRaw uint8 = iota
	TextTypeChat
	TextTypeTranslation
	TextTypePopup
	TextTypeJukeboxPopup
	TextTypeTip
	TextTypeSystem
	TextTypeWhisper
	TextTypeAnnouncement
	TextTypeObjectWhisper
	TextTypeObject
	TextTypeObjectAnnouncement
)

// textCategory returns the category a type of text is sent as.
func textCategory(t uint8) uint8 {
	switch t {
	case TextTypeRaw, TextTypeTip, TextTypeSystem, TextTypeObjectWhisper, TextTypeObjectAnnouncement, TextTypeObject:
		return 0
	case TextTypeChat, TextTypeWhisper, TextTypeAnnouncement:
		return 1
	}
	return 2
}

func (p *TextPacket) Encode(w *wire.Writer) {
	w.Bool(p.NeedsTranslation)
	w.Uint8(textCategory(p.TextType))
	w.Uint8(p.TextType)
	switch p.TextType {
	case TextTypeChat, TextTypeWhisper, TextTypeAnnouncement:
		w.String(p.SourceName)
		w.String(p.Message)
	case TextTypeRaw, TextTypeTip, TextTypeSystem, TextTypeObject, TextTypeObjectWhisper, TextTypeObjectAnnouncement:
		w.String(p.Message)
	case TextTypeTranslation, TextTypePopup, TextTypeJukeboxPopup:
		w.String(p.Message)
		w.Varuint32(uint32(len(p.Parameters)))
		for _, s := range p.Parameters {
			w.String(s)
		}
		w.Bool(p.Queue)
	}
	w.String(p.XUID)
	w.String(p.PlatformChatID)
	w.Bool(p.FilteredMessage.Set)
	if p.FilteredMessage.Set {
		w.String(p.FilteredMessage.Val)
	}
}

func (p *TextPacket) Decode(r *wire.Reader) {
	p.NeedsTranslation = r.Bool()
	// The category follows from the type.
	r.Uint8()
	p.TextType = r.Uint8()
	switch p.TextType {
	case TextTypeChat, TextTypeWhisper, TextTypeAnnouncement:
		p.SourceName = r.String()
		p.Message = r.String()
	case TextTypeRaw, TextTypeTip, TextTypeSystem, TextTypeObject, TextTypeObjectWhisper, TextTypeObjectAnnouncement:
		p.Message = r.String()
	case TextTypeTranslation, TextTypePopup, TextTypeJukeboxPopup:
		p.Message = r.String()
		n := r.Count(r.Len())
		p.Parameters = wire.Slice[string](r, n)
		for i := range p.Parameters {
			p.Parameters[i] = r.String()
		}
		p.Queue = r.Bool()
	}
	p.XUID = r.String()
	p.PlatformChatID = r.String()
	if p.FilteredMessage.Set = r.Bool(); p.FilteredMessage.Set {
		p.FilteredMessage.Val = r.String()
	}
}

// ResourcePackClientResponsePacket answers the resource packs a server
// offers.
type ResourcePackClientResponsePacket struct {
	Response        uint32
	PacksToDownload []string
}

func (*ResourcePackClientResponsePacket) ID() uint32 { return 8 }

// packResponses names the responses: the name follows the number on the
// wire.
var packResponses = [...]string{"cancel", "downloading", "downloadingfinished", "resourcepackstackfinished"}

// packResponseSendPacks asks for the packs to download.
const packResponseSendPacks = 1

func (p *ResourcePackClientResponsePacket) Encode(w *wire.Writer) {
	w.Varuint32(p.Response)
	if p.Response >= uint32(len(packResponses)) {
		panic("v2259: unknown resource pack response")
	}
	w.String(packResponses[p.Response])
	if p.Response == packResponseSendPacks {
		w.Varuint32(uint32(len(p.PacksToDownload)))
		for _, s := range p.PacksToDownload {
			w.String(s)
		}
	}
}

func (p *ResourcePackClientResponsePacket) Decode(r *wire.Reader) {
	p.Response = r.Varuint32()
	if p.Response >= uint32(len(packResponses)) {
		r.Failf("v2259: resource pack response %d", p.Response)
		return
	}
	// The name repeats the response.
	_ = r.String()
	if p.Response == packResponseSendPacks {
		n := r.Count(r.Len())
		p.PacksToDownload = wire.Slice[string](r, n)
		for i := range p.PacksToDownload {
			p.PacksToDownload[i] = r.String()
		}
	}
}

// ItemDescriptor describes an item of a recipe: one of the *ItemDescriptor
// types.
type ItemDescriptor interface {
	Encode(w *wire.Writer)
	Decode(r *wire.Reader)
}

// ItemDescriptorCount is an item a recipe takes, with its count.
type ItemDescriptorCount struct {
	Descriptor ItemDescriptor
	Count      int32
}

// itemDescriptorAux is the metadata sent after an invalid or tag
// descriptor: any.
const itemDescriptorAux = 32767

func writeItemDescriptorCount(w *wire.Writer, x *ItemDescriptorCount) {
	switch d := x.Descriptor.(type) {
	case nil, *InvalidItemDescriptor:
		w.Varuint32(0)
		w.Varint32(itemDescriptorAux)
	case *DefaultItemDescriptor:
		w.Varuint32(1)
		w.String("name")
		d.Encode(w)
	case *MoLangItemDescriptor:
		w.Varuint32(1)
		w.String("tags")
		w.String(d.Expression)
		w.Varint32(itemDescriptorAux)
	case *ItemTagItemDescriptor:
		w.Varuint32(1)
		w.String("item_tag")
		d.Encode(w)
		w.Varint32(itemDescriptorAux)
	default:
		panic("v2259: item descriptor of no type")
	}
	w.Varint32(x.Count)
}

func readItemDescriptorCount(r *wire.Reader, x *ItemDescriptorCount) {
	switch variant := r.Varuint32(); variant {
	case 0:
		x.Descriptor = &InvalidItemDescriptor{}
		r.Varint32()
	case 1:
		switch name := r.String(); name {
		case "name":
			d := &DefaultItemDescriptor{}
			d.Decode(r)
			x.Descriptor = d
		case "tags":
			d := &MoLangItemDescriptor{}
			d.Expression = r.String()
			r.Varint32()
			x.Descriptor = d
		case "item_tag":
			d := &ItemTagItemDescriptor{}
			d.Decode(r)
			r.Varint32()
			x.Descriptor = d
		default:
			r.Failf("v2259: item descriptor %s", wire.Quote(name))
			return
		}
	default:
		r.Failf("v2259: item descriptor variant %d", variant)
		return
	}
	x.Count = r.Varint32()
}

func (x *ItemDescriptorCount) Encode(w *wire.Writer) { writeItemDescriptorCount(w, x) }
func (x *ItemDescriptorCount) Decode(r *wire.Reader) { readItemDescriptorCount(r, x) }

// RecipeIngredient is an item a client names in a recipe-book craft
// (AutoCraftRecipeStackRequestAction), with its count. It is written
// unlike the ItemDescriptorCount of CraftingData: the variant of the
// descriptor, the type of the descriptor again as a byte, its data, then the
// count as an uint16. BDS 1.26.52.3 takes this form and disconnects a client
// that sends the CraftingData form.
type RecipeIngredient struct {
	Descriptor ItemDescriptor
	Count      uint16
}

// Types of the descriptor of a RecipeIngredient.
const (
	recipeIngredientEmpty uint8 = iota
	recipeIngredientName
	recipeIngredientMoLang
	recipeIngredientTag
)

func (x *RecipeIngredient) Encode(w *wire.Writer) {
	var t uint8
	switch x.Descriptor.(type) {
	case nil, *InvalidItemDescriptor:
		t = recipeIngredientEmpty
	case *DefaultItemDescriptor:
		t = recipeIngredientName
	case *MoLangItemDescriptor:
		t = recipeIngredientMoLang
	case *ItemTagItemDescriptor:
		t = recipeIngredientTag
	default:
		panic("v2259: recipe ingredient of no type")
	}
	w.Varuint32(uint32(t))
	w.Uint8(t)
	if x.Descriptor != nil {
		x.Descriptor.Encode(w)
	}
	w.Uint16(x.Count)
}

func (x *RecipeIngredient) Decode(r *wire.Reader) {
	variant := r.Varuint32()
	if t := r.Uint8(); r.Err() == nil && uint32(t) != variant {
		r.Failf("v2259: recipe ingredient variant %d of type %d", variant, t)
		return
	}
	switch variant {
	case uint32(recipeIngredientEmpty):
		x.Descriptor = &InvalidItemDescriptor{}
	case uint32(recipeIngredientName):
		x.Descriptor = &DefaultItemDescriptor{}
	case uint32(recipeIngredientMoLang):
		x.Descriptor = &MoLangItemDescriptor{}
	case uint32(recipeIngredientTag):
		x.Descriptor = &ItemTagItemDescriptor{}
	default:
		r.Failf("v2259: recipe ingredient variant %d", variant)
		return
	}
	x.Descriptor.Decode(r)
	x.Count = r.Uint16()
}

// Versions of the data of an ItemEntry.
const (
	ItemEntryVersionLegacy int32 = iota
	ItemEntryVersionDataDriven
	ItemEntryVersionNone
)

// Generators of a world or a dimension.
const (
	GeneratorLegacy int32 = iota
	GeneratorOverworld
	GeneratorFlat
	GeneratorNether
	GeneratorEnd
	GeneratorVoid
)

// Permission levels of a player.
const (
	PermissionLevelVisitor uint8 = iota
	PermissionLevelMember
	PermissionLevelOperator
	PermissionLevelCustom
)

// Optional is the easing of a key frame of a camera spline, if it has
// one: an easing type, which goes as its name, as one of the type
// easingType names. protoimport names it after gophertunnel's
// Optional[string], in which the name goes.
type Optional proto.Optional[int32]

func (x *Optional) Encode(w *wire.Writer) {
	w.Bool(x.Set)
	if x.Set {
		w.String(easingTypeName(int64(x.Val)))
	}
}

func (x *Optional) Decode(r *wire.Reader) {
	if x.Set = r.Bool(); x.Set {
		x.Val = int32(easingTypeValue(r, r.String()))
	}
}

// DisconnectPacket disconnects a client from the server.
type DisconnectPacket struct {
	Reason                  int32
	HideDisconnectionScreen bool
	Message                 string
	FilteredMessage         string
}

func (*DisconnectPacket) ID() uint32 { return 5 }

func (p *DisconnectPacket) Encode(w *wire.Writer) {
	w.Varint32(p.Reason)
	var sel uint32
	if p.HideDisconnectionScreen {
		sel = 1
	}
	w.Varuint32(sel)
	if !p.HideDisconnectionScreen {
		w.String(p.Message)
		w.String(p.FilteredMessage)
	}
}

func (p *DisconnectPacket) Decode(r *wire.Reader) {
	p.Reason = r.Varint32()
	p.HideDisconnectionScreen = r.Varuint32() != 0
	if !p.HideDisconnectionScreen {
		p.Message = r.String()
		p.FilteredMessage = r.String()
	}
}
