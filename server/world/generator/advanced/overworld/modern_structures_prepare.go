package overworld

import (
	"fmt"
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

type structurePrepCandidate struct {
	x, z   int32
	setIdx int
}

// structureChunkRange clips to representable chunks. Keep the loop counter
// wide enough to advance past the inclusive upper bound, even at MaxInt32.
func structureChunkRange(center, radius int32) (int64, int64) {
	return max(int64(center)-int64(radius), math.MinInt32), min(int64(center)+int64(radius), math.MaxInt32)
}

func (s *modernStructures) Prepare(pos world.ChunkPos) *modernStructureContext {
	ctx := &modernStructureContext{seed: s.seed, structureSteps: s.structureSteps, pieceStates: &s.pieceStates}
	minX, maxX := structureChunkRange(pos[0], 8)
	minZ, maxZ := structureChunkRange(pos[1], 8)
	var candBuf [16]structurePrepCandidate
	cands := candBuf[:0]
	for setIdx := range s.sets {
		set := &s.sets[setIdx]
		if !set.parsed.valid {
			for z := minZ; z <= maxZ; z++ {
				for x := minX; x <= maxX; x++ {
					if cand, ok := s.candidate(*set, int32(x), int32(z)); ok {
						cands = append(cands, structurePrepCandidate{x: cand[0], z: cand[1], setIdx: setIdx})
					}
				}
			}
			continue
		}
		switch set.parsed.kind {
		case placementKindConcentricRings:
			for _, rc := range set.parsed.ringCoords {
				if int64(rc[0]) >= minX && int64(rc[0]) <= maxX && int64(rc[1]) >= minZ && int64(rc[1]) <= maxZ {
					cands = append(cands, structurePrepCandidate{x: rc[0], z: rc[1], setIdx: setIdx})
				}
			}
		case placementKindRandomSpread:
			sp := set.parsed.spacing
			if sp <= 0 {
				continue
			}
			rx0, rx1 := int64(floorDiv32(int32(minX), sp)), int64(floorDiv32(int32(maxX), sp))
			rz0, rz1 := int64(floorDiv32(int32(minZ), sp)), int64(floorDiv32(int32(maxZ), sp))
			// A region containing MinInt32 may begin below it. Any chunk
			// in the same region yields the same potential start.
			for rz := rz0; rz <= rz1; rz++ {
				z := int32(max(minZ, rz*int64(sp)))
				for rx := rx0; rx <= rx1; rx++ {
					x := int32(max(minX, rx*int64(sp)))
					cand, err := structure.PotentialChunk(s.seed, x, z, set.parsed.salt, sp, set.parsed.separation, set.parsed.spreadType)
					if err != nil {
						panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
					}
					if int64(cand[0]) >= minX && int64(cand[0]) <= maxX && int64(cand[1]) >= minZ && int64(cand[1]) <= maxZ {
						if s.frequencyAllows(*set, cand[0], cand[1]) && !s.exclusionForbids(*set, cand[0], cand[1]) {
							cands = append(cands, structurePrepCandidate{x: cand[0], z: cand[1], setIdx: setIdx})
						}
					}
				}
			}
		}
	}
	if len(cands) > 1 {
		slices.SortFunc(cands, func(a, b structurePrepCandidate) int {
			if a.z != b.z {
				if a.z < b.z {
					return -1
				}
				return 1
			}
			if a.x != b.x {
				if a.x < b.x {
					return -1
				}
				return 1
			}
			return a.setIdx - b.setIdx
		})
	}
	for _, cand := range cands {
		start, ok := s.makeStart(s.sets[cand.setIdx], cand.x, cand.z)
		if ok && intersectsChunk(start.box, pos) {
			ctx.starts = append(ctx.starts, start)
		}
	}
	if len(ctx.starts) > 0 {
		var pieces []structure.RigidPiece
		var junctions []structure.Junction
		for _, start := range ctx.starts {
			pieces = append(pieces, start.rigid...)
			junctions = append(junctions, start.junctions...)
		}
		ctx.beardifier = structure.NewChunkBeardifier(pos[0], pos[1], pieces, junctions)
	}
	return ctx
}

func (s *modernStructures) candidate(set modernStructureSet, x, z int32) ([2]int32, bool) {
	if set.parsed.valid {
		switch set.parsed.kind {
		case placementKindConcentricRings:
			_, ok := s.rings[set.name][[2]int32{x, z}]
			return [2]int32{x, z}, ok
		case placementKindRandomSpread:
			cand := s.randomSpreadChunk(set, x, z)
			if cand != [2]int32{x, z} {
				return [2]int32{}, false
			}
			return cand, s.frequencyAllows(set, x, z) && !s.exclusionForbids(set, x, z)
		default:
			return [2]int32{}, false
		}
	}
	placement := set.placement
	kind := normalizeResource(stringValue(placement["type"]))
	if kind == "concentric_rings" {
		_, ok := s.rings[set.name][[2]int32{x, z}]
		return [2]int32{x, z}, ok
	}
	if kind != "random_spread" {
		return [2]int32{}, false
	}
	candidate := s.randomSpreadChunk(set, x, z)
	if candidate != [2]int32{x, z} {
		return [2]int32{}, false
	}
	return candidate, s.frequencyAllows(set, x, z) && !s.exclusionForbids(set, x, z)
}

// isStructureChunk ports StructurePlacement.isStructureChunk.
func (s *modernStructures) isStructureChunk(set modernStructureSet, x, z int32) bool {
	_, ok := s.candidate(set, x, z)
	return ok
}

// exclusionForbids ports ExclusionZone.isPlacementForbidden: a placement
// chunk of the other set within chunk_count chunks forbids this one, whether
// or not a structure starts there.
func (s *modernStructures) exclusionForbids(set modernStructureSet, x, z int32) bool {
	if set.parsed.valid {
		if !set.parsed.hasExclusion {
			return false
		}
		other := s.sets[set.parsed.excludeSet]
		return s.hasPlacementInRange(other, x, z, set.parsed.excludeCount)
	}
	zone, ok := set.placement["exclusion_zone"].(map[string]any)
	if !ok {
		return false
	}
	other, ok := s.setByName(stringValue(zone["other_set"]))
	if !ok {
		panic(fmt.Sprintf("overworld: structure set %s excludes unknown set %v", set.name, zone["other_set"]))
	}
	return s.hasPlacementInRange(other, x, z, int32(number(zone["chunk_count"])))
}

func (s *modernStructures) hasPlacementInRange(other modernStructureSet, x, z, count int32) bool {
	minX, maxX := structureChunkRange(x, count)
	minZ, maxZ := structureChunkRange(z, count)
	for testX := minX; testX <= maxX; testX++ {
		for testZ := minZ; testZ <= maxZ; testZ++ {
			if s.isStructureChunk(other, int32(testX), int32(testZ)) {
				return true
			}
		}
	}
	return false
}

func (s *modernStructures) setByName(name string) (modernStructureSet, bool) {
	name = normalizeResource(name)
	for _, set := range s.sets {
		if normalizeResource(set.name) == name {
			return set, true
		}
	}
	return modernStructureSet{}, false
}

// randomSpreadChunk projects any chunk in a placement region onto its candidate.
// Generation still uses candidate to require an exact match with the input chunk.
func (s *modernStructures) randomSpreadChunk(set modernStructureSet, x, z int32) [2]int32 {
	if set.parsed.valid {
		candidate, err := structure.PotentialChunk(s.seed, x, z, set.parsed.salt, set.parsed.spacing, set.parsed.separation, set.parsed.spreadType)
		if err != nil {
			panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
		}
		return candidate
	}
	placement := set.placement
	spacing := int32(number(placement["spacing"]))
	separation := int32(number(placement["separation"]))
	salt := int32(number(placement["salt"]))
	distribution := structure.Linear
	if normalizeResource(stringValue(placement["spread_type"])) == "triangular" {
		distribution = structure.Triangular
	}
	candidate, err := structure.PotentialChunk(s.seed, x, z, salt, spacing, separation, distribution)
	if err != nil {
		panic(fmt.Sprintf("overworld: structure set %s: %v", set.name, err))
	}
	return candidate
}

func (s *modernStructures) frequencyAllows(set modernStructureSet, x, z int32) bool {
	if set.parsed.valid {
		return set.parsed.frequency == 0 || structure.FrequencyApplies(s.seed, set.parsed.salt, x, z, set.parsed.frequency, set.parsed.freqMethod)
	}
	placement := set.placement
	probability := float32(number(placement["frequency"]))
	method := frequencyMethod(stringValue(placement["frequency_reduction_method"]))
	salt := int32(number(placement["salt"]))
	return probability == 0 || structure.FrequencyApplies(s.seed, salt, x, z, probability, method)
}

func intersectsChunk(box structure.Box, pos world.ChunkPos) bool {
	minX, minZ := int64(pos[0])*16, int64(pos[1])*16
	maxX, maxZ := minX+15, minZ+15
	return int64(box.Max[0]) >= minX && int64(box.Min[0]) <= maxX && int64(box.Max[2]) >= minZ && int64(box.Min[2]) <= maxZ
}

func frequencyMethod(name string) structure.FrequencyReduction {
	switch normalizeResource(name) {
	case "legacy_type_1":
		return structure.FrequencyLegacyType1
	case "legacy_type_2":
		return structure.FrequencyLegacyType2
	case "legacy_type_3":
		return structure.FrequencyLegacyType3
	default:
		return structure.FrequencyDefault
	}
}
