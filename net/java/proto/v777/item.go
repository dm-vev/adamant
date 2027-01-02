package v777

import (
	"errors"
	"fmt"

	"github.com/dm-vev/adamant/net/java"
)

// EnchantmentEntry represents an enchantment registry ID and level.
type EnchantmentEntry struct {
	ID    int32
	Level int32
}

// MobEffectDetails holds potion effect parameters and optional hidden fallback effect.
type MobEffectDetails struct {
	Amplifier     int32
	Duration      int32
	Ambient       bool
	ShowParticles bool
	ShowIcon      bool
	Hidden        *MobEffectDetails
}

func (d MobEffectDetails) encode(w *java.Writer) {
	w.VarInt(d.Amplifier)
	w.VarInt(d.Duration)
	w.Bool(d.Ambient)
	w.Bool(d.ShowParticles)
	w.Bool(d.ShowIcon)
	w.Bool(d.Hidden != nil)
	if d.Hidden != nil {
		d.Hidden.encode(w)
	}
}

func decodeMobEffectDetails(r *java.Reader, depth int) MobEffectDetails {
	if depth > 16 {
		r.Failf("v777: mob effect hidden recursion depth exceeded")
		return MobEffectDetails{}
	}
	d := MobEffectDetails{
		Amplifier:     r.VarInt(),
		Duration:      r.VarInt(),
		Ambient:       r.Bool(),
		ShowParticles: r.Bool(),
		ShowIcon:      r.Bool(),
	}
	if r.Bool() && r.Err() == nil {
		sub := decodeMobEffectDetails(r, depth+1)
		d.Hidden = &sub
	}
	return d
}

// MobEffectInstance holds a MobEffect holder ID and its details.
type MobEffectInstance struct {
	EffectID int32
	Details  MobEffectDetails
}

func (m MobEffectInstance) encode(w *java.Writer) {
	w.VarInt(m.EffectID)
	m.Details.encode(w)
}

func decodeMobEffectInstance(r *java.Reader) MobEffectInstance {
	return MobEffectInstance{
		EffectID: r.VarInt(),
		Details:  decodeMobEffectDetails(r, 0),
	}
}

// PotionContents is the payload of DataComponents.POTION_CONTENTS (53).
type PotionContents struct {
	Potion        java.Optional[int32]
	CustomColor   java.Optional[int32]
	CustomEffects []MobEffectInstance
	CustomName    java.Optional[string]
}

func (p PotionContents) encode(w *java.Writer) {
	java.WriteOptional(w, p.Potion, (*java.Writer).VarInt)
	java.WriteOptional(w, p.CustomColor, (*java.Writer).Int32)
	java.WriteSlice(w, p.CustomEffects, func(w *java.Writer, e MobEffectInstance) {
		e.encode(w)
	})
	java.WriteOptional(w, p.CustomName, (*java.Writer).String)
}

func decodePotionContents(r *java.Reader) PotionContents {
	return PotionContents{
		Potion:        java.ReadOptional(r, (*java.Reader).VarInt),
		CustomColor:   java.ReadOptional(r, (*java.Reader).Int32),
		CustomEffects: java.ReadSlice(r, 256, decodeMobEffectInstance),
		CustomName:    java.ReadOptional(r, (*java.Reader).String),
	}
}

// TooltipDisplay is the payload of DataComponents.TOOLTIP_DISPLAY (18).
type TooltipDisplay struct {
	HideTooltip      bool
	HiddenComponents []int32
}

func (t TooltipDisplay) encode(w *java.Writer) {
	w.Bool(t.HideTooltip)
	java.WriteSlice(w, t.HiddenComponents, (*java.Writer).VarInt)
}

func decodeTooltipDisplay(r *java.Reader) TooltipDisplay {
	return TooltipDisplay{
		HideTooltip:      r.Bool(),
		HiddenComponents: java.ReadSlice(r, 256, (*java.Reader).VarInt),
	}
}

// FilterableString pairs a raw string with an optional filtered variant.
type FilterableString struct {
	Raw      string
	Filtered java.Optional[string]
}

func (f FilterableString) encode(w *java.Writer) {
	w.String(f.Raw)
	java.WriteOptional(w, f.Filtered, (*java.Writer).String)
}

func decodeFilterableString(r *java.Reader, maxChars int) FilterableString {
	return FilterableString{
		Raw:      r.StringMax(maxChars),
		Filtered: java.ReadOptional(r, func(r *java.Reader) string { return r.StringMax(maxChars) }),
	}
}

// FilterableNBT pairs a raw NBT text component with an optional filtered variant.
type FilterableNBT struct {
	Raw      any
	Filtered java.Optional[any]
}

