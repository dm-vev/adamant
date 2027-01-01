package builtin

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// commandServer is the adapter passed to Register, which /execute finds the
// dimensions by.
var commandServer serverAdapter

type setBlockCommand struct {
	worldOpCommand
	Position mgl64.Vec3                 `cmd:"pos"`
	Block    blockArgument              `cmd:"block"`
	Mode     cmd.Optional[setBlockMode] `cmd:"mode"`
}
type fillCommand struct {
	worldOpCommand
	From  mgl64.Vec3             `cmd:"from"`
	To    mgl64.Vec3             `cmd:"to"`
	Block blockArgument          `cmd:"block"`
	Mode  cmd.Optional[fillMode] `cmd:"mode"`
}
type fillReplaceCommand struct {
	worldOpCommand
	From    mgl64.Vec3                  `cmd:"from"`
	To      mgl64.Vec3                  `cmd:"to"`
	Block   blockArgument               `cmd:"block"`
	Replace cmd.SubCommand              `cmd:"replace"`
	Filter  cmd.Optional[blockArgument] `cmd:"filter"`
}
type cloneCommand struct {
	worldOpCommand
	Begin       mgl64.Vec3                   `cmd:"begin"`
	End         mgl64.Vec3                   `cmd:"end"`
	Destination mgl64.Vec3                   `cmd:"destination"`
	Mask        cmd.Optional[cloneMaskMode]  `cmd:"maskMode"`
	Clone       cmd.Optional[cloneCloneMode] `cmd:"cloneMode"`
}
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

type setBlockMode string

func (setBlockMode) Type() string                { return "SetBlockMode" }
func (setBlockMode) Options(cmd.Source) []string { return []string{"destroy", "keep", "replace"} }

type fillMode string

func (fillMode) Type() string { return "FillMode" }
func (fillMode) Options(cmd.Source) []string {
	return []string{"destroy", "hollow", "keep", "outline", "replace"}
}

type cloneMaskMode string

func (cloneMaskMode) Type() string                { return "MaskMode" }
func (cloneMaskMode) Options(cmd.Source) []string { return []string{"replace", "masked"} }

type cloneCloneMode string

func (cloneCloneMode) Type() string                { return "CloneMode" }
func (cloneCloneMode) Options(cmd.Source) []string { return []string{"normal", "force", "move"} }

// boxVolumeWithin computes the inclusive volume of [lo, hi] using int64
// arithmetic and reports whether it is within limit without overflowing.
func boxVolumeWithin(lo, hi cube.Pos, limit int) (int, bool) {
	if limit < 0 {
		return 0, false
	}
	lim := int64(limit)
	dx := int64(hi[0]) - int64(lo[0]) + 1
	dy := int64(hi[1]) - int64(lo[1]) + 1
	dz := int64(hi[2]) - int64(lo[2]) + 1
	if dx <= 0 || dy <= 0 || dz <= 0 || dx > lim || dy > lim || dz > lim {
		return 0, false
	}
	if dx > math.MaxInt64/dy {
		return 0, false
	}
	xy := dx * dy
	if xy > math.MaxInt64/dz {
		return 0, false
	}
	vol := xy * dz
	if vol > lim {
		return 0, false
	}
	return int(vol), true
}

// chunksLoaded reports whether every chunk overlapping the inclusive block box
// [lo, hi] is currently loaded in tx, preventing synchronous chunk generation.
func chunksLoaded(tx *world.Tx, lo, hi cube.Pos) bool {
	if lo[0] > hi[0] || lo[2] > hi[2] {
		return false
	}
	minCX, maxCX := lo[0]>>4, hi[0]>>4
	minCZ, maxCZ := lo[2]>>4, hi[2]>>4
	if minCX < math.MinInt32 || maxCX > math.MaxInt32 || minCZ < math.MinInt32 || maxCZ > math.MaxInt32 {
		return false
	}
	for cx := minCX; cx <= maxCX; cx++ {
		for cz := minCZ; cz <= maxCZ; cz++ {
			if !tx.ChunkLoaded(world.ChunkPos{int32(cx), int32(cz)}) {
				return false
			}
		}
	}
	return true
}

// posAddNoOverflow adds size (non-negative) to base and returns false if any
// axis would overflow int.
func posAddNoOverflow(base, size cube.Pos) (cube.Pos, bool) {
	if base[0] > math.MaxInt-size[0] || base[1] > math.MaxInt-size[1] || base[2] > math.MaxInt-size[2] {
		return cube.Pos{}, false
	}
	return cube.Pos{base[0] + size[0], base[1] + size[1], base[2] + size[2]}, true
}

