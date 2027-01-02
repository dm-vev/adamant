package anticheat

// Rule holds the keys every check has, as config.toml writes them. A table
// embeds it, so its keys are those of the table.
type Rule struct {
	// Enabled switches the check on.
	Enabled bool
	// Action is what the game does once the violation level passed ActAt:
	// "log", "setback" (the movement checks), "cancel" (the action checks,
	// and Ascend), "throttle" (Timer) or "kick".
	Action string
	// ActAt is the violation level past which Action applies: 0 applies it
	// at the first violation.
	ActAt float64
	// KickAt is the violation level at which the player is kicked whatever
	// Action is; 0 never kicks.
	KickAt float64
	// KickMessage is the reason a kick shows, read with § codes; "" shows
	// the default of the check.
	KickMessage string
	// Decay is the violation level lost each second.
	Decay float64
	// ExemptGameModes are the game modes the check skips, named as
	// /gamemode takes them.
	ExemptGameModes []string
}

// MovedTooQuicklySettings are the keys of MovedTooQuickly beyond its Rule.
type MovedTooQuicklySettings struct {
	// Limit is how many blocks beyond the velocity the server knows a
	// player may move in a tick: Java's √100.
	Limit float64
	// LimitGliding is Limit while gliding: Java's √300.
	LimitGliding float64
}

// SpeedSettings are the keys of Speed beyond its Rule.
type SpeedSettings struct {
	// Tolerance is the part of the envelope allowed beyond it: 0.3 lets a
	// player go 30% faster than Java's physics.
	Tolerance float64
	// Epsilon is a flat slack, in blocks a tick, beyond the envelope.
	Epsilon float64
}

// FlySettings are the keys of Fly beyond its Rule.
type FlySettings struct {
	// HoverTicks is how many moves in a row a player may float before it
	// violates, Java's 80 at normal gravity.
	HoverTicks int
	// HoverDescent is the least a player must descend in a move for it not
	// to count as floating: Java's 0.03125.
	HoverDescent float64
	// ResendSupport resends the blocks below a hovering player before it
	// is set back, at most once every 200 ticks, as a ghost block heals.
	ResendSupport bool
}

// AscendSettings are the keys of Ascend beyond its Rule.
type AscendSettings struct {
	// Epsilon is a flat slack, in blocks a tick, beyond the envelope.
	Epsilon float64
	// StepHeight is the height a player on the ground steps up in a move.
	StepHeight float64
	// GroundMargin is how far, in blocks, the box of a player may be from
	// the edge of a block, to its sides, and the player still stand on it:
	// a Bedrock client sends its position as a float32.
	GroundMargin float64
	// GroundDepth is how far, in blocks, below a player a block may be for
	// it to stand on it, if its last move did not rise or its client said
	// it collided below in it: the shapes of blocks may differ between a
	// client and the server, as a single layer of snow does.
	GroundDepth float64
}

// NoClipSettings are the keys of NoClip beyond its Rule.
type NoClipSettings struct {
	// MinDepth is how deep, in blocks, a player must enter a block for it
	// to count: the shapes of blocks may differ between a client and the
	// server by less.
	MinDepth float64
	// ResendFirst resends the blocks a violation entered: while the level
	// is at most ActAt, the move is only logged, so a desync heals itself
	// and a cheat is set back from the next violation.
	ResendFirst bool
}

// PhaseSettings are the keys of Phase beyond its Rule.
type PhaseSettings struct {
	// Tolerance is how far, in blocks, a move may end from where the
	// collisions along its path stop it: Java's √0.0625.
	Tolerance float64
}

// ReachSettings are the keys of EntityReach and BlockReach beyond their
// Rule.
type ReachSettings struct {
	// Measure is what the reach is measured to from the eyes: "box", the
	// nearest point of the box of the target, as Java does; "centre", the
	// centre of a block; "position", the position of an entity.
	Measure string
	// Survival and Creative are the reach in those game modes; the other
	// modes take Survival.
	Survival, Creative float64
	// Buffer is added to the reach, Java's allowance for latency.
	Buffer float64
}

// BreakTimeSettings are the keys of BreakTime beyond its Rule.
type BreakTimeSettings struct {
	// Tolerance is the progress at which a finish is accepted, counting
	// the tick it comes in: Java's 0.7.
	Tolerance float64
	// Delay breaks a block finished early once its time is served, Java's
	// delayed destroy, rather than refusing the finish.
	Delay bool
	// InstantPerSecond and InstantBurst bound the blocks a player breaks
	// at once in survival: a token bucket of that rate and size.
	InstantPerSecond float64
	InstantBurst     int
}

