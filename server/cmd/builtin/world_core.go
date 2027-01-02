package builtin

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// commandServer is the adapter passed to Register, which /execute finds the
// dimensions by.
var commandServer serverAdapter

type weatherCommand struct {
	worldOpCommand
	Mode     weatherModeEnum   `cmd:"mode"`
	Duration cmd.Optional[int] `cmd:"duration"`
}
type difficultyCommand struct {
	worldOpCommand
	Difficulty cmd.Optional[difficultyEnum] `cmd:"difficulty"`
}
type borderCommand struct {
	worldOpCommand
	Action worldBorderActionEnum `cmd:"action"`
	Values cmd.Varargs           `cmd:"values"`
}
type gameruleCommand struct {
	worldOpCommand
	Rule  gameRuleName         `cmd:"rule"`
	Value cmd.Optional[string] `cmd:"value"`
}
type seedCommand struct{ worldOpCommand }
type summonCommand struct {
	worldOpCommand
	Entity   entityTypeEnum           `cmd:"entity"`
	Position cmd.Optional[mgl64.Vec3] `cmd:"pos"`
}
type setWorldSpawnCommand struct {
	worldOpCommand
	Position cmd.Optional[mgl64.Vec3] `cmd:"pos"`
}
type defaultGameModeCommand struct {
	worldOpCommand
	Mode gameModeValue `cmd:"mode"`
}
type locateCommand struct {
	worldOpCommand
	Kind   locateKindEnum `cmd:"kind"`
	Target string         `cmd:"target"`
}
type locateStructureCommand struct {
	worldOpCommand
	Structure cmd.SubCommand    `cmd:"structure"`
	Target    structureNameEnum `cmd:"structure"`
}
type locateBiomeCommand struct {
	worldOpCommand
	Biome  cmd.SubCommand `cmd:"biome"`
	Target biomeNameEnum  `cmd:"biome"`
}
type locatePOICommand struct {
	worldOpCommand
	POI    cmd.SubCommand `cmd:"poi"`
	Target poiNameEnum    `cmd:"poi"`
}

