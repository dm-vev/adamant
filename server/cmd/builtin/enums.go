package builtin

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

// effectNameEnum exposes registered effect names while accepting bare and
// minecraft:-prefixed identifiers in Parse.
type effectNameEnum string

func (effectNameEnum) Type() string { return "EffectName" }
func (effectNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (effectNameEnum) Options(cmd.Source) []string {
	seen := make(map[string]struct{})
	for id := 1; id < 256; id++ {
		if t, ok := effect.ByID(id); ok {
			if name, ok := effect.Name(t); ok {
				seen[name] = struct{}{}
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// enchantmentNameEnum exposes registered enchantment names while accepting
// bare and minecraft:-prefixed identifiers in Parse.
type enchantmentNameEnum string

func (enchantmentNameEnum) Type() string { return "Enchantment" }
func (enchantmentNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (enchantmentNameEnum) Options(cmd.Source) []string {
	seen := make(map[string]struct{})
	for _, e := range item.Enchantments() {
		name := strings.TrimPrefix(item.CanonicalEnchantmentID(e), "minecraft:")
		if name != "" {
			seen[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// weatherModeEnum is the hard enum of weather modes.
type weatherModeEnum string

func (weatherModeEnum) Type() string                { return "WeatherMode" }
func (weatherModeEnum) Options(cmd.Source) []string { return []string{"clear", "rain", "thunder"} }

// difficultyEnum exposes the vanilla difficulty names while retaining numeric
// aliases ("0".."3") in Parse.
type difficultyEnum string

func (difficultyEnum) Type() string { return "Difficulty" }
func (difficultyEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (difficultyEnum) Options(cmd.Source) []string {
	return []string{"peaceful", "easy", "normal", "hard"}
}

// entityTypeEnum exposes summonable entity identifiers from the world's
// entity registry plus built-in vehicle IDs while accepting minecraft:-prefixed
// forms in Parse.
type entityTypeEnum string

func (entityTypeEnum) Type() string { return "EntityType" }
func (entityTypeEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (entityTypeEnum) Options(src cmd.Source) []string {
	seen := make(map[string]struct{})
	if w := commandWorld(src); w != nil {
		for _, t := range w.EntityRegistry().Types() {
			short := strings.TrimPrefix(t.EncodeEntity(), "minecraft:")
			if short != "" {
				seen[short] = struct{}{}
			}
		}
	}
	for _, id := range []string{"minecart", "chest_minecart", "hopper_minecart", "tnt_minecart"} {
		seen[id] = struct{}{}
	}
	return slices.Sorted(maps.Keys(seen))
}

// locateKindEnum is the hard enum of /locate target kinds.
type locateKindEnum string

func (locateKindEnum) Type() string                { return "LocateKind" }
func (locateKindEnum) Options(cmd.Source) []string { return []string{"structure", "biome", "poi"} }

// biomeNameEnum exposes registered biome names while accepting bare and
// minecraft:-prefixed identifiers in Parse.
type biomeNameEnum string

func (biomeNameEnum) Type() string { return "Biome" }
func (biomeNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (biomeNameEnum) Options(cmd.Source) []string {
	seen := make(map[string]struct{})
	for _, b := range world.Biomes() {
		short := strings.TrimPrefix(b.String(), "minecraft:")
		if short != "" {
			seen[short] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// soundSourceEnum is the hard enum of /playsound and /stopsound sound sources.
type soundSourceEnum string

func (soundSourceEnum) Type() string { return "SoundSource" }
func (soundSourceEnum) Options(cmd.Source) []string {
	return []string{"master", "music", "record", "weather", "block", "hostile", "neutral", "player", "ambient", "voice"}
}

// particleNameEnum exposes known Java particle aliases while accepting
// namespaced identifiers in Parse.
type particleNameEnum string

func (particleNameEnum) Type() string { return "Particle" }
func (particleNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (particleNameEnum) Options(cmd.Source) []string {
	return slices.Clone(particleNameAliases)
}

// particleModeEnum is the hard enum of /particle display modes.
type particleModeEnum string

func (particleModeEnum) Type() string                { return "ParticleMode" }
func (particleModeEnum) Options(cmd.Source) []string { return []string{"normal", "force"} }

// titleActionEnum is the hard enum of /title actions.
type titleActionEnum string

func (titleActionEnum) Type() string { return "TitleAction" }
func (titleActionEnum) Options(cmd.Source) []string {
	return []string{"clear", "reset", "times", "title", "subtitle", "actionbar"}
}

// damageTypeEnum exposes supported damage type identifiers while accepting
// minecraft:-prefixed forms in Parse.
type damageTypeEnum string

var damageTypeOptions = []string{
	"bad_respawn_point", "cactus", "drown", "explosion", "fall",
	"fire", "fireball", "fly_into_wall", "generic", "generic_kill",
	"hot_floor", "in_fire", "in_wall", "lava", "lightning_bolt",
	"magic", "mob_attack", "on_fire", "out_of_world", "player_attack",
	"player_explosion", "stalagmite", "starve", "sweet_berry_bush", "wither",
}

func (damageTypeEnum) Type() string { return "DamageType" }
func (damageTypeEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (damageTypeEnum) Options(cmd.Source) []string { return slices.Clone(damageTypeOptions) }

// attributeNameEnum exposes supported attribute names while accepting
// minecraft:-prefixed and native mob attribute names in Parse.
type attributeNameEnum string

var attributeNameOptions = []string{
	"armor", "attack_damage", "knockback_resistance", "max_health", "movement_speed", "scale",
}

func (attributeNameEnum) Type() string { return "Attribute" }
func (attributeNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (attributeNameEnum) Options(cmd.Source) []string { return slices.Clone(attributeNameOptions) }

// attributeOperationEnum is the hard enum of /attribute modifier operations.
type attributeOperationEnum string

func (attributeOperationEnum) Type() string { return "AttributeOperation" }
func (attributeOperationEnum) Options(cmd.Source) []string {
	return []string{"add_value", "add_multiplied_base", "add_multiplied_total"}
}

// worldBorderActionEnum is the hard enum of /worldborder actions.
type worldBorderActionEnum string

func (worldBorderActionEnum) Type() string { return "WorldBorderAction" }
func (worldBorderActionEnum) Options(cmd.Source) []string {
	return []string{"get", "set", "add", "center", "damage", "warning"}
}

// commandNameEnum is a soft (dynamic) enum advertising commands visible to src.
// It implements cmd.Parameter so unknown command names reach /help's own error.
type commandNameEnum string

func (commandNameEnum) Type() string  { return "CommandName" }
func (commandNameEnum) Dynamic() bool { return true }
func (commandNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (commandNameEnum) Options(src cmd.Source) []string {
	seen := make(map[string]struct{})
	for alias, command := range cmd.Commands() {
		if command.Name() != alias {
			continue
		}
		if len(command.Runnables(src)) == 0 {
			continue
		}
		seen[alias] = struct{}{}
	}
	return slices.Sorted(maps.Keys(seen))
}

// objectiveNameEnum is a soft (dynamic) enum advertising existing scoreboard
// objective names. It implements cmd.Parameter because cmd's default enum
// parser rejects values not present in Options.
type objectiveNameEnum string

func (objectiveNameEnum) Type() string  { return "ObjectiveName" }
func (objectiveNameEnum) Dynamic() bool { return true }
func (objectiveNameEnum) Parse(line *cmd.Line, v reflect.Value) error {
	return parseRegistryArgument(line, v)
}
func (objectiveNameEnum) Options(src cmd.Source) []string {
	w := commandWorld(src)
	if w == nil || w.Scoreboard() == nil {
		return nil
	}
	names := w.Scoreboard().ObjectiveNames()
	slices.Sort(names)
	return names
}

func commandWorld(src cmd.Source) *world.World {
	for src != nil {
		if context, ok := cmd.ExecutionContextOf(src); ok && context.World != nil {
			return context.World
		}
		if source, ok := src.(interface{ Tx() *world.Tx }); ok {
			if tx := source.Tx(); tx != nil {
				return tx.World()
			}
		}
		if context, ok := src.(cmd.ContextSource); ok {
			src = context.Source
			continue
		}
		return nil
	}
	return nil
}
