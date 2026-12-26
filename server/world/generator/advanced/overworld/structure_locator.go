package overworld

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func (g *Overworld) FindNearestMapFeature(tag string, origin cube.Pos, searchRadius int, isReferenced func(world.StructureLocation) bool) (location world.StructureLocation, found bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			faultcheck.Report("overworld structure lookup", recovered)
			location, found = world.StructureLocation{}, false
			err = fmt.Errorf("overworld structure lookup failed: %v", recovered)
		}
	}()
	if searchRadius < 0 {
		return world.StructureLocation{}, false, fmt.Errorf("negative structure search radius %d", searchRadius)
	}
	memberNames, err := structure.StructureTagMembers(tag)
	if err != nil {
		return world.StructureLocation{}, false, err
	}
	wanted := make(map[string]bool, len(memberNames))
	for _, name := range memberNames {
		wanted[name] = true
	}
	if len(wanted) == 0 {
		return world.StructureLocation{}, false, nil
	}
	s := g.modernStructures
	if s == nil {
		return world.StructureLocation{}, false, fmt.Errorf("overworld structure planner is unavailable")
	}
	// Java's ChunkGenerator.findNearestMapStructure: each ring placement gives
	// its nearest start, each random spread placement the first start found on
	// the square of sectors at a radius, and the nearest of these wins once a
	// radius finds anything. Distances are measured to the locate position.
	distanceTo := func(p cube.Pos) float64 {
		dx, dy, dz := float64(p[0]-origin[0]), float64(p[1]-origin[1]), float64(p[2]-origin[2])
		return dx*dx + dy*dy + dz*dz
	}
	nearest := math.MaxFloat64
	for _, set := range s.sets {
		if normalizeResource(stringValue(set.placement["type"])) != "concentric_rings" || !setContainsWanted(set, wanted) {
			continue
		}
		var closest world.StructureLocation
		closestDistance, closestFound := math.MaxFloat64, false
		for _, candidate := range s.ringOrder[set.name] {
			distance := distanceTo(cube.Pos{int(candidate[0])*16 + 8, 32, int(candidate[1])*16 + 8})
			if closestFound && distance >= closestDistance {
				continue
			}
			start, ok := s.makeStart(set, candidate[0], candidate[1])
			if !ok || !wanted[start.name] {
				continue
			}
			loc := world.StructureLocation{ID: start.name, StartChunk: world.ChunkPos{candidate[0], candidate[1]}, Position: modernLocatePosition(set.placement, candidate[0], candidate[1])}
			if isReferenced != nil && isReferenced(loc) {
				continue
			}
			closest, closestDistance, closestFound = loc, distance, true
		}
		if closestFound {
			if d := distanceTo(closest.Position); d < nearest {
				nearest, location, found = d, closest, true
			}
		}
	}

	chunkX, chunkZ := int32(origin[0]>>4), int32(origin[2]>>4)
	for radius := 0; radius <= searchRadius; radius++ {
		radiusFound := false
		for _, set := range s.sets {
			if normalizeResource(stringValue(set.placement["type"])) != "random_spread" || !setContainsWanted(set, wanted) {
				continue
			}
			loc, ok := s.firstStartOnRadius(set, wanted, chunkX, chunkZ, radius, isReferenced)
			if !ok {
				continue
			}
			radiusFound = true
			if d := distanceTo(loc.Position); d < nearest {
				nearest, location, found = d, loc, true
			}
		}
		if radiusFound {
			return location, true, nil
		}
	}
	return location, found, nil
}

// firstStartOnRadius returns the first wanted start on the square of sectors
// at radius around the origin chunk, in Java's iteration order.
func (s *modernStructures) firstStartOnRadius(set modernStructureSet, wanted map[string]bool, chunkX, chunkZ int32, radius int, isReferenced func(world.StructureLocation) bool) (world.StructureLocation, bool) {
	spacing := int32(number(set.placement["spacing"]))
	if spacing <= 0 {
		return world.StructureLocation{}, false
	}
	for x := -radius; x <= radius; x++ {
		xEdge := x == -radius || x == radius
		for z := -radius; z <= radius; z++ {
			if !xEdge && z != -radius && z != radius {
				continue
			}
			candidate := s.randomSpreadChunk(set, chunkX+spacing*int32(x), chunkZ+spacing*int32(z))
			if !s.isStructureChunk(set, candidate[0], candidate[1]) {
				continue
			}
			start, ok := s.makeStart(set, candidate[0], candidate[1])
			if !ok || !wanted[start.name] {
				continue
			}
			loc := world.StructureLocation{ID: start.name, StartChunk: world.ChunkPos{candidate[0], candidate[1]}, Position: modernLocatePosition(set.placement, candidate[0], candidate[1])}
			if isReferenced != nil && isReferenced(loc) {
				continue
			}
			return loc, true
		}
	}
	return world.StructureLocation{}, false
}