func (f FilterableNBT) encode(w *java.Writer) {
	_ = w.NetworkNBT(f.Raw)
	java.WriteOptional(w, f.Filtered, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
}

func decodeFilterableNBT(r *java.Reader) FilterableNBT {
	return FilterableNBT{
		Raw:      r.NetworkNBT(),
		Filtered: java.ReadOptional(r, func(r *java.Reader) any { return r.NetworkNBT() }),
	}
}

// WritableBookContent is the payload of DataComponents.WRITABLE_BOOK_CONTENT (56).
type WritableBookContent struct {
	Pages []FilterableString
}

func (b WritableBookContent) encode(w *java.Writer) {
	java.WriteSlice(w, b.Pages, func(w *java.Writer, p FilterableString) { p.encode(w) })
}

func decodeWritableBookContent(r *java.Reader) WritableBookContent {
	return WritableBookContent{
		Pages: java.ReadSlice(r, 100, func(r *java.Reader) FilterableString {
			return decodeFilterableString(r, 1024)
		}),
	}
}

// WrittenBookContent is the payload of DataComponents.WRITTEN_BOOK_CONTENT (57).
type WrittenBookContent struct {
	Title      FilterableString
	Author     string
	Generation int32
	Pages      []FilterableNBT
	Resolved   bool
}

func (b WrittenBookContent) encode(w *java.Writer) {
	b.Title.encode(w)
	w.String(b.Author)
	w.VarInt(b.Generation)
	java.WriteSlice(w, b.Pages, func(w *java.Writer, p FilterableNBT) { p.encode(w) })
	w.Bool(b.Resolved)
}

func decodeWrittenBookContent(r *java.Reader) WrittenBookContent {
	return WrittenBookContent{
		Title:      decodeFilterableString(r, 32),
		Author:     r.String(),
		Generation: r.VarInt(),
		Pages:      java.ReadSlice(r, 100, decodeFilterableNBT),
		Resolved:   r.Bool(),
	}
}

// DataComponent holds a single typed or delimited DataComponentPatch entry.
type DataComponent struct {
	TypeID int32
	Value  any
	Raw    []byte
}

func encodeEnchantments(w *java.Writer, entries []EnchantmentEntry) {
	java.WriteSlice(w, entries, func(w *java.Writer, e EnchantmentEntry) {
		w.VarInt(e.ID)
		w.VarInt(e.Level)
	})
}

func decodeEnchantments(r *java.Reader) []EnchantmentEntry {
	return java.ReadSlice(r, 256, func(r *java.Reader) EnchantmentEntry {
		return EnchantmentEntry{ID: r.VarInt(), Level: r.VarInt()}
	})
}

func mapIDOrSelf(id int32, fn func(int32) int32) int32 {
	if fn != nil {
		return fn(id)
	}
	return id
}

func asComponentSlice[T any](w *java.Writer, v any, name string) []T {
	if v == nil {
		return nil
	}
	s, ok := v.([]T)
	if !ok {
		w.Fail(fmt.Errorf("v777: expected %s slice, got %T", name, v))
		return nil
	}
	return s
}

func asTyped[T any](w *java.Writer, v any, name string) (T, bool) {
	val, ok := v.(T)
	if !ok {
		w.Fail(fmt.Errorf("v777: expected %s (%T), got %T", name, val, v))
		return val, false
	}
	return val, true
}

const (
	maxBundleDepth = 4
	maxBundleItems = 256
)

// ErrMaxBundleDepth is returned when decoding nested minecraft:bundle_contents
// exceeds maxBundleDepth levels.
var ErrMaxBundleDepth = errors.New("v777: bundle_contents recursion depth exceeded")

func encodeComponentValue(w *java.Writer, id int32, val any, raw []byte, mapComp func(int32) int32, depth int) {
	if raw != nil && val == nil {
		w.Bytes(raw)
		return
	}
	switch mapIDOrSelf(id, mapComp) {
	case ComponentMaxDamage, ComponentDamage, ComponentMapID:
		w.VarInt(asInt32(w, val))
	case ComponentUnbreakable:
		// Empty unit payload.
	case ComponentCustomName, ComponentItemName:
		_ = w.NetworkNBT(val)
	case ComponentLore:
		lore := asComponentSlice[any](w, val, "lore")
		java.WriteSlice(w, lore, func(w *java.Writer, line any) { _ = w.NetworkNBT(line) })
	case ComponentEnchantments, ComponentStoredEnchantments:
		list := asComponentSlice[EnchantmentEntry](w, val, "enchantments")
		encodeEnchantments(w, list)
	case ComponentTooltipDisplay:
		if td, ok := asTyped[TooltipDisplay](w, val, "TooltipDisplay"); ok {
			td.encode(w)
		}
	case ComponentDyedColor:
		w.Int32(asInt32(w, val))
	case ComponentChargedProjectiles:
		items := asComponentSlice[ItemStack](w, val, "charged_projectiles")
		encodeBundleContents(w, items, mapComp, depth)
	case ComponentBundleContents:
		items := asComponentSlice[ItemStack](w, val, "bundle_contents")
		encodeBundleContents(w, items, mapComp, depth)
	case ComponentPotionContents:
		if pc, ok := asTyped[PotionContents](w, val, "PotionContents"); ok {
			pc.encode(w)
		}
	case ComponentWritableBookContent:
		if bc, ok := asTyped[WritableBookContent](w, val, "WritableBookContent"); ok {
			bc.encode(w)
		}
	case ComponentWrittenBookContent:
		if bc, ok := asTyped[WrittenBookContent](w, val, "WrittenBookContent"); ok {
			bc.encode(w)
		}
	default:
		if raw != nil {
			w.Bytes(raw)
			return
		}
		w.Fail(fmt.Errorf("v777: unsupported data component %d without raw payload", id))
	}
}

func encodeBundleContents(w *java.Writer, items []ItemStack, mapComp func(int32) int32, depth int) {
	if depth >= maxBundleDepth {
		w.Fail(ErrMaxBundleDepth)
		return
	}
	java.WriteSlice(w, items, func(w *java.Writer, s ItemStack) {
		encodeItemStackTemplateWith(w, s, mapComp, depth+1)
	})
}

func decodeBundleContents(r *java.Reader, mapComp func(int32) int32, depth int) []ItemStack {
	if depth >= maxBundleDepth {
		r.Fail(ErrMaxBundleDepth)
		return nil
	}
	return java.ReadSlice(r, maxBundleItems, func(r *java.Reader) ItemStack {
		return decodeItemStackTemplateWith(r, mapComp, depth+1)
	})
}

func asInt32(w *java.Writer, v any) int32 {
	switch n := v.(type) {
	case int32:
		return n
	case int:
		return int32(n)
	default:
		w.Fail(fmt.Errorf("v777: expected int32 component value, got %T", v))
		return 0
	}
}

func decodeKnownComponentValue(r *java.Reader, id int32, mapComp func(int32) int32, depth int) (any, bool) {
	switch mapIDOrSelf(id, mapComp) {
	case ComponentMaxDamage, ComponentDamage, ComponentMapID:
		return r.VarInt(), true
	case ComponentUnbreakable:
		return struct{}{}, true
	case ComponentCustomName, ComponentItemName:
		return r.NetworkNBT(), true
	case ComponentLore:
		return java.ReadSlice(r, 256, func(r *java.Reader) any { return r.NetworkNBT() }), true
	case ComponentEnchantments, ComponentStoredEnchantments:
		return decodeEnchantments(r), true
	case ComponentTooltipDisplay:
		return decodeTooltipDisplay(r), true
	case ComponentDyedColor:
		return r.Int32(), true
	case ComponentChargedProjectiles, ComponentBundleContents:
		return decodeBundleContents(r, mapComp, depth), true
	case ComponentPotionContents:
		return decodePotionContents(r), true
	case ComponentWritableBookContent:
		return decodeWritableBookContent(r), true
	case ComponentWrittenBookContent:
		return decodeWrittenBookContent(r), true
	default:
		return nil, false
	}
}

// EncodeDataComponentValueWith encodes a single DataComponent value using an
// optional component-ID mapper into w.
func EncodeDataComponentValueWith(w *java.Writer, c DataComponent, mapComp func(int32) int32) {
	encodeComponentValue(w, c.TypeID, c.Value, c.Raw, mapComp, 0)
}

func decodeComponent(r *java.Reader, id int32, delimited bool, mapComp func(int32) int32, depth int) DataComponent {
	if !delimited {
		v, ok := decodeKnownComponentValue(r, id, mapComp, depth)
		if !ok {
			r.Failf("v777: unknown non-delimited data component %d", id)
			return DataComponent{TypeID: id}
		}
		return DataComponent{TypeID: id, Value: v}
	}
	raw := r.ByteArray()
	if r.Err() != nil {
		return DataComponent{TypeID: id}
	}
	sub := r.SubReader(raw)
	if v, ok := decodeKnownComponentValue(sub, id, mapComp, depth); ok {
		if sub.Err() != nil {
			r.Fail(sub.Err())
			return DataComponent{TypeID: id}
		}
		if sub.Len() != 0 {
			r.Failf("v777: %d trailing bytes in data component %d", sub.Len(), id)
			return DataComponent{TypeID: id}
		}
		return DataComponent{TypeID: id, Value: v}
	}
	return DataComponent{TypeID: id, Raw: raw}
}

// DataComponentPatch encodes added and removed item data components.
type DataComponentPatch struct {
	Added   []DataComponent
	Removed []int32
}

func (p DataComponentPatch) encode(w *java.Writer, delimited bool) {
	p.encodeWith(w, delimited, nil)
}

func (p DataComponentPatch) encodeWith(w *java.Writer, delimited bool, mapComp func(int32) int32) {
	p.encodeWithDepth(w, delimited, mapComp, 0)
}

func (p DataComponentPatch) encodeWithDepth(w *java.Writer, delimited bool, mapComp func(int32) int32, depth int) {
	w.VarInt(int32(len(p.Added)))
	w.VarInt(int32(len(p.Removed)))
	for _, c := range p.Added {
		w.VarInt(c.TypeID)
		if delimited {
			var sub java.Writer
			encodeComponentValue(&sub, c.TypeID, c.Value, c.Raw, mapComp, depth)
			if sub.Err() != nil {
				w.Fail(sub.Err())
				return
			}
			w.ByteArray(sub.B)
		} else {
			encodeComponentValue(w, c.TypeID, c.Value, c.Raw, mapComp, depth)
		}
	}
	for _, id := range p.Removed {
		w.VarInt(id)
	}
}

func decodeDataComponentPatch(r *java.Reader, delimited bool) DataComponentPatch {
	return decodeDataComponentPatchWith(r, delimited, nil)
}

func decodeDataComponentPatchWith(r *java.Reader, delimited bool, mapComp func(int32) int32) DataComponentPatch {
	return decodeDataComponentPatchWithDepth(r, delimited, mapComp, 0)
}

func decodeDataComponentPatchWithDepth(r *java.Reader, delimited bool, mapComp func(int32) int32, depth int) DataComponentPatch {
	addedCount := r.Count(256)
	removedCount := r.Count(256)
	if r.Err() != nil {
		return DataComponentPatch{}
	}
	var added []DataComponent
	if addedCount > 0 {
		added = make([]DataComponent, addedCount)
		for i := range added {
			added[i] = decodeComponent(r, r.VarInt(), delimited, mapComp, depth)
			if r.Err() != nil {
				return DataComponentPatch{}
			}
		}
	}
	var removed []int32
	if removedCount > 0 {
		removed = make([]int32, removedCount)
		for i := range removed {
			removed[i] = r.VarInt()
		}
	}
	return DataComponentPatch{Added: added, Removed: removed}
}

// ItemStack represents an item stack in containers, equipment, entity metadata, and items.
// Count <= 0 represents an empty slot (encoded as single VarInt(0)).
type ItemStack struct {
	Count  int32
	ItemID int32
	Patch  DataComponentPatch
}

// EncodeItemStackTemplateWith encodes s using Java 26.1+ ItemStackTemplate.STREAM_CODEC
// wire layout (VarInt ItemID, VarInt Count, non-delimited DataComponentPatch).
// Count must be positive (empty stacks are invalid in ItemStackTemplate).
func EncodeItemStackTemplateWith(w *java.Writer, s ItemStack, mapComp func(int32) int32) {
	encodeItemStackTemplateWith(w, s, mapComp, 0)
}

func encodeItemStackTemplateWith(w *java.Writer, s ItemStack, mapComp func(int32) int32, depth int) {
	if s.Count <= 0 {
		w.Fail(fmt.Errorf("v777: item stack template count must be positive, got %d", s.Count))
		return
	}
	w.VarInt(s.ItemID)
	w.VarInt(s.Count)
	s.Patch.encodeWithDepth(w, false, mapComp, depth)
}

// DecodeItemStackTemplateWith decodes a Java 26.1+ ItemStackTemplate.
func DecodeItemStackTemplateWith(r *java.Reader, mapComp func(int32) int32) ItemStack {
	return decodeItemStackTemplateWith(r, mapComp, 0)
}

func decodeItemStackTemplateWith(r *java.Reader, mapComp func(int32) int32, depth int) ItemStack {
	itemID := r.VarInt()
	count := r.VarInt()
	if r.Err() != nil {
		return ItemStack{}
	}
	if count <= 0 {
		r.Failf("v777: item stack template count must be positive, got %d", count)
		return ItemStack{}
	}
	return ItemStack{
		ItemID: itemID,
		Count:  count,
		Patch:  decodeDataComponentPatchWithDepth(r, false, mapComp, depth),
	}
}

// EncodeItemStackWith encodes s using an optional component-ID mapper to
// translate wire component IDs into canonical v777 component IDs for payload layout.
func EncodeItemStackWith(w *java.Writer, s ItemStack, delimited bool, mapComp func(int32) int32) {
	if s.Count <= 0 {
		w.VarInt(0)
		return
	}
	w.VarInt(s.Count)
	w.VarInt(s.ItemID)
	s.Patch.encodeWith(w, delimited, mapComp)
}

// DecodeItemStackWith decodes an ItemStack using an optional component-ID mapper.
func DecodeItemStackWith(r *java.Reader, delimited bool, mapComp func(int32) int32) ItemStack {
	count := r.VarInt()
	if r.Err() != nil {
		return ItemStack{}
	}
	if count < 0 {
		r.Failf("v777: negative item stack count %d", count)
		return ItemStack{}
	}
	if count == 0 {
		return ItemStack{}
	}
	return ItemStack{
		Count:  count,
		ItemID: r.VarInt(),
		Patch:  decodeDataComponentPatchWith(r, delimited, mapComp),
	}
}

func (s ItemStack) encode(w *java.Writer, delimited bool) {
	EncodeItemStackWith(w, s, delimited, nil)
}

func decodeItemStack(r *java.Reader, delimited bool) ItemStack {
	return DecodeItemStackWith(r, delimited, nil)
}

// HashedComponent is a single added component CRC32C digest inside HashedStack.
type HashedComponent struct {
	TypeID int32
	CRC32C int32
}

// HashedStack is used in PlayC2SContainerClick (0x12) for slot validation.
type HashedStack struct {
	Present bool
	ItemID  int32
	Count   int32
	Added   []HashedComponent
	Removed []int32
}

func (h HashedStack) encode(w *java.Writer) {
	w.Bool(h.Present)
	if !h.Present {
		return
	}
	w.VarInt(h.ItemID)
	w.VarInt(h.Count)
	java.WriteSlice(w, h.Added, func(w *java.Writer, c HashedComponent) {
		w.VarInt(c.TypeID)
		w.Int32(c.CRC32C)
	})
	java.WriteSlice(w, h.Removed, (*java.Writer).VarInt)
}

func decodeHashedStack(r *java.Reader) HashedStack {
	if !r.Bool() || r.Err() != nil {
		return HashedStack{}
	}
	return HashedStack{
		Present: true,
		ItemID:  r.VarInt(),
		Count:   r.VarInt(),
		Added: java.ReadSlice(r, 256, func(r *java.Reader) HashedComponent {
			return HashedComponent{TypeID: r.VarInt(), CRC32C: r.Int32()}
		}),
		Removed: java.ReadSlice(r, 256, (*java.Reader).VarInt),
	}
}

// ItemCost encodes ItemCost.STREAM_CODEC used by MerchantOffer.
type ItemCost struct {
	ItemID     int32
	Count      int32
	Components []DataComponent
}

// EncodeItemCostWith encodes c using an optional component-ID mapper.
func EncodeItemCostWith(w *java.Writer, c ItemCost, mapComp func(int32) int32) {
	w.VarInt(c.ItemID)
	w.VarInt(c.Count)
	java.WriteSlice(w, c.Components, func(w *java.Writer, comp DataComponent) {
		w.VarInt(comp.TypeID)
		encodeComponentValue(w, comp.TypeID, comp.Value, comp.Raw, mapComp, 0)
	})
}

func (c ItemCost) encode(w *java.Writer) {
	EncodeItemCostWith(w, c, nil)
}

func decodeItemCost(r *java.Reader) ItemCost {
	return ItemCost{
		ItemID: r.VarInt(),
		Count:  r.VarInt(),
		Components: java.ReadSlice(r, 256, func(r *java.Reader) DataComponent {
			return decodeComponent(r, r.VarInt(), false, nil, 0)
		}),
	}
}

// MerchantOffer encodes MerchantOffer.STREAM_CODEC in PlayS2CMerchantOffers (0x35).
type MerchantOffer struct {
	CostA            ItemCost
	Result           ItemStack
	CostB            java.Optional[ItemCost]
	OutOfStock       bool
	Uses             int32
	MaxUses          int32
	XP               int32
	SpecialPriceDiff int32
	PriceMultiplier  float32
	Demand           int32
}

// EncodeMerchantOfferWith encodes m using an optional component-ID mapper.
func EncodeMerchantOfferWith(w *java.Writer, m MerchantOffer, mapComp func(int32) int32) {
	EncodeItemCostWith(w, m.CostA, mapComp)
	EncodeItemStackWith(w, m.Result, false, mapComp)
	java.WriteOptional(w, m.CostB, func(w *java.Writer, c ItemCost) { EncodeItemCostWith(w, c, mapComp) })
	w.Bool(m.OutOfStock)
	w.Int32(m.Uses)
	w.Int32(m.MaxUses)
	w.Int32(m.XP)
	w.Int32(m.SpecialPriceDiff)
	w.Float32(m.PriceMultiplier)
	w.Int32(m.Demand)
}

func (m MerchantOffer) encode(w *java.Writer) {
	EncodeMerchantOfferWith(w, m, nil)
}

func decodeMerchantOffer(r *java.Reader) MerchantOffer {
	return MerchantOffer{
		CostA:            decodeItemCost(r),
		Result:           decodeItemStack(r, false),
		CostB:            java.ReadOptional(r, decodeItemCost),
		OutOfStock:       r.Bool(),
		Uses:             r.Int32(),
		MaxUses:          r.Int32(),
		XP:               r.Int32(),
		SpecialPriceDiff: r.Int32(),
		PriceMultiplier:  r.Float32(),
		Demand:           r.Int32(),
	}
}

// ParticleOptions encodes ParticleTypes.STREAM_CODEC for all 26.3 particle types (0..127).
type ParticleOptions struct {
	TypeID           int32
	BlockState       int32
	WaterBlocks      int32
	BurstImpulseBase float32
	Power            float32
	Color            int32
	ToColor          int32
	Scale            float32
	Roll             float32
	Item             ItemStack
	VibrationPosType int32
	VibrationPos     java.Position
	VibrationEntity  int32
	VibrationYOffset float32
	ArrivalInTicks   int32
	TrailTarget      Vec3
	TrailDuration    int32
	Delay            int32
}

// EncodeParticleOptionsWith encodes p using optional particle-type and component-ID mappers.
func EncodeParticleOptionsWith(w *java.Writer, p ParticleOptions, mapParticle, mapComp func(int32) int32) {
	w.VarInt(p.TypeID)
	switch mapIDOrSelf(p.TypeID, mapParticle) {
	case 1, 2, 36, 121, 125:
		w.VarInt(p.BlockState)
	case 7, 10:
		w.Int32(p.WaterBlocks)
	case 8, 9:
		w.Int32(p.WaterBlocks)
		w.Float32(p.BurstImpulseBase)
	case 15:
		w.Float32(p.Power)
	case 21:
		w.Int32(p.Color)
		w.Float32(p.Scale)
	case 22:
		w.Int32(p.Color)
		w.Int32(p.ToColor)
		w.Float32(p.Scale)
	case 23, 56:
		w.Int32(p.Color)
		w.Float32(p.Power)
	case 28, 46, 52:
		w.Int32(p.Color)
	case 48:
		w.Float32(p.Roll)
	case 57:
		w.VarInt(p.Item.ItemID)
		w.VarInt(p.Item.Count)
		p.Item.Patch.encodeWith(w, false, mapComp)
	case 58:
		w.VarInt(p.VibrationPosType)
		if p.VibrationPosType == 0 {
			w.Position(p.VibrationPos)
		} else {
			w.VarInt(p.VibrationEntity)
			w.Float32(p.VibrationYOffset)
		}
		w.VarInt(p.ArrivalInTicks)
	case 59:
		p.TrailTarget.encode(w)
		w.Int32(p.Color)
		w.VarInt(p.TrailDuration)
	case 115:
		w.VarInt(p.Delay)
	}
}

// DecodeParticleOptionsWith decodes ParticleOptions using optional particle-type and component-ID mappers.
func DecodeParticleOptionsWith(r *java.Reader, mapParticle, mapComp func(int32) int32) ParticleOptions {
	p := ParticleOptions{TypeID: r.VarInt()}
	if r.Err() != nil {
		return p
	}
	switch mapIDOrSelf(p.TypeID, mapParticle) {
	case 1, 2, 36, 121, 125:
		p.BlockState = r.VarInt()
	case 7, 10:
		p.WaterBlocks = r.Int32()
	case 8, 9:
		p.WaterBlocks, p.BurstImpulseBase = r.Int32(), r.Float32()
	case 15:
		p.Power = r.Float32()
	case 21:
		p.Color, p.Scale = r.Int32(), r.Float32()
	case 22:
		p.Color, p.ToColor, p.Scale = r.Int32(), r.Int32(), r.Float32()
	case 23, 56:
		p.Color, p.Power = r.Int32(), r.Float32()
	case 28, 46, 52:
		p.Color = r.Int32()
	case 48:
		p.Roll = r.Float32()
	case 57:
		p.Item = ItemStack{
			ItemID: r.VarInt(),
			Count:  r.VarInt(),
			Patch:  decodeDataComponentPatchWith(r, false, mapComp),
		}
	case 58:
		p.VibrationPosType = r.VarInt()
		if p.VibrationPosType == 0 {
			p.VibrationPos = r.Position()
		} else {
			p.VibrationEntity, p.VibrationYOffset = r.VarInt(), r.Float32()
		}
		p.ArrivalInTicks = r.VarInt()
	case 59:
		p.TrailTarget, p.Color, p.TrailDuration = decodeVec3(r), r.Int32(), r.VarInt()
	case 115:
		p.Delay = r.VarInt()
	}
	return p
}

func (p ParticleOptions) encode(w *java.Writer) {
	EncodeParticleOptionsWith(w, p, nil, nil)
}

func decodeParticleOptions(r *java.Reader) ParticleOptions {
	return DecodeParticleOptionsWith(r, nil, nil)
}

// Vec3f is a single-precision 3D vector (12 bytes on the wire).
type Vec3f struct{ X, Y, Z float32 }

// Quaternion is a float32 xyzw orientation (16 bytes on the wire).
type Quaternion struct{ X, Y, Z, W float32 }

// EntityVillagerData holds VillagerData (Type, Profession, Level).
type EntityVillagerData struct {
	TypeID       int32
	ProfessionID int32
	Level        int32
}

// PaintingVariant is an inline PaintingVariant when Holder ID == 0.
type PaintingVariant struct {
	Width   int32
	Height  int32
	AssetID string
	Title   java.Optional[any]
	Author  java.Optional[any]
}

// PaintingVariantHolder encodes Holder<PaintingVariant> (0 = inline, >0 = id+1).
type PaintingVariantHolder struct {
	HasDirect bool
	ID        int32
	Direct    PaintingVariant
}

func (h PaintingVariantHolder) encode(w *java.Writer) {
	if h.HasDirect {
		w.VarInt(0)
		w.VarInt(h.Direct.Width)
		w.VarInt(h.Direct.Height)
		w.String(h.Direct.AssetID)
		java.WriteOptional(w, h.Direct.Title, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
		java.WriteOptional(w, h.Direct.Author, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
		return
	}
	w.VarInt(h.ID + 1)
}

func decodePaintingVariantHolder(r *java.Reader) PaintingVariantHolder {
	v := r.VarInt()
	if r.Err() != nil {
		return PaintingVariantHolder{}
	}
	if v == 0 {
		return PaintingVariantHolder{
			HasDirect: true,
			Direct: PaintingVariant{
				Width:   r.VarInt(),
				Height:  r.VarInt(),
				AssetID: r.String(),
				Title:   java.ReadOptional(r, (*java.Reader).NetworkNBT),
				Author:  java.ReadOptional(r, (*java.Reader).NetworkNBT),
			},
		}
	}
	return PaintingVariantHolder{ID: v - 1}
}

// PlayerSkinPatch encodes PlayerSkin.Patch.STREAM_CODEC inside ResolvableProfile.
type PlayerSkinPatch struct {
	Body   java.Optional[string]
	Cape   java.Optional[string]
	Elytra java.Optional[string]
	Slim   java.Optional[bool]
}

// ResolvableProfile encodes ResolvableProfile.STREAM_CODEC (EntityDataSerializer 41).
type ResolvableProfile struct {
	HasStatic    bool
	Static       GameProfile
	DynamicID    java.Optional[[16]byte]
	DynamicName  java.Optional[string]
	DynamicProps []ProfileProperty
	SkinPatch    PlayerSkinPatch
}

func (p ResolvableProfile) encode(w *java.Writer) {
	w.Bool(p.HasStatic)
	if p.HasStatic {
		p.Static.encode(w)
	} else {
		java.WriteOptional(w, p.DynamicName, (*java.Writer).String)
		java.WriteOptional(w, p.DynamicID, (*java.Writer).UUID)
		encodeProfileProperties(w, p.DynamicProps)
	}
	java.WriteOptional(w, p.SkinPatch.Body, (*java.Writer).String)
	java.WriteOptional(w, p.SkinPatch.Cape, (*java.Writer).String)
	java.WriteOptional(w, p.SkinPatch.Elytra, (*java.Writer).String)
	java.WriteOptional(w, p.SkinPatch.Slim, (*java.Writer).Bool)
}

func decodeResolvableProfile(r *java.Reader) ResolvableProfile {
	var out ResolvableProfile
	out.HasStatic = r.Bool()
	if out.HasStatic {
		out.Static = decodeGameProfile(r)
	} else {
		out.DynamicName = java.ReadOptional(r, (*java.Reader).String)
		out.DynamicID = java.ReadOptional(r, (*java.Reader).UUID)
		out.DynamicProps = decodeProfileProperties(r)
	}
	out.SkinPatch = PlayerSkinPatch{
		Body:   java.ReadOptional(r, (*java.Reader).String),
		Cape:   java.ReadOptional(r, (*java.Reader).String),
		Elytra: java.ReadOptional(r, (*java.Reader).String),
		Slim:   java.ReadOptional(r, (*java.Reader).Bool),
	}
	return out
}

// EntityDataEntry represents a single synched entity metadata item.
type EntityDataEntry struct {
	Index      uint8
	Serializer int32
	Value      any
}

func encodeEntityDataScalar(w *java.Writer, s int32, v any) bool {
	switch s {
	case SerByte:
		if b, ok := asTyped[byte](w, v, "SerByte"); ok {
			w.Byte(b)
		}
	case SerInt, SerDirection, SerBlockState, SerOptionalUnsignedInt,
		SerPose, SerCatVariant, SerCatSoundVariant, SerCowVariant,
		SerCowSoundVariant, SerWolfVariant, SerWolfSoundVariant, SerFrogVariant,
		SerPigVariant, SerPigSoundVariant, SerChickenVariant, SerChickenSoundVariant,
		SerZombieNautilusVariant, SerSnifferState, SerArmadilloState,
		SerCopperGolemState, SerWeatheringCopperState, SerHumanoidArm, SerDyeColor:
		if s == SerOptionalUnsignedInt {
			if opt, ok := asTyped[java.Optional[int32]](w, v, "SerOptionalUnsignedInt"); ok {
				WriteOptionalVarInt(w, opt)
			}
		} else {
			w.VarInt(asInt32(w, v))
		}
	case SerOptionalBlockState:
		if opt, ok := asTyped[java.Optional[int32]](w, v, "SerOptionalBlockState"); ok {
			if opt.Set {
				w.VarInt(opt.Val)
			} else {
				w.VarInt(0)
			}
		}
	case SerLong:
		if n, ok := asTyped[int64](w, v, "SerLong"); ok {
			w.VarLong(n)
		}
	case SerFloat:
		if f, ok := asTyped[float32](w, v, "SerFloat"); ok {
			w.Float32(f)
		}
	case SerString:
		if str, ok := asTyped[string](w, v, "SerString"); ok {
			w.String(str)
		}
	case SerBoolean:
		if b, ok := asTyped[bool](w, v, "SerBoolean"); ok {
			w.Bool(b)
		}
	default:
		return false
	}
	return true
}

// EncodeEntityDataEntryWith writes e using optional particle-type and component-ID mappers.
func EncodeEntityDataEntryWith(w *java.Writer, e EntityDataEntry, mapParticle, mapComp func(int32) int32) {
	w.Byte(e.Index)
	w.VarInt(e.Serializer)
	if encodeEntityDataScalar(w, e.Serializer, e.Value) {
		return
	}
	switch e.Serializer {
	case SerComponent:
		_ = w.NetworkNBT(e.Value)
	case SerOptionalComponent:
		if opt, ok := asTyped[java.Optional[any]](w, e.Value, "SerOptionalComponent"); ok {
			java.WriteOptional(w, opt, func(w *java.Writer, nbt any) { _ = w.NetworkNBT(nbt) })
		}
	case SerItemStack:
		if st, ok := asTyped[ItemStack](w, e.Value, "SerItemStack"); ok {
			EncodeItemStackWith(w, st, false, mapComp)
		}
	case SerRotations, SerVector3:
		if vec, ok := asTyped[Vec3f](w, e.Value, "Vec3f"); ok {
			w.Float32(vec.X)
			w.Float32(vec.Y)
			w.Float32(vec.Z)
		}
	case SerBlockPos:
		if pos, ok := asTyped[java.Position](w, e.Value, "SerBlockPos"); ok {
			w.Position(pos)
		}
	case SerOptionalBlockPos:
		if opt, ok := asTyped[java.Optional[java.Position]](w, e.Value, "SerOptionalBlockPos"); ok {
			java.WriteOptional(w, opt, (*java.Writer).Position)
		}
	case SerOptionalLivingEntityRef:
		if opt, ok := asTyped[java.Optional[[16]byte]](w, e.Value, "SerOptionalLivingEntityRef"); ok {
			java.WriteOptional(w, opt, (*java.Writer).UUID)
		}
	case SerParticle:
		if p, ok := asTyped[ParticleOptions](w, e.Value, "SerParticle"); ok {
			EncodeParticleOptionsWith(w, p, mapParticle, mapComp)
		}
	case SerParticles:
		list := asComponentSlice[ParticleOptions](w, e.Value, "SerParticles")
		java.WriteSlice(w, list, func(w *java.Writer, p ParticleOptions) {
			EncodeParticleOptionsWith(w, p, mapParticle, mapComp)
		})
	case SerVillagerData:
		if vd, ok := asTyped[EntityVillagerData](w, e.Value, "SerVillagerData"); ok {
			w.VarInt(vd.TypeID)
			w.VarInt(vd.ProfessionID)
			w.VarInt(vd.Level)
		}
	case SerOptionalGlobalPos:
		if opt, ok := asTyped[java.Optional[GlobalPos]](w, e.Value, "SerOptionalGlobalPos"); ok {
			java.WriteOptional(w, opt, func(w *java.Writer, g GlobalPos) { g.encode(w) })
		}
	case SerPaintingVariant:
		if pv, ok := asTyped[PaintingVariantHolder](w, e.Value, "SerPaintingVariant"); ok {
			pv.encode(w)
		}
	case SerQuaternion:
		if q, ok := asTyped[Quaternion](w, e.Value, "SerQuaternion"); ok {
			w.Float32(q.X)
			w.Float32(q.Y)
			w.Float32(q.Z)
			w.Float32(q.W)
		}
	case SerResolvableProfile:
		if rp, ok := asTyped[ResolvableProfile](w, e.Value, "SerResolvableProfile"); ok {
			rp.encode(w)
		}
	default:
		w.Fail(fmt.Errorf("v777: unknown entity data serializer %d", e.Serializer))
	}
}

func (e EntityDataEntry) encode(w *java.Writer) {
	EncodeEntityDataEntryWith(w, e, nil, nil)
}

func decodeEntityDataScalar(r *java.Reader, s int32) (any, bool) {
	switch s {
	case SerByte:
		return r.Byte(), true
	case SerOptionalUnsignedInt:
		return ReadOptionalVarInt(r), true
	case SerOptionalBlockState:
		v := r.VarInt()
		if v == 0 {
			return java.None[int32](), true
		}
		return java.Some(v), true
	case SerInt, SerDirection, SerBlockState, SerPose,
		SerCatVariant, SerCatSoundVariant, SerCowVariant, SerCowSoundVariant,
		SerWolfVariant, SerWolfSoundVariant, SerFrogVariant, SerPigVariant,
		SerPigSoundVariant, SerChickenVariant, SerChickenSoundVariant,
		SerZombieNautilusVariant, SerSnifferState, SerArmadilloState,
		SerCopperGolemState, SerWeatheringCopperState, SerHumanoidArm, SerDyeColor:
		return r.VarInt(), true
	case SerLong:
		return r.VarLong(), true
	case SerFloat:
		return r.Float32(), true
	case SerString:
		return r.String(), true
	case SerBoolean:
		return r.Bool(), true
	default:
		return nil, false
	}
}

func decodeEntityDataEntry(r *java.Reader, idx uint8) EntityDataEntry {
	s := r.VarInt()
	if r.Err() != nil {
		return EntityDataEntry{}
	}
	if v, ok := decodeEntityDataScalar(r, s); ok {
		return EntityDataEntry{Index: idx, Serializer: s, Value: v}
	}
	var v any
	switch s {
	case SerComponent:
		v = r.NetworkNBT()
	case SerOptionalComponent:
		v = java.ReadOptional(r, (*java.Reader).NetworkNBT)
	case SerItemStack:
		v = decodeItemStack(r, false)
	case SerRotations, SerVector3:
		v = Vec3f{X: r.Float32(), Y: r.Float32(), Z: r.Float32()}
	case SerBlockPos:
		v = r.Position()
	case SerOptionalBlockPos:
		v = java.ReadOptional(r, (*java.Reader).Position)
	case SerOptionalLivingEntityRef:
		v = java.ReadOptional(r, (*java.Reader).UUID)
	case SerParticle:
		v = decodeParticleOptions(r)
	case SerParticles:
		v = java.ReadSlice(r, 256, decodeParticleOptions)
	case SerVillagerData:
		v = EntityVillagerData{TypeID: r.VarInt(), ProfessionID: r.VarInt(), Level: r.VarInt()}
	case SerOptionalGlobalPos:
		v = java.ReadOptional(r, decodeGlobalPos)
	case SerPaintingVariant:
		v = decodePaintingVariantHolder(r)
	case SerQuaternion:
		v = Quaternion{X: r.Float32(), Y: r.Float32(), Z: r.Float32(), W: r.Float32()}
	case SerResolvableProfile:
		v = decodeResolvableProfile(r)
	default:
		r.Failf("v777: unknown entity data serializer %d", s)
	}
	return EntityDataEntry{Index: idx, Serializer: s, Value: v}
}
