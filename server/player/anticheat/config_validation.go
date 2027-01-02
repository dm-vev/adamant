package anticheat

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
)

// Config parses and checks the table: an error names the first key whose
// value the game cannot run, so that a typo does not switch a protection
// off unnoticed. A rule that kicks before it acts is logged to log, a
// warning, if log is not nil.
func (uc UserConfig) Config(log *slog.Logger) (*Config, error) {
	c := &Config{
		Enabled:         uc.Enabled,
		ExemptOperators: uc.ExemptOperators,
		LogInterval:     uc.LogInterval,
		MaxLatencyTicks: uc.MaxLatencyTicks,
		Grace:           uc.Grace,
		MovedTooQuickly: uc.MovedTooQuickly.MovedTooQuicklySettings,
		Speed:           uc.Speed.SpeedSettings,
		Fly:             uc.Fly.FlySettings,
		Ascend:          uc.Ascend.AscendSettings,
		NoClip:          uc.NoClip.NoClipSettings,
		Phase:           uc.Phase.PhaseSettings,
		EntityReach:     uc.EntityReach.ReachSettings,
		BlockReach:      uc.BlockReach.ReachSettings,
		BreakTime:       uc.BreakTime.BreakTimeSettings,
		Place:           uc.Place.PlaceSettings,
		Attack:          uc.Attack.AttackSettings,
		AttackAim:       uc.AttackAim.AttackAimSettings,
		FastUse:         uc.FastUse.FastUseSettings,
		Timer:           uc.Timer.TimerSettings,
		Menu:            uc.Menu.MenuSettings,
	}
	for _, s := range uc.ExemptPlayers {
		k, err := identity.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("AntiCheat.ExemptPlayers: %q: %w", s, err)
		}
		c.ExemptPlayers = append(c.ExemptPlayers, k)
	}
	if err := errors.Join(
		tickCount("AntiCheat.LogInterval", uc.LogInterval, false),
		tickCount("AntiCheat.MaxLatencyTicks", uc.MaxLatencyTicks, false),
		tickCount("AntiCheat.Grace.Dismount", uc.Grace.Dismount, false),
		tickCount("AntiCheat.Grace.GameMode", uc.Grace.GameMode, false),
		tickCount("AntiCheat.Grace.Impulse", uc.Grace.Impulse, false),
		tickCount("AntiCheat.Grace.Join", uc.Grace.Join, false),
		tickCount("AntiCheat.Grace.Respawn", uc.Grace.Respawn, false),
		tickCount("AntiCheat.Grace.Teleport", uc.Grace.Teleport, false),
		tickCount("AntiCheat.Grace.WorldChange", uc.Grace.WorldChange, false),
	); err != nil {
		return nil, firstError(err)
	}
	for _, ch := range Checks() {
		p, err := parseRule(ch, *uc.rule(ch), log)
		if err != nil {
			return nil, err
		}
		c.policies[ch] = p
	}
	measures := []string{"box", "centre", "position"}
	var err error
	if c.EntityReach.Measure, err = parseMeasure("AntiCheat.EntityReach.Measure", c.EntityReach.Measure, []string{"box", "position"}); err != nil {
		return nil, err
	}
	if c.BlockReach.Measure, err = parseMeasure("AntiCheat.BlockReach.Measure", c.BlockReach.Measure, measures); err != nil {
		return nil, err
	}
	if err := c.validateSettings(); err != nil {
		return nil, err
	}
	return c, nil
}

