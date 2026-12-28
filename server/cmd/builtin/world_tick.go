package builtin

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type tickQueryCommand struct {
	worldAdminCommand
	Query cmd.SubCommand `cmd:"query"`
}
type tickRateCommand struct {
	worldAdminCommand
	Rate  cmd.SubCommand `cmd:"rate"`
	Value float64        `cmd:"value"`
}
type tickFreezeCommand struct {
	worldAdminCommand
	Freeze cmd.SubCommand `cmd:"freeze"`
}
type tickUnfreezeCommand struct {
	worldAdminCommand
	Unfreeze cmd.SubCommand `cmd:"unfreeze"`
}
type tickStepCommand struct {
	worldAdminCommand
	Step  cmd.SubCommand    `cmd:"step"`
	Ticks cmd.Optional[int] `cmd:"ticks"`
}
type tickStepStopCommand struct {
	worldAdminCommand
	Step cmd.SubCommand `cmd:"step"`
	Stop cmd.SubCommand `cmd:"stop"`
}
type tickSprintCommand struct {
	worldAdminCommand
	Sprint cmd.SubCommand    `cmd:"sprint"`
	Ticks  cmd.Optional[int] `cmd:"ticks"`
}
type tickSprintStopCommand struct {
	worldAdminCommand
	Sprint cmd.SubCommand `cmd:"sprint"`
	Stop   cmd.SubCommand `cmd:"stop"`
}

type forceLoadAddCommand struct {
	worldOpCommand
	Add cmd.SubCommand    `cmd:"add"`
	X   int               `cmd:"x"`
	Z   int               `cmd:"z"`
	X2  cmd.Optional[int] `cmd:"x2"`
	Z2  cmd.Optional[int] `cmd:"z2"`
}
type forceLoadRemoveCommand struct {
	worldOpCommand
	Remove cmd.SubCommand    `cmd:"remove"`
	X      int               `cmd:"x"`
	Z      int               `cmd:"z"`
	X2     cmd.Optional[int] `cmd:"x2"`
	Z2     cmd.Optional[int] `cmd:"z2"`
}
type forceLoadRemoveAllCommand struct {
	worldOpCommand
	Remove cmd.SubCommand `cmd:"remove"`
	All    cmd.SubCommand `cmd:"all"`
}
type forceLoadQueryCommand struct {
	worldOpCommand
	Query cmd.SubCommand    `cmd:"query"`
	X     cmd.Optional[int] `cmd:"x"`
	Z     cmd.Optional[int] `cmd:"z"`
}

type fillBiomeCommand struct {
	worldOpCommand
	From  mgl64.Vec3    `cmd:"from"`
	To    mgl64.Vec3    `cmd:"to"`
	Biome biomeNameEnum `cmd:"biome"`
}
type fillBiomeReplaceCommand struct {
	gameMaster
	fillBiomeCommand
	Replace cmd.SubCommand `cmd:"replace"`
	Filter  biomeNameEnum  `cmd:"filter"`
}

func registerWorldTickCommands(srv serverAdapter) {
	guard := worldOpCommand{srv: srv}
	tick := worldAdminCommand{guard}
	cmd.Register(newCommand("tick", nil,
		tickQueryCommand{worldAdminCommand: tick}, tickRateCommand{worldAdminCommand: tick},
		tickFreezeCommand{worldAdminCommand: tick}, tickUnfreezeCommand{worldAdminCommand: tick},
		tickStepCommand{worldAdminCommand: tick}, tickStepStopCommand{worldAdminCommand: tick},
		tickSprintCommand{worldAdminCommand: tick}, tickSprintStopCommand{worldAdminCommand: tick},
	))
	cmd.Register(newCommand("forceload", nil,
		forceLoadAddCommand{worldOpCommand: guard}, forceLoadRemoveCommand{worldOpCommand: guard},
		forceLoadRemoveAllCommand{worldOpCommand: guard}, forceLoadQueryCommand{worldOpCommand: guard},
	))
	cmd.Register(newCommand("fillbiome", nil, fillBiomeCommand{worldOpCommand: guard}, fillBiomeReplaceCommand{fillBiomeCommand: fillBiomeCommand{worldOpCommand: guard}}))
}

// Run ports TickCommand.tickQuery: the state of the world's ticking, the
// average time its last ticks took against the time a tick may take, and
// percentiles of those times.
func (tickQueryCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	w := tx.World()
	average, samples := w.TickTimes()
	rate := w.TickRate()
	var target time.Duration
	if rate > 0 {
		target = time.Duration(float64(time.Second) / rate)
	}
	millis := func(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d)/float64(time.Millisecond)) }
	switch {
	case w.Sprinting():
		o.Print("The game is sprinting")
		o.Printf("Target tick rate: %.1f per second (ignored, reference only).\nAverage time per tick: %sms", w.TickRate(), millis(average))
	default:
		switch {
		case w.Frozen():
			o.Print("The game is frozen")
		case target < average:
			o.Print("The game is running, but can't keep up with the target tick rate")
		default:
			o.Print("The game is running normally")
		}
		o.Printf("Target tick rate: %.1f per second.\nAverage time per tick: %sms (Target: %sms)", w.TickRate(), millis(average), millis(target))
	}
	if len(samples) == 0 {
		return
	}
	slices.Sort(samples)
	o.Printf("Percentiles: P50: %sms P95: %sms P99: %sms. Sample: %d", millis(samples[len(samples)/2]), millis(samples[len(samples)*95/100]), millis(samples[len(samples)*99/100]), len(samples))
}
func requireWorldTx(tx *world.Tx, o *cmd.Output) bool {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return false
	}
	return true
}

