package entity

import (
	"slices"

	"github.com/dm-vev/adamant/server/internal/nbtconv"
)

// javaAttribute ports an AttributeInstance: a base value and the modifiers
// that change it, kept as Java saves them in attributes.
type mobAttribute struct {
	ID        string
	Base      float64
	Modifiers []mobAttributeModifier
}

// javaAttributeModifier ports an AttributeModifier.
type mobAttributeModifier struct {
	ID        string
	Amount    float64
	Operation string
}

// value ports AttributeInstance.calculateValue, clamped to the range of the
// attribute.
func (a *mobAttribute) value(minValue, maxValue float64) float64 {
	v := a.Base
	for _, m := range a.Modifiers {
		if m.Operation == "add_value" {
			v += m.Amount
		}
	}
	added := v
	for _, m := range a.Modifiers {
		if m.Operation == "add_multiplied_base" {
			v += added * m.Amount
		}
	}
	for _, m := range a.Modifiers {
		if m.Operation == "add_multiplied_total" {
			v *= 1 + m.Amount
		}
	}
	return max(minValue, min(maxValue, v))
}

// modifier returns the amount of the modifier with the id passed, if the
// attribute has one.
func (a *mobAttribute) modifier(id string) (float64, bool) {
	for _, m := range a.Modifiers {
		if m.ID == id {
			return m.Amount, true
		}
	}
	return 0, false
}

// setModifier ports AttributeInstance.addOrReplacePermanentModifier.
func (a *mobAttribute) setModifier(id string, amount float64, operation string) {
	for i := range a.Modifiers {
		if a.Modifiers[i].ID == id {
			a.Modifiers[i] = mobAttributeModifier{ID: id, Amount: amount, Operation: operation}
			return
		}
	}
	a.Modifiers = append(a.Modifiers, mobAttributeModifier{ID: id, Amount: amount, Operation: operation})
}

// javaAttributes holds the Java attributes of a mob by their ids.
type mobAttributes map[string]*mobAttribute

// get returns the attribute with the id passed, with the base def if the
// mob has none yet.
func (m *mobAttributes) get(id string, def float64) *mobAttribute {
	if *m == nil {
		*m = mobAttributes{}
	}
	if a, ok := (*m)[id]; ok {
		return a
	}
	a := &mobAttribute{ID: id, Base: def}
	(*m)[id] = a
	return a
}

// decodeMobAttributes reads both decoded NBT lists and typed compound lists
// supplied directly by a structure. A missing list allows the caller to
// fall back to the attributes in the saved mob state.
func decodeMobAttributes(raw any) mobAttributes {
	var out mobAttributes
	switch list := raw.(type) {
	case []any:
		out = make(mobAttributes, len(list))
		for _, v := range list {
			entry, _ := v.(map[string]any)
			out.decodeAttribute(entry)
		}
	case []map[string]any:
		out = make(mobAttributes, len(list))
		for _, entry := range list {
			out.decodeAttribute(entry)
		}
	}
	return out
}

func (m mobAttributes) decodeAttribute(entry map[string]any) {
	id := nbtconv.String(entry, "id")
	if id == "" {
		return
	}
	a := &mobAttribute{ID: id, Base: nativeNBTNumber(entry["base"])}
	for _, v := range nbtconv.Slice(entry, "modifiers") {
		mod, ok := v.(map[string]any)
		if !ok {
			continue
		}
		a.Modifiers = append(a.Modifiers, mobAttributeModifier{
			ID:        nbtconv.String(mod, "id"),
			Amount:    nativeNBTNumber(mod["amount"]),
			Operation: nbtconv.String(mod, "operation"),
		})
	}
	m[id] = a
}

// encode writes the attributes as Java saves them.
func (m mobAttributes) encode() []any {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		a := m[id]
		entry := map[string]any{"id": id, "base": a.Base}
		if len(a.Modifiers) != 0 {
			mods := make([]any, 0, len(a.Modifiers))
			for _, mod := range a.Modifiers {
				mods = append(mods, map[string]any{"id": mod.ID, "amount": mod.Amount, "operation": mod.Operation})
			}
			entry["modifiers"] = mods
		}
		out = append(out, entry)
	}
	return out
}