// validateSettings checks the numeric settings in table order so a file
// with several errors consistently reports the first invalid key.
func (c *Config) validateSettings() error {
	return firstError(errors.Join(
		positive("AntiCheat.MovedTooQuickly.Limit", c.MovedTooQuickly.Limit),
		positive("AntiCheat.MovedTooQuickly.LimitGliding", c.MovedTooQuickly.LimitGliding),
		nonNegative("AntiCheat.Speed.Tolerance", c.Speed.Tolerance),
		nonNegative("AntiCheat.Speed.Epsilon", c.Speed.Epsilon),
		tickCount("AntiCheat.Fly.HoverTicks", c.Fly.HoverTicks, true),
		nonNegative("AntiCheat.Fly.HoverDescent", c.Fly.HoverDescent),
		nonNegative("AntiCheat.Ascend.Epsilon", c.Ascend.Epsilon),
		nonNegative("AntiCheat.Ascend.StepHeight", c.Ascend.StepHeight),
		nonNegative("AntiCheat.Ascend.GroundMargin", c.Ascend.GroundMargin),
		nonNegative("AntiCheat.Ascend.GroundDepth", c.Ascend.GroundDepth),
		nonNegative("AntiCheat.NoClip.MinDepth", c.NoClip.MinDepth),
		nonNegative("AntiCheat.Phase.Tolerance", c.Phase.Tolerance),
		positive("AntiCheat.EntityReach.Survival", c.EntityReach.Survival),
		positive("AntiCheat.EntityReach.Creative", c.EntityReach.Creative),
		nonNegative("AntiCheat.EntityReach.Buffer", c.EntityReach.Buffer),
		positive("AntiCheat.BlockReach.Survival", c.BlockReach.Survival),
		positive("AntiCheat.BlockReach.Creative", c.BlockReach.Creative),
		nonNegative("AntiCheat.BlockReach.Buffer", c.BlockReach.Buffer),
		within("AntiCheat.BreakTime.Tolerance", c.BreakTime.Tolerance, 0, 1, false),
		positive("AntiCheat.BreakTime.InstantPerSecond", c.BreakTime.InstantPerSecond),
		positive("AntiCheat.BreakTime.InstantBurst", float64(c.BreakTime.InstantBurst)),
		positive("AntiCheat.Place.PerSecond", c.Place.PerSecond),
		positive("AntiCheat.Place.Burst", float64(c.Place.Burst)),
		nonNegative("AntiCheat.Place.FaceEpsilon", c.Place.FaceEpsilon),
		positive("AntiCheat.Attack.PerSecond", c.Attack.PerSecond),
		positive("AntiCheat.Attack.Burst", float64(c.Attack.Burst)),
		positive("AntiCheat.Attack.TargetsPerTick", float64(c.Attack.TargetsPerTick)),
		within("AntiCheat.AttackAim.MinCos", c.AttackAim.MinCos, -1, 1, true),
		nonNegative("AntiCheat.AttackAim.HitboxMargin", c.AttackAim.HitboxMargin),
		tickCount("AntiCheat.FastUse.MinTicks", c.FastUse.MinTicks, false),
		positive("AntiCheat.FastUse.Burst", float64(c.FastUse.Burst)),
		tickCount("AntiCheat.Timer.Tolerance", c.Timer.Tolerance, false),
		tickCount("AntiCheat.Timer.MaxBalance", c.Timer.MaxBalance, false),
		tickCount("AntiCheat.Timer.MaxQueue", c.Timer.MaxQueue, true),
		nonNegative("AntiCheat.Menu.Buffer", c.Menu.Buffer),
		positive("AntiCheat.Menu.RequestsPerTick", float64(c.Menu.RequestsPerTick)),
	))
}

