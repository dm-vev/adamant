package builtin

import (
	"math"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type spreadPlayersCommand struct {
	srv            serverAdapter
	Center         mgl64.Vec3   `cmd:"center"`
	SpreadDistance float64      `cmd:"spreadDistance"`
	MaxRange       float64      `cmd:"maxRange"`
	RespectTeams   bool         `cmd:"respectTeams"`
	Targets        cmd.Entities `cmd:"targets"`
}
type spreadPlayersUnderCommand struct {
	srv            serverAdapter
	Center         mgl64.Vec3     `cmd:"center"`
	SpreadDistance float64        `cmd:"spreadDistance"`
	MaxRange       float64        `cmd:"maxRange"`
	Under          cmd.SubCommand `cmd:"under"`
	MaxHeight      int            `cmd:"maxHeight"`
	RespectTeams   bool           `cmd:"respectTeams"`
	Targets        cmd.Entities   `cmd:"targets"`
}

const (
	maxSpreadRange          = 1_000_000
	maxSpreadPlayers        = 1_000
	maxSpreadWork           = 5_000_000
	maxSpreadUnloadedProbes = 16
)

func (spreadPlayersCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c spreadPlayersCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	destWorld := commandContextWorld(src, tx)
	maxHeight := tx.Range().Max()
	if destWorld != nil {
		maxHeight = destWorld.Range().Max()
	}
	spreadPlayersForEach(src, o, tx, destWorld, c.Center, c.SpreadDistance, c.MaxRange, maxHeight, c.Targets)
}
func (spreadPlayersUnderCommand) RequiredLevel() cmd.Level { return cmd.LevelGameMaster }
func (c spreadPlayersUnderCommand) Run(src cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	destWorld := commandContextWorld(src, tx)
	maxHeight := c.MaxHeight
	maxY := tx.Range().Max()
	if destWorld != nil {
		maxY = destWorld.Range().Max()
	}
	if maxHeight > maxY {
		maxHeight = maxY
	}
	spreadPlayersForEach(src, o, tx, destWorld, c.Center, c.SpreadDistance, c.MaxRange, maxHeight, c.Targets)
}

type spreadPosition struct{ x, z float64 }

func validSpreadBounds(center mgl64.Vec3, distance, maxRange float64) bool {
	// Relaxation may clamp a point to either edge of the square. Check
	// both corners before the first conversion to a block or chunk.
	offset := mgl64.Vec3{maxRange, 0, maxRange}
	return distance >= 0 && maxRange <= maxSpreadRange && maxRange >= distance+1 &&
		validTeleportPosition(center.Sub(offset)) && validTeleportPosition(center.Add(offset))
}

func spreadPlayersForEach(src cmd.Source, o *cmd.Output, tx *world.Tx, destWorld *world.World, center mgl64.Vec3, distance, maxRange float64, maxHeight int, targets cmd.Entities) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	if !validSpreadBounds(center, distance, maxRange) {
		o.Errorf("Spread area must be within the world and range must be at most %d and at least spread distance + 1", maxSpreadRange)
		return
	}
	minY, maxY := tx.Range().Min(), tx.Range().Max()
	if destWorld != nil {
		minY, maxY = destWorld.Range().Min(), destWorld.Range().Max()
	}
	if maxHeight < minY {
		o.Errorf("maxHeight is below the world's minimum height")
		return
	}
	if maxHeight > maxY {
		maxHeight = maxY
	}
	cmd.ForEach(src, o, tx, targets,
		func(_ *world.Tx, t cmd.Target) bool {
			_, ok := t.(*player.Player)
			return ok
		},
		func(src cmd.Source, o *cmd.Output, rtx *world.Tx, rs []cmd.Result[bool]) {
			var handles []*world.EntityHandle
			for _, r := range rs {
				if r.Value && r.Handle != nil {
					handles = append(handles, r.Handle)
				}
			}
			if len(handles) == 0 {
				o.Errort(cmd.MessageNoTargets)
				return
			}
			cmd.InWorld(src, o, rtx, destWorld, func(_ cmd.Source, o *cmd.Output, dtx *world.Tx) {
				dests, ok := computeSpreadPositions(dtx, center, distance, maxRange, maxHeight, len(handles))
				if !ok {
					o.Errorf("Could not spread %d players around %g, %g (too many players for space - try using spread of at most %g)", len(handles), center[0], center[2], distance)
					return
				}
				for i, h := range handles {
					pos := dests[i]
					if h.World() == dtx.World() {
						if e, ok := h.Entity(dtx); ok {
							if p, ok := e.(*player.Player); ok {
								p.Teleport(pos)
							}
							continue
						}
					}
					h.Do(func(ptx *world.Tx, e world.Entity) {
						if p, ok := e.(*player.Player); ok {
							p.TeleportToWorld(ptx, destWorld, pos)
						}
					})
				}
				o.SetResult(len(handles))
				o.Printf("Spread %d players around %g, %g", len(handles), center[0], center[2])
			})
		},
	)
}