func registerWorldCoreCommands(srv serverAdapter) {
	guard := worldOpCommand{srv: srv}
	cmd.Register(newCommand("setblock", nil, setBlockCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("fill", nil, fillCommand{worldOpCommand: guard}, fillReplaceCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("clone", nil, cloneCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("weather", nil, weatherCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("difficulty", nil, difficultyCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("worldborder", nil, borderCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("gamerule", nil, gameruleCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("seed", nil, seedCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("summon", nil, summonCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("setworldspawn", nil, setWorldSpawnCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("defaultgamemode", nil, defaultGameModeCommand{worldOpCommand: guard}))
	cmd.Register(newCommand("locate", nil,
		locateStructureCommand{worldOpCommand: guard},
		locateBiomeCommand{worldOpCommand: guard},
		locatePOICommand{worldOpCommand: guard},
	))
	registerPlaceCommand(guard)
	registerRotateCommand(guard)
	registerSpectateCommand(guard)
}

func (w weatherCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	seconds := w.Duration.LoadOr(600)
	if seconds < 0 {
		o.Error("weather duration must be non-negative")
		return
	}
	const maxWeatherSeconds = int(math.MaxInt64 / int64(time.Second))
	if seconds > maxWeatherSeconds {
		seconds = maxWeatherSeconds
	}
	dur := time.Duration(seconds) * time.Second
	switch strings.ToLower(string(w.Mode)) {
	case "clear":
		tx.World().StopRaining()
		tx.World().StopThundering()
	case "rain":
		tx.World().StartRaining(dur)
		tx.World().StopThundering()
	case "thunder":
		tx.World().StartThundering(dur)
	default:
		o.Error("weather must be clear, rain, or thunder")
		return
	}
	o.Printf("Set weather to %s.", string(w.Mode))
}
func (d difficultyCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	value, ok := d.Difficulty.Load()
	if !ok {
		id, _ := world.DifficultyID(tx.World().Difficulty())
		o.Printf("Difficulty: %d.", id)
		return
	}
	var v world.Difficulty
	switch strings.ToLower(string(value)) {
	case "peaceful", "0":
		v = world.DifficultyPeaceful
	case "easy", "1":
		v = world.DifficultyEasy
	case "normal", "2":
		v = world.DifficultyNormal
	case "hard", "3":
		v = world.DifficultyHard
	default:
		o.Error("difficulty must be peaceful, easy, normal, or hard")
		return
	}
	tx.World().SetDifficulty(v)
	o.Printf("Set difficulty to %s.", string(value))
}
func (b borderCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w, parts := tx.World(), strings.Fields(string(b.Values))
	old := w.Border()
	parse := func(i int) (float64, error) {
		if i >= len(parts) {
			return 0, fmt.Errorf("missing value")
		}
		return cmd.ParseNumber(parts[i], 64)
	}
	transition := func(i int) (int64, bool) {
		if i >= len(parts) {
			return 0, true
		}
		seconds, err := strconv.ParseInt(parts[i], 10, 64)
		if err != nil || seconds < 0 || seconds > math.MaxInt64/20 {
			return 0, false
		}
		return seconds * 20, true
	}
	action := strings.ToLower(string(b.Action))
	switch action {
	case "get":
		o.Printf("World border size is %.0f blocks wide.", old.Size)
	case "set", "add":
		size, err := parse(0)
		if err != nil || action == "set" && (size < 1 || size > world.MaxBorderSize) || action == "add" && (old.Size+size < 1 || old.Size+size > world.MaxBorderSize) {
			o.Error("invalid world border size")
			return
		}
		ticks, ok := transition(1)
		if !ok {
			o.Error("invalid transition duration")
			return
		}
		if action == "set" {
			w.SetBorderSize(size, ticks)
		} else {
			w.AddBorderSize(size, ticks)
			size += old.Size
		}
		o.Printf("Set world border size to %.0f.", size)
	case "center":
		x, err := parse(0)
		z, errZ := parse(1)
		if err != nil || errZ != nil {
			o.Error("center requires x and z")
			return
		}
		if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(z) || math.IsInf(z, 0) || math.Abs(x) > world.MaxBorderCoordinate || math.Abs(z) > world.MaxBorderCoordinate {
			o.Errorf("world border center must be between -%d and %d", world.MaxBorderCoordinate, world.MaxBorderCoordinate)
			return
		}
		w.SetBorderCenter(x, z)
		o.Print("Set world border center.")
	case "damage":
		if len(parts) < 2 {
			o.Error("damage requires amount or buffer and a value")
			return
		}
		x, err := parse(1)
		if err != nil || x < 0 {
			o.Error("invalid damage setting")
			return
		}
		switch strings.ToLower(parts[0]) {
		case "amount":
			w.SetBorderDamage(x)
		case "buffer":
			w.SetBorderSafeZone(x)
		default:
			o.Error("damage setting must be amount or buffer")
			return
		}
	case "warning":
		if len(parts) < 2 {
			o.Error("warning requires distance or time and a value")
			return
		}
		x, err := strconv.ParseInt(parts[1], 10, 32)
		if err != nil || x < 0 {
			o.Error("invalid warning setting")
			return
		}
		switch strings.ToLower(parts[0]) {
		case "distance":
			w.SetBorderWarningBlocks(int32(x))
		case "time":
			w.SetBorderWarningTime(int32(x))
		default:
			o.Error("warning setting must be distance or time")
			return
		}
	default:
		o.Error("worldborder action must be get, set, add, center, damage, or warning")
	}
}

// gameRuleName enumerates the Java 26.3 gamerule identifiers for completion.
type gameRuleName string

func (gameRuleName) Type() string                { return "GameRule" }
func (gameRuleName) Options(cmd.Source) []string { return world.GameRuleNames() }

// Run ports GameRuleCommand: querying returns the value (booleans as 1/0) and
// setting validates the rule's type and range.
func (g gameruleCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	name := string(g.Rule)
	v, provided := g.Value.Load()
	if !provided {
		value, ok := w.GameRule(name)
		if !ok {
			o.Errorf("Unknown game rule '%s'", name)
			return
		}
		switch typed := value.(type) {
		case bool:
			if typed {
				o.SetResult(1)
			} else {
				o.SetResult(0)
			}
		case int:
			o.SetResult(typed)
		}
		o.Printf("Gamerule %s is currently set to: %v", name, value)
		return
	}
	if err := w.SetGameRule(name, v); err != nil {
		o.Error(err.Error())
		return
	}
	o.Printf("Gamerule %s is now set to: %s", name, v)
}
func (seedCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	o.Printf("Seed: %d", tx.World().Seed())
}
func (s summonCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	id := string(s.Entity)
	if !strings.Contains(id, ":") {
		id = "minecraft:" + id
	}
	spawn := tx.World().EntityRegistry().Config().SpawnMob
	if spawn == nil {
		o.Error("this world has no mob registry")
		return
	}
	pos, ok := s.Position.Load()
	if !ok {
		pos = src.Position()
	}
	opts := world.EntitySpawnOpts{Position: pos, SpawnReason: "command"}
	h := spawn(id, opts)
	if h == nil {
		h = summonVehicle(tx.World().EntityRegistry().Config(), id, opts)
	}
	if h == nil {
		o.Error("unknown or unsupported entity")
		return
	}
	tx.AddEntity(h)
	o.Printf("Summoned %s.", id)
}

// summonVehicle spawns the minecarts, boats and rafts Java's summon accepts
// besides mobs, or returns nil for other identifiers.
func summonVehicle(conf *world.EntityRegistryConfig, id string, opts world.EntitySpawnOpts) *world.EntityHandle {
	minecarts := map[string]func(world.EntitySpawnOpts) *world.EntityHandle{
		"minecraft:minecart":        conf.Minecart,
		"minecraft:chest_minecart":  conf.MinecartChest,
		"minecraft:hopper_minecart": conf.MinecartHopper,
		"minecraft:tnt_minecart":    conf.MinecartTNT,
	}
	if create := minecarts[id]; create != nil {
		return create(opts)
	}
	variant, chest, ok := item.BoatVariantFromID(id)
	switch {
	case !ok:
		return nil
	case chest && conf.ChestBoat != nil:
		return conf.ChestBoat(opts, variant.Int())
	case !chest && conf.Boat != nil:
		return conf.Boat(opts, variant.Int())
	}
	return nil
}
func (s setWorldSpawnCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	pos, ok := s.Position.Load()
	if !ok {
		pos = src.Position()
	}
	spawn := cube.PosFromVec3(pos)
	tx.World().SetSpawn(spawn)
	o.Printf("Set the world spawn point to %d, %d, %d", spawn[0], spawn[1], spawn[2])
}
func (g defaultGameModeCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	mode, label, ok := parseGameMode(string(g.Mode))
	if !ok {
		o.Error("unknown game mode")
		return
	}
	tx.World().SetDefaultGameMode(mode)
	o.Printf("Set default game mode to %s.", label)
}
func (l locateStructureCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	locateCommand{worldOpCommand: l.worldOpCommand, Kind: "structure", Target: string(l.Target)}.Run(src, o, tx)
}

func (l locateBiomeCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	locateCommand{worldOpCommand: l.worldOpCommand, Kind: "biome", Target: string(l.Target)}.Run(src, o, tx)
}

func (l locatePOICommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	locateCommand{worldOpCommand: l.worldOpCommand, Kind: "poi", Target: string(l.Target)}.Run(src, o, tx)
}

func (l locateCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	origin := w.Spawn()
	if src != nil {
		origin = cube.PosFromVec3(src.Position())
	}
	switch strings.ToLower(string(l.Kind)) {
	case "structure":
		location, found, err := w.FindNearestMapFeature(l.Target, origin, 100, false)
		if err != nil {
			o.Error(err.Error())
			return
		}
		if !found {
			o.Error("could not find a nearby structure")
			return
		}
		o.Printf("The nearest %s is at %d %d %d.", location.ID, location.Position[0], location.Position[1], location.Position[2])
	case "biome":
		pos, found, err := w.FindNearestBiome(l.Target, origin)
		if err != nil {
			o.Error(err.Error())
			return
		}
		if !found {
			o.Error("could not find the requested biome")
			return
		}
		o.Printf("The nearest %s is at %d %d %d.", l.Target, pos[0], pos[1], pos[2])
	case "poi":
		pos, poi, found := tx.FindNearestPOIByType(origin, l.Target, 6400)
		if !found {
			o.Error("could not find a nearby point of interest")
			return
		}
		o.Printf("The nearest %s is at %d %d %d.", poi.Type, pos[0], pos[1], pos[2])
	default:
		o.Error("locate kind must be structure, biome, or poi")
	}
}