// commandBox returns the inclusive block box and rejects volumes over Java's limit.
func commandBox(tx *world.Tx, a, b mgl64.Vec3, o *cmd.Output) (lo, hi cube.Pos, volume int, ok bool) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return cube.Pos{}, cube.Pos{}, 0, false
	}
	lo, hi = cube.Min(cube.PosFromVec3(a), cube.PosFromVec3(b)), cube.Max(cube.PosFromVec3(a), cube.PosFromVec3(b))
	limit := tx.World().GameRuleInt("max_block_modifications")
	vol, within := boxVolumeWithin(lo, hi, limit)
	if !within {
		o.Errorf("Too many blocks in the specified area (maximum %d)", limit)
		return lo, hi, 0, false
	}
	return lo, hi, vol, true
}

func isAir(b world.Block) bool {
	name, _ := b.EncodeBlock()
	return name == "minecraft:air"
}

// destroyCommandBlock breaks a block with drops, as Level.destroyBlock(pos, true).
func destroyCommandBlock(tx *world.Tx, pos cube.Pos) {
	if breakable, ok := tx.Block(pos).(block.Breakable); ok && !isAir(tx.Block(pos)) {
		for _, drop := range breakable.BreakInfo().Drops(item.ToolNone{}, nil) {
			tx.AddEntity(tx.World().EntityRegistry().Config().Item(world.EntitySpawnOpts{Position: pos.Vec3Centre()}, drop))
		}
	}
	tx.SetBlock(pos, nil, nil)
}

func (s setBlockCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	b, source, err := commandBlock(tx.World(), string(s.Block))
	if err != nil {
		o.Error(err.Error())
		return
	}
	pos := cube.PosFromVec3(s.Position)
	if pos.OutOfBounds(tx.Range()) {
		o.Error("Cannot place blocks outside of the world")
		return
	}
	if !tx.ChunkLoaded(world.ChunkPosition(pos)) {
		o.Error("That position is not loaded")
		return
	}
	destroyed := false
	switch s.Mode.LoadOr("replace") {
	case "keep":
		if !isAir(tx.Block(pos)) {
			o.Error("Could not set the block")
			return
		}
	case "destroy":
		if !isAir(tx.Block(pos)) {
			destroyCommandBlock(tx, pos)
			destroyed = true
		}
	}
	if sameBlockState(tx.Block(pos), b) {
		if destroyed {
			o.Printf("Changed the block at %d, %d, %d", pos[0], pos[1], pos[2])
			return
		}
		o.Error("Could not set the block")
		return
	}
	tx.SetBlockFromCommand(pos, freshBlockEntity(b), source)
	o.Printf("Changed the block at %d, %d, %d", pos[0], pos[1], pos[2])
}

func (f fillCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBlocks(tx, o, f.From, f.To, string(f.Block), string(f.Mode.LoadOr("replace")), "")
}

func (f fillReplaceCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBlocks(tx, o, f.From, f.To, string(f.Block), "replace", string(f.Filter.LoadOr("")))
}

// fillBlocks ports FillCommand's modes: outline/hollow touch only the shell
// (hollow clears the interior), keep only fills air and destroy drops items.
func fillBlocks(tx *world.Tx, o *cmd.Output, from, to mgl64.Vec3, spec, mode, filter string) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	b, source, err := commandBlock(tx.World(), spec)
	if err != nil {
		o.Error(err.Error())
		return
	}
	var match world.Block
	if filter != "" {
		if match, _, err = commandBlock(tx.World(), filter); err != nil {
			o.Error(err.Error())
			return
		}
	}
	lo, hi, _, ok := commandBox(tx, from, to, o)
	if !ok {
		return
	}
	if !chunksLoaded(tx, lo, hi) {
		o.Error("That position is not loaded")
		return
	}
	air, _ := world.BlockByName("minecraft:air", nil)
	airSource := world.BlockState{Name: "minecraft:air"}
	count := 0
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				pos := cube.Pos{x, y, z}
				if pos.OutOfBounds(tx.Range()) {
					continue
				}
				shell := x == lo[0] || x == hi[0] || y == lo[1] || y == hi[1] || z == lo[2] || z == hi[2]
				place, placeSource := b, source
				destroyed := false
				switch mode {
				case "outline":
					if !shell {
						continue
					}
				case "hollow":
					if !shell {
						place, placeSource = air, airSource
					}
				case "keep":
					if !isAir(tx.Block(pos)) {
						continue
					}
				case "destroy":
					if !isAir(tx.Block(pos)) {
						destroyCommandBlock(tx, pos)
						destroyed = true
					}
				}
				if match != nil && !sameBlockState(tx.Block(pos), match) {
					continue
				}
				if sameBlockState(tx.Block(pos), place) {
					if destroyed {
						count++
					}
					continue
				}
				tx.SetBlockFromCommand(pos, freshBlockEntity(place), placeSource)
				count++
			}
		}
	}
	if count == 0 {
		o.Error("No blocks were filled")
		return
	}
	o.Printf("Successfully filled %d block(s)", count)
}