func (g *Overworld) FindStructureAt(tag string, position cube.Pos) (location world.StructureLocation, found bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			faultcheck.Report("overworld structure-at lookup", recovered)
			location, found = world.StructureLocation{}, false
			err = fmt.Errorf("overworld structure-at lookup failed: %v", recovered)
		}
	}()
	members, err := structure.StructureTagMembers(tag)
	if err != nil {
		return world.StructureLocation{}, false, err
	}
	wanted := make(map[string]bool, len(members))
	for _, member := range members {
		wanted[member] = true
	}
	s := g.modernStructures
	if s == nil {
		return world.StructureLocation{}, false, fmt.Errorf("overworld structure planner is unavailable")
	}
	chunkX, chunkZ := int32(position[0]>>4), int32(position[2]>>4)
	for _, set := range s.sets {
		if !setContainsWanted(set, wanted) {
			continue
		}
		if normalizeResource(stringValue(set.placement["type"])) == "concentric_rings" {
			for _, candidate := range s.ringOrder[set.name] {
				if dx := int64(candidate[0]) - int64(chunkX); dx < -32 || dx > 32 {
					continue
				}
				if dz := int64(candidate[1]) - int64(chunkZ); dz < -32 || dz > 32 {
					continue
				}
				start, ok := s.makeStart(set, candidate[0], candidate[1])
				if ok && wanted[start.name] && structureStartContains(start, position) {
					return world.StructureLocation{ID: start.name, StartChunk: world.ChunkPos{candidate[0], candidate[1]}, Position: modernLocatePosition(set.placement, candidate[0], candidate[1])}, true, nil
				}
			}
			continue
		}
		if normalizeResource(stringValue(set.placement["type"])) != "random_spread" {
			continue
		}
		spacing := int32(number(set.placement["spacing"]))
		if spacing <= 0 {
			continue
		}
		minX, maxX := chunkX-32, chunkX+32
		minZ, maxZ := chunkZ-32, chunkZ+32
		minRX, maxRX := floorDiv32(minX, spacing), floorDiv32(maxX, spacing)
		minRZ, maxRZ := floorDiv32(minZ, spacing), floorDiv32(maxZ, spacing)
		for rz := minRZ; rz <= maxRZ; rz++ {
			for rx := minRX; rx <= maxRX; rx++ {
				candidate := s.randomSpreadChunk(set, rx*spacing, rz*spacing)
				if candidate[0] < minX || candidate[0] > maxX || candidate[1] < minZ || candidate[1] > maxZ {
					continue
				}
				if !s.frequencyAllows(set, candidate[0], candidate[1]) || s.exclusionForbids(set, candidate[0], candidate[1]) {
					continue
				}
				start, ok := s.makeStart(set, candidate[0], candidate[1])
				if ok && wanted[start.name] && structureStartContains(start, position) {
					return world.StructureLocation{ID: start.name, StartChunk: world.ChunkPos{candidate[0], candidate[1]}, Position: modernLocatePosition(set.placement, candidate[0], candidate[1])}, true, nil
				}
			}
		}
	}
	return world.StructureLocation{}, false, nil
}

func structureStartContains(start modernStructureStart, position cube.Pos) bool {
	x, y, z := int32(position[0]), int32(position[1]), int32(position[2])
	return x >= start.box.Min[0] && x <= start.box.Max[0] && y >= start.box.Min[1] && y <= start.box.Max[1] && z >= start.box.Min[2] && z <= start.box.Max[2]
}

func setContainsWanted(set modernStructureSet, wanted map[string]bool) bool {
	for _, entry := range set.structures {
		if wanted[entry.name] {
			return true
		}
	}
	return false
}