// spreadPlayers ports SpreadPlayersCommand for direct single-world callers.
func spreadPlayers(tx *world.Tx, o *cmd.Output, center mgl64.Vec3, distance, maxRange float64, maxHeight int, targets []cmd.Target) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	players := playersFromTargets(targets)
	if len(players) == 0 {
		o.Errort(cmd.MessageNoTargets)
		return
	}
	if !validSpreadBounds(center, distance, maxRange) {
		o.Errorf("Spread area must be within the world and range must be at most %d and at least spread distance + 1", maxSpreadRange)
		return
	}
	if maxHeight < tx.Range().Min() {
		o.Errorf("maxHeight is below the world's minimum height")
		return
	}
	if maxHeight > tx.Range().Max() {
		maxHeight = tx.Range().Max()
	}
	dests, ok := computeSpreadPositions(tx, center, distance, maxRange, maxHeight, len(players))
	if !ok {
		o.Errorf("Could not spread %d players around %g, %g (too many players for space - try using spread of at most %g)", len(players), center[0], center[2], distance)
		return
	}
	for i, p := range players {
		p.Teleport(dests[i])
	}
	o.Printf("Spread %d players around %g, %g", len(players), center[0], center[2])
}

// computeSpreadPositions ports SpreadPlayersCommand's relaxation loop:
// positions start uniformly in the square range, are pushed one block away
// from the average of too-close neighbours, and unsafe positions are re-rolled,
// for at most 10000 rounds.
func computeSpreadPositions(tx *world.Tx, center mgl64.Vec3, distance, maxRange float64, maxHeight, count int) ([]mgl64.Vec3, bool) {
	if tx == nil || count <= 0 || count > maxSpreadPlayers || !validSpreadBounds(center, distance, maxRange) {
		return nil, false
	}
	if maxHeight > tx.Range().Max() {
		maxHeight = tx.Range().Max()
	}
	minX, minZ := center[0]-maxRange, center[2]-maxRange
	maxX, maxZ := center[0]+maxRange, center[2]+maxRange
	randomize := func(p *spreadPosition) {
		p.x = minX + rand.Float64()*(maxX-minX)
		p.z = minZ + rand.Float64()*(maxZ-minZ)
	}
	positions := make([]spreadPosition, count)
	ys := make([]int, count)
	for i := range positions {
		randomize(&positions[i])
	}
	heightSpan := max(maxHeight-tx.Range().Min()+1, 1)
	iteration, work, unloadedProbes, collisions := 0, 0, 0, true
	for ; iteration < 10000 && work < maxSpreadWork && collisions; iteration++ {
		collisions = false
		for i := range positions {
			p := &positions[i]
			neighbours, avgX, avgZ := 0, 0.0, 0.0
			for j := range positions {
				if i == j {
					continue
				}
				work++
				if work >= maxSpreadWork {
					return nil, false
				}
				n := positions[j]
				if math.Hypot(p.x-n.x, p.z-n.z) < distance {
					neighbours++
					avgX += n.x - p.x
					avgZ += n.z - p.z
				}
			}
			if neighbours > 0 {
				avgX, avgZ = avgX/float64(neighbours), avgZ/float64(neighbours)
				if length := math.Hypot(avgX, avgZ); length > 0 {
					p.x -= avgX / length
					p.z -= avgZ / length
				} else {
					randomize(p)
				}
				collisions = true
			}
			clamped := spreadPosition{min(max(p.x, minX), maxX), min(max(p.z, minZ), maxZ)}
			if clamped != *p {
				*p = clamped
				collisions = true
			}
		}
		if !collisions {
			for i := range positions {
				work += heightSpan
				if work >= maxSpreadWork {
					return nil, false
				}
				x, z := int(math.Floor(positions[i].x)), int(math.Floor(positions[i].z))
				if !tx.ChunkLoaded(world.ChunkPos{int32(int64(x) >> 4), int32(int64(z) >> 4)}) {
					if unloadedProbes >= maxSpreadUnloadedProbes {
						return nil, false
					}
					unloadedProbes++
				}
				y, safe := spreadSpawnY(tx, positions[i], maxHeight)
				ys[i] = y
				if !safe {
					randomize(&positions[i])
					collisions = true
				}
			}
		}
	}
	if iteration >= 10000 || collisions {
		return nil, false
	}
	dests := make([]mgl64.Vec3, count)
	for i := range positions {
		dests[i] = mgl64.Vec3{math.Floor(positions[i].x) + .5, float64(ys[i]), math.Floor(positions[i].z) + .5}
	}
	return dests, true
}

// spreadSpawnY ports Position.getSpawnY and isSafe: the first non-air block
// below two air blocks, scanning down from maxHeight, that is neither a
// liquid nor fire.
func spreadSpawnY(tx *world.Tx, p spreadPosition, maxHeight int) (int, bool) {
	x, z := int(math.Floor(p.x)), int(math.Floor(p.z))
	isAir := func(y int) bool {
		name, _ := tx.Block(cube.Pos{x, y, z}).EncodeBlock()
		return name == "minecraft:air" || name == "minecraft:cave_air" || name == "minecraft:void_air"
	}
	y := maxHeight + 1
	airAbove2, airAbove1 := isAir(y), isAir(y-1)
	spawnY := maxHeight + 1
	for y--; y > tx.Range().Min(); {
		y--
		current := isAir(y)
		if !current && airAbove1 && airAbove2 {
			spawnY = y + 1
			break
		}
		airAbove2, airAbove1 = airAbove1, current
	}
	ground := cube.Pos{x, spawnY - 1, z}
	if ground[1] >= maxHeight {
		return spawnY, false
	}
	if _, liquid := tx.Liquid(ground); liquid {
		return spawnY, false
	}
	name, _ := tx.Block(ground).EncodeBlock()
	return spawnY, name != "minecraft:fire" && name != "minecraft:soul_fire"
}