// Run ports CloneCommands: masked skips air, move clears the source and normal
// mode rejects overlapping source and destination regions.
func (c cloneCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	lo, hi, volume, ok := commandBox(tx, c.Begin, c.End, o)
	if !ok {
		return
	}
	dest := cube.PosFromVec3(c.Destination)
	size := hi.Sub(lo)
	destHi, fits := posAddNoOverflow(dest, size)
	if !fits || dest.OutOfBounds(tx.Range()) || destHi.OutOfBounds(tx.Range()) {
		o.Error("Cannot clone blocks outside of the world")
		return
	}
	if !chunksLoaded(tx, lo, hi) || !chunksLoaded(tx, dest, destHi) {
		o.Error("That position is not loaded")
		return
	}
	mask, mode := c.Mask.LoadOr("replace"), c.Clone.LoadOr("normal")
	overlap := dest[0] <= hi[0] && destHi[0] >= lo[0] && dest[1] <= hi[1] && destHi[1] >= lo[1] && dest[2] <= hi[2] && destHi[2] >= lo[2]
	if mode == "normal" && overlap {
		o.Error("The source and destination can not overlap")
		return
	}
	type cell struct {
		p      cube.Pos
		b      world.Block
		liquid world.Liquid
	}
	cells := make([]cell, 0, volume)
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				p := cube.Pos{x, y, z}
				b := tx.Block(p)
				if mask == "masked" && isAir(b) {
					continue
				}
				liquid, _ := tx.Liquid(p)
				cells = append(cells, cell{p, clonedBlockEntity(b), liquid})
			}
		}
	}
	if mode == "move" {
		for _, v := range cells {
			tx.SetBlock(v.p, nil, &world.SetOpts{DisableLiquidDisplacement: true})
			if v.liquid != nil {
				tx.SetLiquid(v.p, nil)
			}
		}
	}
	for _, v := range cells {
		p := dest.Add(v.p.Sub(lo))
		if p.OutOfBounds(tx.Range()) {
			continue
		}
		if v.liquid == nil {
			if _, has := tx.Liquid(p); has {
				tx.SetLiquid(p, nil)
			}
		}
		tx.SetBlockKnownShape(p, v.b)
		if v.liquid != nil {
			tx.SetLiquid(p, v.liquid)
		}
	}
	if len(cells) == 0 {
		o.Error("No blocks were cloned")
		return
	}
	o.Printf("Successfully cloned %d block(s)", len(cells))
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

// commandBlock parses a Java block argument into its native block and the
// Java state it names, with only the properties the argument gives.
func commandBlock(w *world.World, spec string) (world.Block, world.BlockState, error) {
	name, props, err := parseCommandBlockSpec(spec)
	if err != nil {
		return nil, world.BlockState{}, err
	}
	source := world.BlockState{Name: name, Properties: props}
	state, err := world.ResolveState(w.BlockRegistry(), source)
	if err != nil {
		return nil, world.BlockState{}, err
	}
	b, ok := w.BlockRegistry().BlockByRuntimeID(state.Block)
	if !ok {
		return nil, world.BlockState{}, fmt.Errorf("unknown block %s", name)
	}
	return b, source, nil
}

// freshBlockEntity gives a block with a block entity its own, newly created
// block entity, as Java's EntityBlock.newBlockEntity does for every placed
// block. Registry blocks carry no block entity data, so placing them as-is
// would leave inventories and smelting state uninitialised or shared.
func freshBlockEntity(b world.Block) world.Block {
	if nbter, ok := b.(world.NBTer); ok {
		if fresh, ok := nbter.DecodeNBT(map[string]any{}).(world.Block); ok {
			return fresh
		}
	}
	return b
}

// clonedBlockEntity copies a block's block entity through its NBT, as Java's
// /clone copies the saved block entity, so the copy shares no inventory or
// other state with the original.
func clonedBlockEntity(b world.Block) world.Block {
	if nbter, ok := b.(world.NBTer); ok {
		if copied, ok := world.DecodeNBT(nbter, nbter.EncodeNBT()).(world.Block); ok {
			return copied
		}
	}
	return b
}

// sameBlockState reports whether two blocks are the same block state, which
// is what Java's Level.setBlock compares when deciding nothing changed.
func sameBlockState(a, b world.Block) bool {
	return world.BlockRuntimeID(a) == world.BlockRuntimeID(b)
}
func parseCommandBlockSpec(spec string) (string, map[string]any, error) {
	name := spec
	props := map[string]any{}
	if i := strings.IndexByte(spec, '['); i >= 0 {
		if !strings.HasSuffix(spec, "]") {
			return "", nil, fmt.Errorf("invalid block state")
		}
		name = spec[:i]
		body := spec[i+1 : len(spec)-1]
		if body != "" {
			for _, pair := range strings.Split(body, ",") {
				kv := strings.SplitN(pair, "=", 2)
				if len(kv) != 2 {
					return "", nil, fmt.Errorf("invalid block property %q", pair)
				}
				props[kv[0]] = kv[1]
			}
		}
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	return name, props, nil
}