func modernLocatePosition(placement map[string]any, chunkX, chunkZ int32) cube.Pos {
	offset, _ := placement["locate_offset"].([]any)
	var x, y, z int32
	if len(offset) == 3 {
		x, y, z = int32(number(offset[0])), int32(number(offset[1])), int32(number(offset[2]))
	}
	return cube.Pos{int(chunkX*16 + x), int(y), int(chunkZ*16 + z)}
}

// spawnOverrideStructures are the structures whose spawn_overrides replace
// the natural spawns within them.
var spawnOverrideStructures = map[string]bool{
	"minecraft:ancient_city": true, "minecraft:monument": true, "minecraft:pillager_outpost": true,
	"minecraft:swamp_hut": true, "minecraft:trial_chambers": true,
}

// SpawnStructures returns the starts of the structures overriding natural
// spawns whose bounding boxes overlap the chunk, with the bounds of their
// pieces as they are now placed.
func (g *Overworld) SpawnStructures(pos world.ChunkPos) []world.StructureArea {
	s := g.modernStructures
	if s == nil {
		return nil
	}
	var areas []world.StructureArea
	for _, set := range s.spawnSets {
		if normalizeResource(stringValue(set.placement["type"])) == "random_spread" {
			areas = g.appendRandomSpreadSpawnStructures(s, set, pos, areas)
			continue
		}
		for dz := int32(-8); dz <= 8; dz++ {
			for dx := int32(-8); dx <= 8; dx++ {
				candidate, ok := s.candidate(set, int32(pos[0])+dx, int32(pos[1])+dz)
				if !ok {
					continue
				}
				start, ok := s.makeStart(set, candidate[0], candidate[1])
				if !ok || !spawnOverrideStructures[start.name] || !intersectsChunk(start.box, pos) {
					continue
				}
				areas = append(areas, g.structureArea(start))
			}
		}
	}
	return areas
}

func (g *Overworld) appendRandomSpreadSpawnStructures(s *modernStructures, set modernStructureSet, pos world.ChunkPos, areas []world.StructureArea) []world.StructureArea {
	spacing := int32(number(set.placement["spacing"]))
	if spacing <= 0 {
		return areas
	}
	minX, maxX := int32(pos[0])-8, int32(pos[0])+8
	minZ, maxZ := int32(pos[1])-8, int32(pos[1])+8
	minRX, maxRX := floorDiv32(minX, spacing), floorDiv32(maxX, spacing)
	minRZ, maxRZ := floorDiv32(minZ, spacing), floorDiv32(maxZ, spacing)
	for rz := minRZ; rz <= maxRZ; rz++ {
		for rx := minRX; rx <= maxRX; rx++ {
			cand := s.randomSpreadChunk(set, rx*spacing, rz*spacing)
			if cand[0] < minX || cand[0] > maxX || cand[1] < minZ || cand[1] > maxZ {
				continue
			}
			if !s.frequencyAllows(set, cand[0], cand[1]) || s.exclusionForbids(set, cand[0], cand[1]) {
				continue
			}
			start, ok := s.makeStart(set, cand[0], cand[1])
			if !ok || !spawnOverrideStructures[start.name] || !intersectsChunk(start.box, pos) {
				continue
			}
			areas = append(areas, g.structureArea(start))
		}
	}
	return areas
}

func floorDiv32(a, b int32) int32 {
	q, r := a/b, a%b
	if r != 0 && (r < 0) != (b < 0) {
		q--
	}
	return q
}

// structureArea returns the area of a start, with the bounds pieces whose
// height changes on placement have now.
func (g *Overworld) structureArea(start modernStructureStart) world.StructureArea {
	area := world.StructureArea{ID: start.name, Box: worldBox(start.box)}
	var state *modernStructureStartState
	if start.mutablePieces {
		state = g.modernStructures.pieceStates.lookup(start.key)
	}
	if state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		if err := state.prepare(start); err != nil {
			state = nil
		}
	}
	for i, piece := range start.pieces {
		var flags *structure.StructurePieceState
		if state != nil {
			flags = &state.pieces[i]
		}
		area.Pieces = append(area.Pieces, worldBox(mutableStructurePieceBounds(piece, flags)))
	}
	return area
}

func worldBox(b structure.Box) [2]cube.Pos {
	return [2]cube.Pos{{int(b.Min[0]), int(b.Min[1]), int(b.Min[2])}, {int(b.Max[0]), int(b.Max[1]), int(b.Max[2])}}
}
