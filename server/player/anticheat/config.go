package anticheat

import (
	"slices"

	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

// UserConfig is the [AntiCheat] table of config.toml.
type UserConfig struct {
	// Enabled switches every check on or off.
	Enabled bool
	// ExemptOperators has operators skip every check.
	ExemptOperators bool
	// ExemptPlayers are players who skip every check: names, or XUIDs
	// written "xuid:<XUID>", as the admin lists take them.
	ExemptPlayers []string
	// LogInterval is the ticks between two lines a check logs of one
	// player: the first violation, then a summary.
	LogInterval int
	// MaxLatencyTicks caps the round trip, in ticks, that the latency
	// windows assume: 40, the 2 s round trip of a latency of 1 s.
	MaxLatencyTicks int
	// Grace holds the grace periods of the movement checks.
	Grace Grace

	MovedTooQuickly MovedTooQuicklyTable
	Speed           SpeedTable
	Fly             FlyTable
	Ascend          AscendTable
	NoClip          NoClipTable
	Phase           PhaseTable
	EntityReach     ReachTable
	BlockReach      ReachTable
	BreakTime       BreakTimeTable
	Place           PlaceTable
	Attack          AttackTable
	AttackAim       AttackAimTable
	FastUse         FastUseTable
	Timer           TimerTable
	Menu            MenuTable
}

// rule returns a pointer to the Rule of the table of the check passed.
func (uc *UserConfig) rule(c Check) *Rule {
	switch c {
	case MovedTooQuickly:
		return &uc.MovedTooQuickly.Rule
	case Speed:
		return &uc.Speed.Rule
	case Fly:
		return &uc.Fly.Rule
	case Ascend:
		return &uc.Ascend.Rule
	case NoClip:
		return &uc.NoClip.Rule
	case Phase:
		return &uc.Phase.Rule
	case EntityReach:
		return &uc.EntityReach.Rule
	case BlockReach:
		return &uc.BlockReach.Rule
	case BreakTime:
		return &uc.BreakTime.Rule
	case Place:
		return &uc.Place.Rule
	case Attack:
		return &uc.Attack.Rule
	case AttackAim:
		return &uc.AttackAim.Rule
	case FastUse:
		return &uc.FastUse.Rule
	case Timer:
		return &uc.Timer.Rule
	case Menu:
		return &uc.Menu.Rule
	}
	panic("unknown check " + c.String())
}

// DefaultUserConfig returns the [AntiCheat] table of a new config.toml.
func DefaultUserConfig() UserConfig {
	uc := UserConfig{
		Enabled:         true,
		LogInterval:     20,
		MaxLatencyTicks: 40,
		Grace:           Grace{Dismount: 10, GameMode: 10, Impulse: 10, Join: 60, Respawn: 20, Teleport: 10, WorldChange: 40},

		MovedTooQuickly: MovedTooQuicklyTable{MovedTooQuicklySettings: MovedTooQuicklySettings{Limit: 10, LimitGliding: 17.32}},
		Speed:           SpeedTable{SpeedSettings: SpeedSettings{Tolerance: 0.3, Epsilon: 0.05}},
		Fly:             FlyTable{FlySettings: FlySettings{HoverTicks: 80, HoverDescent: 0.03125, ResendSupport: true}},
		Ascend:          AscendTable{AscendSettings: AscendSettings{Epsilon: 0.05, StepHeight: 0.6, GroundMargin: 0.02, GroundDepth: 0.25}},
		NoClip:          NoClipTable{NoClipSettings: NoClipSettings{MinDepth: 0.1, ResendFirst: true}},
		Phase:           PhaseTable{PhaseSettings: PhaseSettings{Tolerance: 0.25}},
		EntityReach:     ReachTable{ReachSettings: ReachSettings{Measure: "box", Survival: 3, Creative: 5, Buffer: 3}},
		BlockReach:      ReachTable{ReachSettings: ReachSettings{Measure: "centre", Survival: 8, Creative: 14}},
		BreakTime:       BreakTimeTable{BreakTimeSettings: BreakTimeSettings{Tolerance: 0.7, InstantPerSecond: 20, InstantBurst: 5}},
		Place:           PlaceTable{PlaceSettings: PlaceSettings{PerSecond: 20, Burst: 10, FaceEpsilon: 0.5}},
		Attack:          AttackTable{AttackSettings: AttackSettings{PerSecond: 20, Burst: 10, TargetsPerTick: 1}},
		AttackAim:       AttackAimTable{AttackAimSettings: AttackAimSettings{MinCos: 0.85, HitboxMargin: 0.4, LineOfSight: true}},
		FastUse:         FastUseTable{FastUseSettings: FastUseSettings{MinTicks: 4, Burst: 2}},
		Timer:           TimerTable{TimerSettings: TimerSettings{Tolerance: 10, MaxBalance: 40, MaxQueue: 40}},
		Menu:            MenuTable{MenuSettings: MenuSettings{Buffer: 4, RequestsPerTick: 64}},
	}
	for _, c := range Checks() {
		r := uc.rule(c)
		r.Enabled, r.Action, r.Decay, r.ExemptGameModes = true, defaultActions[c].String(), 1, []string{}
	}
	for _, c := range []Check{Speed, Fly, Ascend, NoClip, Phase} {
		uc.rule(c).ExemptGameModes = []string{"spectator"}
	}
	// Java does not judge how creative players move through blocks either.
	uc.rule(Phase).ExemptGameModes = []string{"creative", "spectator"}
	uc.rule(NoClip).ActAt = 1
	return uc
}

// defaultActions are the actions of the checks by default. Speed only logs:
// the physics of Bedrock clients is not Java's, and no recorded Bedrock
// traces calibrate the envelope yet.
var defaultActions = [checkCount]Action{
	MovedTooQuickly: Setback, Speed: Log, Fly: Setback, Ascend: Log, NoClip: Setback, Phase: Log,
	EntityReach: Cancel, BlockReach: Cancel, BreakTime: Cancel, Place: Log, Attack: Log, AttackAim: Log,
	FastUse: Log, Timer: Throttle, Menu: Cancel,
}

// Policy is the Rule of a check, parsed.
type Policy struct {
	// Enabled switches the check on.
	Enabled bool
	// Action is what the game does once the level passed ActAt.
	Action Action
	// ActAt, KickAt and Decay are those of the Rule.
	ActAt, KickAt, Decay float64
	// KickMessage is the reason a kick shows, the default of the check if
	// the Rule had none.
	KickMessage text.Text
	// ExemptGameModes are the game modes the check skips.
	ExemptGameModes []world.GameMode
}

// Exempts reports whether the policy exempts a player in the game mode
// passed.
func (p Policy) Exempts(mode world.GameMode) bool {
	return slices.Contains(p.ExemptGameModes, mode)
}

// Config is the anti-cheat as the game runs it: the [AntiCheat] table of
// config.toml, parsed and checked.
type Config struct {
	// Enabled switches every check on or off.
	Enabled bool
	// ExemptOperators has operators skip every check.
	ExemptOperators bool
	// ExemptPlayers are the keys of the players who skip every check.
	ExemptPlayers []identity.Key
	// LogInterval is the ticks between two lines a check logs of one
	// player.
	LogInterval int
	// MaxLatencyTicks caps the round trip the latency windows assume.
	MaxLatencyTicks int
	// Grace holds the grace periods of the movement checks.
	Grace Grace

	policies [checkCount]Policy

	MovedTooQuickly MovedTooQuicklySettings
	Speed           SpeedSettings
	Fly             FlySettings
	Ascend          AscendSettings
	NoClip          NoClipSettings
	Phase           PhaseSettings
	EntityReach     ReachSettings
	BlockReach      ReachSettings
	BreakTime       BreakTimeSettings
	Place           PlaceSettings
	Attack          AttackSettings
	AttackAim       AttackAimSettings
	FastUse         FastUseSettings
	Timer           TimerSettings
	Menu            MenuSettings
}

// Policy returns the policy of the check passed.
func (c *Config) Policy(ch Check) Policy { return c.policies[ch] }

// SetPolicy sets the policy of the check passed, as a plugin or a test
// configures the anti-cheat without a file.
func (c *Config) SetPolicy(ch Check, p Policy) { c.policies[ch] = p }

// Active reports whether the check passed runs: the anti-cheat and the
// check are enabled.
func (c *Config) Active(ch Check) bool { return c.Enabled && c.policies[ch].Enabled }

// Default returns the anti-cheat of DefaultUserConfig.
func Default() *Config {
	c, err := DefaultUserConfig().Config(nil)
	if err != nil {
		panic("anticheat: the default config is invalid: " + err.Error())
	}
	return c
}

// defaultKickMessages are the reasons kicks show by default: those Java
// writes, in English.
var defaultKickMessages = map[Check]string{
	Fly:         "Flying is not enabled on this server",
	EntityReach: "Attempted to attack an invalid entity",
	Attack:      "Attempted to attack an invalid entity",
	AttackAim:   "Attempted to attack an invalid entity",
}

// DefaultKickMessage returns the reason a kick of the check shows when its
// Rule has none: Java's English texts.
func DefaultKickMessage(c Check) string {
	if m, ok := defaultKickMessages[c]; ok {
		return m
	}
	if c.Movement() {
		return "Invalid move player packet received"
	}
	return "Kicked by the anti-cheat"
}