// PlaceSettings are the keys of Place beyond its Rule.
type PlaceSettings struct {
	// PerSecond and Burst bound the blocks placed: a token bucket.
	PerSecond float64
	Burst     int
	// FaceEpsilon is how far, in blocks, the eyes may be behind the plane
	// of the face clicked.
	FaceEpsilon float64
	// LineOfSight refuses a place whose point clicked the eyes cannot see
	// past full blocks.
	LineOfSight bool
}

// AttackSettings are the keys of Attack beyond its Rule.
type AttackSettings struct {
	// PerSecond and Burst bound the attacks: a token bucket.
	PerSecond float64
	Burst     int
	// TargetsPerTick is how many living targets a player attacks in a
	// tick.
	TargetsPerTick int
}

// AttackAimSettings are the keys of AttackAim beyond its Rule.
type AttackAimSettings struct {
	// MinCos is the least cosine of the angle between the aim and the
	// direction to the target: BDS's 0.85. An aim whose ray hits the box of
	// the target, grown by HitboxMargin, needs no cosine.
	MinCos float64
	// HitboxMargin is how far, in blocks, a ray of the client may pass from
	// the box of the target and still hit it: the box the client saw is
	// where the target was a round trip ago.
	HitboxMargin float64
	// LineOfSight refuses an attack on a target whose centre the eyes
	// cannot see past full blocks.
	LineOfSight bool
}

// FastUseSettings are the keys of FastUse beyond its Rule.
type FastUseSettings struct {
	// MinTicks is the least ticks between two uses of an item without a
	// cooldown, Java's right-click delay.
	MinTicks int
	// Burst is how many uses may come closer together than MinTicks.
	Burst int
}

// TimerSettings are the keys of Timer beyond its Rule. They are in ticks.
type TimerSettings struct {
	// Tolerance is how many ticks a client may run ahead of time.
	Tolerance int
	// MaxBalance is the most ticks a client may make up after it fell
	// behind, such as after a stall of its connection.
	MaxBalance int
	// MaxQueue is the most ticks a move may wait while the client is ahead
	// of time; a move that waited longer is dropped, and the player set
	// back.
	MaxQueue int
}

// MenuSettings are the keys of Menu beyond its Rule.
type MenuSettings struct {
	// Buffer is added to the reach of blocks and entities for a menu to
	// stay open, Java's 4.
	Buffer float64
	// RequestsPerTick bounds the menu operations a player makes in a tick.
	RequestsPerTick int
}

// The tables of the checks in config.toml: the Rule and the settings of
// each.
type (
	MovedTooQuicklyTable struct {
		Rule
		MovedTooQuicklySettings
	}
	SpeedTable struct {
		Rule
		SpeedSettings
	}
	FlyTable struct {
		Rule
		FlySettings
	}
	AscendTable struct {
		Rule
		AscendSettings
	}
	NoClipTable struct {
		Rule
		NoClipSettings
	}
	PhaseTable struct {
		Rule
		PhaseSettings
	}
	ReachTable struct {
		Rule
		ReachSettings
	}
	BreakTimeTable struct {
		Rule
		BreakTimeSettings
	}
	PlaceTable struct {
		Rule
		PlaceSettings
	}
	AttackTable struct {
		Rule
		AttackSettings
	}
	AttackAimTable struct {
		Rule
		AttackAimSettings
	}
	FastUseTable struct {
		Rule
		FastUseSettings
	}
	TimerTable struct {
		Rule
		TimerSettings
	}
	MenuTable struct {
		Rule
		MenuSettings
	}
)

// Grace holds the ticks of a player during which the movement checks skip
// its moves, after what moved it other than its client.
type Grace struct {
	// Dismount follows getting off what it rode.
	Dismount int
	// GameMode follows a change of its game mode or abilities.
	GameMode int
	// Impulse is added to the round trip after each impulse the server
	// gives the player, and after an effect or a speed that ended: the
	// client applies them a round trip later.
	Impulse int
	// Join follows the first move after it spawned.
	Join int
	// Respawn follows a respawn.
	Respawn int
	// Teleport follows the acknowledgement of a teleport, and a move by
	// the server.
	Teleport int
	// WorldChange follows a change of world.
	WorldChange int
}