// parseRule parses the Rule of the check passed.
func parseRule(c Check, r Rule, log *slog.Logger) (Policy, error) {
	key := "AntiCheat." + c.String()
	p := Policy{Enabled: r.Enabled, ActAt: r.ActAt, KickAt: r.KickAt, Decay: r.Decay}
	name := strings.ToLower(strings.TrimSpace(r.Action))
	found := false
	var names []string
	for _, a := range c.actions() {
		names = append(names, fmt.Sprintf("%q", a.String()))
		if a.String() == name {
			p.Action, found = a, true
		}
	}
	if !found {
		return p, fmt.Errorf("%s.Action %q: use %s or %s", key, r.Action, strings.Join(names[:len(names)-1], ", "), names[len(names)-1])
	}
	if err := errors.Join(
		nonNegative(key+".ActAt", r.ActAt),
		nonNegative(key+".KickAt", r.KickAt),
		nonNegative(key+".Decay", r.Decay),
	); err != nil {
		return p, firstError(err)
	}
	for _, s := range r.ExemptGameModes {
		mode, ok := parseGameMode(s)
		if !ok {
			return p, fmt.Errorf("%s.ExemptGameModes: unknown game mode %q", key, s)
		}
		p.ExemptGameModes = append(p.ExemptGameModes, mode)
	}
	msg := r.KickMessage
	if strings.TrimSpace(msg) == "" {
		msg = DefaultKickMessage(c)
	}
	p.KickMessage = text.ParseLegacy(msg)
	if log != nil && r.Enabled && r.KickAt > 0 && r.KickAt <= r.ActAt && p.Action != Kick {
		logging.Sub(log, logging.AntiCheat).Warn("An anti-cheat check kicks before it acts: its KickAt is at most its ActAt.", "check", c.String(), "KickAt", r.KickAt, "ActAt", r.ActAt, "Action", p.Action.String())
	}
	return p, nil
}

// parseGameMode returns the game mode of a name as /gamemode takes it:
// "survival", "creative", "adventure" or "spectator", their short forms or
// numbers, in any case.
func parseGameMode(s string) (world.GameMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "0", "s", "survival":
		return world.GameModeSurvival, true
	case "1", "c", "creative":
		return world.GameModeCreative, true
	case "2", "a", "adventure":
		return world.GameModeAdventure, true
	case "3", "sp", "spectator", "spectate":
		return world.GameModeSpectator, true
	}
	return nil, false
}

// parseMeasure returns the measure of a reach, trimmed and lower-cased, if
// it is one of those passed. "center" reads as "centre".
func parseMeasure(key, s string, valid []string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(s))
	if m == "center" {
		m = "centre"
	}
	if slices.Contains(valid, m) {
		return m, nil
	}
	quoted := make([]string, len(valid))
	for i, v := range valid {
		quoted[i] = fmt.Sprintf("%q", v)
	}
	return "", fmt.Errorf("%s %q: use %s or %s", key, s, strings.Join(quoted[:len(quoted)-1], ", "), quoted[len(quoted)-1])
}

// Tick windows fit a signed 32-bit count, leaving room to add latency,
// server lag and the current tick to int64 deadlines. HoverLimit also
// multiplies a window by eight under Slow Falling and returns an int.
const maxConfigTicks = min(math.MaxInt32, math.MaxInt/8)

func tickCount(key string, ticks int, positiveOnly bool) error {
	if positiveOnly && ticks <= 0 {
		return fmt.Errorf("%s %d: must be above 0", key, ticks)
	}
	if ticks < 0 {
		return fmt.Errorf("%s %d: must not be negative", key, ticks)
	}
	if ticks > maxConfigTicks {
		return fmt.Errorf("%s %d: must be at most %d ticks", key, ticks, maxConfigTicks)
	}
	return nil
}

func nonNegative(key string, v float64) error {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s %v: must not be negative", key, v)
	}
	return nil
}

func positive(key string, v float64) error {
	if !(v > 0) || math.IsInf(v, 0) {
		return fmt.Errorf("%s %v: must be above 0", key, v)
	}
	return nil
}

// within checks that v is in (low, high], or [low, high] if closed.
func within(key string, v, low, high float64, closed bool) error {
	if math.IsNaN(v) || v > high || v < low || (!closed && v == low) {
		if closed {
			return fmt.Errorf("%s %v: must be from %v to %v", key, v, low, high)
		}
		return fmt.Errorf("%s %v: must be above %v and at most %v", key, v, low, high)
	}
	return nil
}

// firstError returns the first error errors.Join joined.
func firstError(err error) error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()[0]
	}
	return err
}
