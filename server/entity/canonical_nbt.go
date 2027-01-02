package entity

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

type canonicalNBTConfig struct {
	typeOf world.EntityType
	data   map[string]any
	native map[string]any
}

func (c canonicalNBTConfig) Apply(data *world.EntityData) {
	source := world.CloneCanonicalEntityNBT(c.data)
	state := nativeMobExtraState(source)
	decoded := c.data
	id := c.typeOf.EncodeEntity()
	if c.native != nil || id == "minecraft:cat" || id == "minecraft:witch" {
		// Projected actors retain the Java payload as their extended state.
		// Fold a partial namespace into it once, including explicit zeroes.
		delete(source, "adamant:java")
		delete(source, "adamant:state")
		maps.Copy(source, state)
		data.NativeNBT = cloneNativeMobNBT(c.native)
		if data.NativeNBT == nil {
			data.NativeNBT = make(map[string]any, 1)
		}
		delete(data.NativeNBT, "adamant:java")
		data.NativeNBT["adamant:state"] = source
		if c.native != nil {
			decoded = make(map[string]any, len(source)+len(data.NativeNBT))
			maps.Copy(decoded, source)
			maps.Copy(decoded, data.NativeNBT)
		}
	} else {
		data.NativeNBT = source
	}
	c.typeOf.DecodeNBT(decoded, data)
	applyCanonicalEntityData(data, decoded, state)
}

// applyCanonicalEntityData loads the shared fields of a structure entity.
// The spawn options already contain the transformed position and rotation,
// an optional explicit name, and the vehicle chosen by structure placement.
func applyCanonicalEntityData(d *world.EntityData, source, state map[string]any) {
	field := func(key string) any {
		if v, ok := state[key]; ok {
			return v
		}
		return source[key]
	}
	if d.Name == "" {
		d.Name, _ = field("CustomName").(string)
	}
	if visible, ok := canonicalFlag(field("CustomNameVisible")); ok {
		d.AlwaysShowNameTag = visible
	}
	if ticks, ok := nativeNBTInt64(field("Fire")); ok {
		// The world codec stores a non-negative short, in ticks.
		d.FireDuration = time.Duration(min(max(0, ticks), math.MaxInt16)) * (time.Second / 20)
	}
	if value := field("FallDistance"); value != nil {
		if distance := nativeNBTNumber(value); isFiniteFloat(distance) {
			d.FallDistance = max(0, distance)
		}
	}
	if ground, ok := canonicalFlag(field("OnGround")); ok {
		d.OnGround = ground
	}

	// Pass only the resolved flags to the shared decoder. Copying the whole
	// extended state here would also copy equipment, passengers and attributes.
	if _, ok := d.Data.(mobAIBehaviour); ok {
		required, _ := canonicalFlag(field("PersistenceRequired"))
		persistent, _ := canonicalFlag(field("Persistent"))
		noAI, _ := canonicalFlag(field("NoAI"))
		decodePersistence(d, map[string]any{
			"Persistent": persistent || required, "NoAI": noAI, "Air": field("Air"),
		})
	}
}

func canonicalFlag(value any) (bool, bool) {
	if v, ok := value.(bool); ok {
		return v, true
	}
	n, ok := nativeNBTInt64(value)
	return n != 0, ok
}

// NewFromStructureNBT constructs a worldless entity handle of a type of
// DefaultRegistry from Java entity NBT, as NewFromStructureNBTOf does. It is
// for code that has no world, such as the generation of chunks.
func NewFromStructureNBT(data map[string]any, opts world.EntitySpawnOpts) (*world.EntityHandle, error) {
	return NewFromStructureNBTOf(DefaultRegistry, data, opts)
}

// NewFromStructureNBTOf constructs a worldless entity handle of a type of reg,
// the registry of the world the entity is for, from Java entity NBT. opts
// supplies the absolute, already-transformed position and rotation; all
// type-specific fields are decoded by the registered entity type.
func NewFromStructureNBTOf(reg world.EntityRegistry, data map[string]any, opts world.EntitySpawnOpts) (*world.EntityHandle, error) {
	id, ok := data["id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("Java entity NBT has no string id")
	}
	if len(id) > len("minecraft:") && !strings.HasPrefix(id, "minecraft:") {
		return nil, fmt.Errorf("unsupported Java entity namespace in %q", id)
	}
	if err := validateEntityEquipment(id, data); err != nil {
		return nil, err
	}
	t, ok := reg.Lookup(id)
	if id == "minecraft:end_crystal" {
		t, ok = EndCrystalType, true
	}
	if !ok {
		return nil, fmt.Errorf("unsupported Java entity type %q", id)
	}
	native, err := projectTemplateMobNBT(data)
	if err != nil {
		return nil, err
	}
	if native != nil {
		if err := applyTrialEquipment(opts, native, id); err != nil {
			return nil, err
		}
	}
	return opts.New(t, canonicalNBTConfig{typeOf: t, data: data, native: native}), nil
}

// NewFromBucket constructs a mob of a type of reg from the entity data
// retained by its bucket. The bucket flag is set before the registered type
// decodes its NBT.
func newFromBucket(reg world.EntityRegistry, opts world.EntitySpawnOpts, entityID string, data map[string]any) *world.EntityHandle {
	nbt := make(map[string]any, len(data)+2)
	for key, value := range data {
		nbt[key] = value
	}
	nbt["id"] = entityID
	nbt["FromBucket"] = true
	handle, err := NewFromStructureNBTOf(reg, nbt, opts)
	if err != nil {
		return nil
	}
	return handle
}
func validateEntityEquipment(id string, data map[string]any) error {
	if id != "minecraft:wolf" {
		return nil
	}
	equipment, ok := data["equipment"].(map[string]any)
	if !ok {
		return nil
	}
	body, ok := equipment["body"].(map[string]any)
	if !ok {
		body, ok = equipment["minecraft:body"].(map[string]any)
	}
	if !ok {
		return nil
	}
	stack, err := item.StackFromStructureNBT(body)
	if err != nil {
		return fmt.Errorf("invalid wolf body armor: %w", err)
	}
	if _, ok := stack.Item().(item.WolfArmor); !ok && !stack.Empty() {
		return fmt.Errorf("wolf body equipment is %T, want wolf armor", stack.Item())
	}
	return nil
}