func (c tickRateCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	if err := tx.World().SetTickRate(c.Value); err != nil {
		o.Error(err.Error())
		return
	}
	o.Printf("Set tick rate to %.1f TPS.", c.Value)
}
func (tickFreezeCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	tx.World().Freeze()
	o.Print("World frozen.")
}
func (tickUnfreezeCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	tx.World().Unfreeze()
	o.Print("World unfrozen.")
}
func (c tickStepCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	n, ok := c.Ticks.Load()
	if !ok {
		n = 1
	}
	if err := tx.World().StepTicks(n); err != nil {
		o.Error(err.Error())
		return
	}
	o.Printf("Stepping %d tick(s).", n)
}
func (tickStepStopCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	tx.World().StopStepping()
	o.Print("Stopped stepping.")
}
func (c tickSprintCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	n, ok := c.Ticks.Load()
	if !ok {
		n = 100
	}
	if err := tx.World().SprintTicks(n); err != nil {
		o.Error(err.Error())
		return
	}
	o.Printf("Sprint started for %d tick(s).", n)
}
func (tickSprintStopCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	tx.World().StopSprinting()
	o.Print("Stopped sprinting.")
}

func forceLoadRange(x1, z1, x2, z2 int) ([]world.ChunkPos, error) {
	loX, hiX := min(x1, x2), max(x1, x2)
	loZ, hiZ := min(z1, z2), max(z1, z2)
	width, depth := int64(hiX)-int64(loX)+1, int64(hiZ)-int64(loZ)+1
	if width > 256 || depth > 256 || width*depth > 256 {
		return nil, fmt.Errorf("forceload area exceeds 256 chunks")
	}
	positions := make([]world.ChunkPos, 0, int(width*depth))
	for dx := int64(0); dx < width; dx++ {
		for dz := int64(0); dz < depth; dz++ {
			positions = append(positions, world.ChunkPos{int32(int64(loX) + dx), int32(int64(loZ) + dz)})
		}
	}
	return positions, nil
}
func (c forceLoadAddCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	x2, hasX := c.X2.Load()
	if !hasX {
		x2 = c.X
	}
	z2, hasZ := c.Z2.Load()
	if !hasZ {
		z2 = c.Z
	}
	positions, err := forceLoadRange(c.X>>4, c.Z>>4, x2>>4, z2>>4)
	if err != nil {
		o.Error(err.Error())
		return
	}
	for _, p := range positions {
		if err = tx.ForceChunk(p, true); err != nil {
			o.Error(err.Error())
			return
		}
	}
	o.Printf("Added %d chunk(s) to the force-loaded set.", len(positions))
}
func (c forceLoadRemoveCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	x2, hasX := c.X2.Load()
	if !hasX {
		x2 = c.X
	}
	z2, hasZ := c.Z2.Load()
	if !hasZ {
		z2 = c.Z
	}
	positions, err := forceLoadRange(c.X>>4, c.Z>>4, x2>>4, z2>>4)
	if err != nil {
		o.Error(err.Error())
		return
	}
	for _, p := range positions {
		if err = tx.ForceChunk(p, false); err != nil {
			o.Error(err.Error())
			return
		}
	}
	o.Printf("Removed %d chunk(s) from the force-loaded set.", len(positions))
}
func (forceLoadRemoveAllCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	if err := tx.ClearForcedChunks(); err != nil {
		o.Error(err.Error())
		return
	}
	o.Print("Removed all force-loaded chunks.")
}
func (c forceLoadQueryCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if !requireWorldTx(tx, o) {
		return
	}
	chunks := tx.World().ForcedChunks()
	x, hasX := c.X.Load()
	z, hasZ := c.Z.Load()
	if hasX && hasZ {
		p := world.ChunkPos{int32(x >> 4), int32(z >> 4)}
		status := "not "
		if tx.World().IsChunkForced(p) {
			status = ""
		}
		o.Printf("Chunk %d, %d is %sforce-loaded.", p[0], p[1], status)
		return
	}
	o.Printf("%d chunk(s) are force-loaded.", len(chunks))
}

func (c fillBiomeCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBiome(c, "", false, o, tx)
}
func (c fillBiomeReplaceCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBiome(c.fillBiomeCommand, string(c.Filter), true, o, tx)
}
func fillBiome(c fillBiomeCommand, filter string, hasFilter bool, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	biome, ok := commandBiome(string(c.Biome))
	if !ok {
		o.Errorf("unknown biome %q", string(c.Biome))
		return
	}
	var replace world.Biome
	if hasFilter {
		var found bool
		replace, found = commandBiome(filter)
		if !found {
			o.Errorf("unknown biome %q", filter)
			return
		}
	}
	lo, hi, _, ok := commandBox(tx, c.From, c.To, o)
	if !ok {
		return
	}
	if !chunksLoaded(tx, lo, hi) {
		o.Error("That position is not loaded")
		return
	}
	count := 0
	touched := map[world.ChunkPos]struct{}{}
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				p := cube.Pos{x, y, z}
				if p.OutOfBounds(tx.Range()) || hasFilter && tx.Biome(p).EncodeBiome() != replace.EncodeBiome() {
					continue
				}
				tx.SetBiome(p, biome)
				touched[world.ChunkPosition(p)] = struct{}{}
				count++
			}
		}
	}
	for p := range touched {
		tx.ResendChunk(p)
	}
	o.Printf("Filled %d biome cell(s).", count)
}

func commandBiome(name string) (world.Biome, bool) {
	return world.BiomeByName(strings.TrimPrefix(name, "minecraft:"))
}
