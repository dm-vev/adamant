package builtin

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
)

func TestBuiltinHardEnums(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		enum     cmd.Enum
		wantType string
		wantHas  []string
	}{
		{"effect", effectNameEnum(""), "EffectName", []string{"speed", "hunger", "regeneration"}},
		{"enchant", enchantmentNameEnum(""), "Enchantment", []string{"sharpness", "unbreaking"}},
		{"weather", weatherModeEnum(""), "WeatherMode", []string{"clear", "rain", "thunder"}},
		{"difficulty", difficultyEnum(""), "Difficulty", []string{"peaceful", "easy", "normal", "hard"}},
		{"entity", entityTypeEnum(""), "EntityType", []string{"minecart", "chest_minecart", "hopper_minecart", "tnt_minecart"}},
		{"locate", locateKindEnum(""), "LocateKind", []string{"structure", "biome", "poi"}},
		{"biome", biomeNameEnum(""), "Biome", []string{"plains", "ocean"}},
		{"sound_source", soundSourceEnum(""), "SoundSource", []string{"master", "music", "record", "weather", "block", "hostile", "neutral", "player", "ambient", "voice"}},
		{"particle", particleNameEnum(""), "Particle", []string{"flame", "heart", "totem_of_undying"}},
		{"particle_mode", particleModeEnum(""), "ParticleMode", []string{"normal", "force"}},
		{"title_action", titleActionEnum(""), "TitleAction", []string{"clear", "reset", "times", "title", "subtitle", "actionbar"}},
		{"damage_type", damageTypeEnum(""), "DamageType", []string{"generic", "generic_kill", "fall", "out_of_world", "wither"}},
		{"attribute", attributeNameEnum(""), "Attribute", []string{"max_health", "movement_speed", "scale", "attack_damage", "armor", "knockback_resistance"}},
		{"attribute_op", attributeOperationEnum(""), "AttributeOperation", []string{"add_value", "add_multiplied_base", "add_multiplied_total"}},
		{"worldborder_action", worldBorderActionEnum(""), "WorldBorderAction", []string{"get", "set", "add", "center", "damage", "warning"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.enum.Type(); got != tc.wantType {
				t.Errorf("Type() = %q, want %q", got, tc.wantType)
			}
			if dyn, ok := tc.enum.(cmd.DynamicEnum); ok && dyn.Dynamic() {
				t.Errorf("expected hard enum, got Dynamic() = true")
			}
			opts := tc.enum.Options(nil)
			for _, want := range tc.wantHas {
				if !slices.Contains(opts, want) {
					t.Errorf("Options() missing %q (got %v)", want, opts)
				}
			}
		})
	}
}

func TestBuiltinDynamicEnums(t *testing.T) {
	t.Parallel()
	var _ cmd.DynamicEnum = commandNameEnum("")
	var _ cmd.DynamicEnum = objectiveNameEnum("")
	if !commandNameEnum("").Dynamic() {
		t.Fatal("commandNameEnum.Dynamic() = false, want true")
	}
	if !objectiveNameEnum("").Dynamic() {
		t.Fatal("objectiveNameEnum.Dynamic() = false, want true")
	}
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	if err := w.Scoreboard().AddObjective("kills", "Kills", scoreboard.Dummy); err != nil {
		t.Fatal(err)
	}
	src := cmd.WithContext(nil, cmd.ExecutionContext{World: w})
	opts := objectiveNameEnum("").Options(src)
	if !slices.Contains(opts, "kills") {
		t.Fatalf("objectiveNameEnum.Options() = %v, want to contain %q", opts, "kills")
	}
}

func TestTimePresetsIncludeSunriseAndSunset(t *testing.T) {
	t.Parallel()
	if !slices.Contains(timeSetPresets, "sunrise") || !slices.Contains(timeSetPresets, "sunset") {
		t.Fatalf("timeSetPresets = %v, want sunrise and sunset", timeSetPresets)
	}
	if presetTimeTicks["sunrise"] != 23000 {
		t.Fatalf("sunrise = %d, want 23000", presetTimeTicks["sunrise"])
	}
	if presetTimeTicks["sunset"] != 12000 {
		t.Fatalf("sunset = %d, want 12000", presetTimeTicks["sunset"])
	}
}
