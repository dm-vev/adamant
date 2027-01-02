package world

import (
	"fmt"
	"strings"

	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// CanonicalStateBlock applies source palette properties to a native actor while
// retaining actor-only metadata on the receiver.
type CanonicalStateBlock interface {
	WithCanonicalState(name string, properties map[string]any) (Block, error)
}

var waterSourceProperties = map[string]any{"liquid_depth": int32(0)}

func NormaliseBlockName(name string) string {
	if name == "" {
		return ""
	}
	if !strings.Contains(name, ":") {
		return "minecraft:" + name
	}
	return name
}

// ActorBlockName identifies the source families whose palette properties
// require a native block actor. Only dye-coloured beds use the generic bed palette.
func ActorBlockName(name string) string {
	if name == "minecraft:shulker_box" {
		return "minecraft:undyed_shulker_box"
	}
	var colour, native string
	switch {
	case strings.HasSuffix(name, "_wall_banner"):
		colour, native = strings.TrimSuffix(name, "_wall_banner"), "minecraft:wall_banner"
	case strings.HasSuffix(name, "_banner"):
		colour, native = strings.TrimSuffix(name, "_banner"), "minecraft:standing_banner"
	case strings.HasSuffix(name, "_bed"):
		colour, native = strings.TrimSuffix(name, "_bed"), "minecraft:bed"
	case strings.HasSuffix(name, "_shulker_box"):
		colour, native = strings.TrimSuffix(name, "_shulker_box"), name
	default:
		return ""
	}
	switch colour {
	case "minecraft:white", "minecraft:orange", "minecraft:magenta", "minecraft:light_blue",
		"minecraft:yellow", "minecraft:lime", "minecraft:pink", "minecraft:gray",
		"minecraft:light_gray", "minecraft:cyan", "minecraft:purple", "minecraft:blue",
		"minecraft:brown", "minecraft:green", "minecraft:red", "minecraft:black":
		return native
	}
	return ""
}

func canonicalActorPaletteState(name string, properties map[string]any) (string, map[string]any) {
	native := ActorBlockName(name)
	if native == "" {
		return name, properties
	}
	if !strings.HasSuffix(native, "_shulker_box") {
		return native, properties
	}
	// Shulker facing lives in the block actor. Keep any extra properties
	// for validation, but avoid a copy when facing is the only property.
	if len(properties) == 1 && hasProperty(properties, "facing") {
		return native, nil
	}
	out := make(map[string]any, len(properties))
	for key, value := range properties {
		if key != "facing" {
			out[key] = value
		}
	}
	return native, out
}

func hasNativeBlock(registry chunk.BlockRegistry, name string) bool {
	_, ok := registry.StateToRuntimeID(name, nil)
	return ok
}

// nativeStateView borrows the registry's immutable palette entry. Rules only
// read these properties and write into their own output maps.
func nativeStateView(registry chunk.BlockRegistry, rid uint32) (string, map[string]any, bool) {
	if basic, ok := registry.(*BasicBlockRegistry); ok {
		return basic.RuntimeIDToStateView(rid)
	}
	return registry.RuntimeIDToState(rid)
}

// resolveCanonicalState maps a Java state to the native palette by the rules.
func resolveCanonicalState(registry chunk.BlockRegistry, state BlockState) (NativeState, error) {
	if registry == nil {
		return NativeState{}, fmt.Errorf("java state codec: nil block registry")
	}
	canonicalName := NormaliseBlockName(state.Name)
	if canonicalName == "" {
		return NativeState{}, fmt.Errorf("java state codec: empty block name")
	}
	properties := gamedata.BlockPropertiesWithDefaults(canonicalName, state.Properties)
	paletteName, paletteProperties := canonicalActorPaletteState(canonicalName, properties)
	name, props, err := nativeBlockState(registry, paletteName, paletteProperties)
	if err != nil {
		return NativeState{}, err
	}
	block, ok := registry.StateToRuntimeID(name, props)
	if !ok {
		return NativeState{}, fmt.Errorf("java state codec: no native state for %s%v (mapped to %s%v)", canonicalName, state.Properties, name, props)
	}
	liquid := registry.AirRuntimeID()
	if needsWaterLayer(canonicalName, properties) {
		liquid, ok = registry.StateToRuntimeID("minecraft:water", waterSourceProperties)
		if !ok {
			return NativeState{}, fmt.Errorf("java state codec: native water source state is unavailable")
		}
	}
	return NativeState{Block: block, Liquid: liquid}, nil
}

// nativeBlockState names the native block of a Java state and maps its
// properties.
func nativeBlockState(registry chunk.BlockRegistry, canonicalName string, canonicalProps map[string]any) (string, map[string]any, error) {
	name, err := nativeBlockNameOf(registry, canonicalName, canonicalProps)
	if err != nil {
		return "", nil, err
	}
	defaultRID, ok := registry.StateToRuntimeID(name, nil)
	if !ok {
		return "", nil, fmt.Errorf("java state codec: Java block %q has no native block alias (%q)", canonicalName, name)
	}
	_, schema, ok := nativeStateView(registry, defaultRID)
	if !ok {
		return "", nil, fmt.Errorf("java state codec: registry cannot decode native default state %q", name)
	}
	out := make(map[string]any, len(schema))
	c := ruleCtx{canonical: canonicalName, native: name, canonicalProps: canonicalProps, nativeProps: schema, out: out}
	for key, value := range canonicalProps {
		target, mapped, err := c.forward(key, value)
		if err != nil {
			return "", nil, err
		}
		if mapped == consumed {
			continue
		}
		if target == "" {
			return "", nil, fmt.Errorf("java state codec: unsupported property %q=%v on %s", key, value, canonicalName)
		}
		// An integer that did not fit its schema may still be an int64
		// or another type that the native palette cannot hash.
		switch mapped.(type) {
		case bool, uint8, int32, string:
		default:
			if _, basic := registry.(*BasicBlockRegistry); basic {
				return "", nil, fmt.Errorf("java state codec: invalid native property %q=%v on %s", target, mapped, name)
			}
		}
		out[target] = mapped
	}
	for _, r := range setRules {
		if r.selects(c) && (r.when == nil || r.when(c)) {
			c.prop, c.target = r.prop, r.native
			if err := r.set(c); err != nil {
				return "", nil, err
			}
		}
	}
	return name, out, nil
}

// reverseNativeState maps a native state to Java by the rules.
func reverseNativeState(registry chunk.BlockRegistry, state NativeState) (BlockState, error) {
	if registry == nil {
		return BlockState{}, fmt.Errorf("java state codec: nil block registry")
	}
	if state.Block == registry.AirRuntimeID() && state.Liquid != registry.AirRuntimeID() {
		liquidName, _, ok := nativeStateView(registry, state.Liquid)
		if !ok {
			return BlockState{}, fmt.Errorf("java state codec: invalid native liquid runtime ID %d", state.Liquid)
		}
		if isFreeFluid(liquidName) {
			// Free fluid may occupy the secondary layer without a waterlogged block.
			state.Block, state.Liquid = state.Liquid, registry.AirRuntimeID()
		}
	}
	name, properties, ok := nativeStateView(registry, state.Block)
	if !ok {
		return BlockState{}, fmt.Errorf("java state codec: invalid native block runtime ID %d", state.Block)
	}
	canonicalName := canonicalBlockOfNative(name, properties)
	if name == "minecraft:melon_stem" || name == "minecraft:pumpkin_stem" {
		// A grown stem facing sideways is attached, a Java block of its own.
		// Scheduled ticks name the stem by its type alone.
		canonicalName = nativePlantStemCanonicalType(name, properties)
	}
	var whole func(string, map[string]any) (map[string]any, error)
	for i := range blockRules {
		r := &blockRules[i]
		if r.native == nil || !r.native(name) {
			continue
		}
		if r.check != nil {
			if err := r.check(name, properties); err != nil {
				return BlockState{}, err
			}
		}
		if r.props != nil && whole == nil {
			whole = r.props
		}
	}
	var canonicalProps map[string]any
	var err error
	if whole != nil {
		canonicalProps, err = whole(name, properties)
	} else {
		canonicalProps, err = canonicalProperties(name, canonicalName, properties)
	}
	if err != nil {
		return BlockState{}, err
	}
	liquidName, liquidProps, ok := nativeStateView(registry, state.Liquid)
	if !ok {
		return BlockState{}, fmt.Errorf("java state codec: invalid native liquid runtime ID %d", state.Liquid)
	}
	liquidClear := state.Liquid == registry.AirRuntimeID()
	if !liquidClear && liquidName != "minecraft:water" && liquidName != "minecraft:flowing_water" {
		return BlockState{}, fmt.Errorf("java state codec: secondary layer %s%v is not clear or water", liquidName, liquidProps)
	}
	switch waterloggable := hasWaterloggedProperty(canonicalName); {
	case waterloggable:
		canonicalProps["waterlogged"] = !liquidClear
	case !liquidClear && !isIntrinsicWaterBlock(canonicalName):
		return BlockState{}, fmt.Errorf("java state codec: secondary water layer is not valid for native block %s", name)
	}
	for i := range blockRules {
		r := &blockRules[i]
		if r.fix != nil && r.native(name) {
			if err := r.fix(name, properties, canonicalProps); err != nil {
				return BlockState{}, err
			}
		}
	}
	if canonicalName == "" {
		return BlockState{}, fmt.Errorf("java state codec: no Java alias for native block %q", name)
	}
	return BlockState{Name: canonicalName, Properties: canonicalProps}, nil
}

// canonicalProperties maps the properties of a native state to Java.
func canonicalProperties(nativeName, canonicalName string, nativeProps map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(nativeProps)+2)
	c := ruleCtx{canonical: canonicalName, native: nativeName, nativeProps: nativeProps, out: out}
	for key, value := range nativeProps {
		if err := c.reverse(key, value); err != nil {
			return nil, err
		}
	}
	for _, r := range restoreRules {
		if r.selects(c) && (r.when == nil || r.when(c)) {
			c.prop = r.prop
			if err := r.restore(c); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}
