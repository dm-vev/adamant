package overworld

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
)

type treeFoliageAttachment struct {
	pos                 featurePos
	radiusOffset        int32
	foliageHeightOffset int32
	doubleTrunk         bool
}

func treeTryPlaceLeaf(region *featureRegion, p featurePos, provider any, r *vanilla.Random, placed map[featurePos]bool, leaves []featurePos) ([]featurePos, bool) {
	_, props := region.State(p)
	if value := props["persistent"]; value == "true" || value == true {
		return leaves, false
	}
	if !treeReplaceable(region, p) {
		return leaves, false
	}
	if !treeSetFoliage(region, p, provider, r) {
		return leaves, false
	}
	placed[p] = true
	return append(leaves, p), true
}

func treeFoliageRow(region *featureRegion, typ string, props map[string]any, provider any, center featurePos, radius, y int32, double bool, random *vanilla.Random, placed map[featurePos]bool, leaves []featurePos) []featurePos {
	extra := int32(0)
	if double {
		extra = 1
	}
	for dx := -radius; dx <= radius+extra; dx++ {
		for dz := -radius; dz <= radius+extra; dz++ {
			if treeSkipFoliage(typ, props, dx, y, dz, radius, double, random) {
				continue
			}
			var ok bool
			leaves, ok = treeTryPlaceLeaf(region, treePos(center, dx, y, dz), provider, random, placed, leaves)
			_ = ok
		}
	}
	return leaves
}

func treeSkipFoliage(typ string, props map[string]any, dx, y, dz, radius int32, double bool, r *vanilla.Random) bool {
	a, b := abs32(dx), abs32(dz)
	if double {
		a = min(a, abs32(dx-1))
		b = min(b, abs32(dz-1))
	}
	switch typ {
	case "blob_foliage_placer":
		return a == radius && b == radius && (r.NextInt(2) == 0 || y == 0)
	case "bush_foliage_placer":
		return a == radius && b == radius && r.NextInt(2) == 0
	case "fancy_foliage_placer":
		return (float64(a)+.5)*(float64(a)+.5)+(float64(b)+.5)*(float64(b)+.5) > float64(radius*radius)
	case "acacia_foliage_placer":
		if y == 0 {
			return (a > 1 || b > 1) && a != 0 && b != 0
		}
		return a == radius && b == radius && radius > 0
	case "pine_foliage_placer", "spruce_foliage_placer":
		return a == radius && b == radius && radius > 0
	case "mega_pine_foliage_placer", "jungle_foliage_placer":
		return a+b >= 7 || a*a+b*b > radius*radius
	case "dark_oak_foliage_placer":
		if y == 0 && double && ((dx == -radius || dx >= radius) && (dz == -radius || dz >= radius)) {
			return true
		}
		if double {
			a = min(a, abs32(dx-1))
			b = min(b, abs32(dz-1))
		}
		if y == -1 && !double {
			return a == radius && b == radius
		}
		return y == 1 && a+b > radius*2-2
	case "cherry_foliage_placer":
		wide := treeProbability(props, "wide_bottom_layer_hole_chance", .5)
		cornerChance := treeProbability(props, "corner_hole_chance", .25)
		if y == -1 && (a == radius || b == radius) && r.NextFloat() < float32(wide) {
			return true
		}
		corner := a == radius && b == radius
		if radius > 2 {
			return corner || a+b > radius*2-2 && r.NextFloat() < float32(cornerChance)
		}
		return corner && r.NextFloat() < float32(cornerChance)
	}
	return false
}

func treeCherryHangingRows(region *featureRegion, placer map[string]any, provider any, center featurePos, radius, y int32, double bool, r *vanilla.Random, placed map[featurePos]bool, leaves []featurePos) []featurePos {
	leaves = treeFoliageRow(region, "cherry_foliage_placer", placer, provider, center, radius, y, double, r, placed, leaves)
	extra := int32(0)
	if double {
		extra = 1
	}
	logPos := treePos(center, 0, -1, 0)
	directions := [4][2]int32{{0, -1}, {1, 0}, {0, 1}, {-1, 0}}
	for _, edge := range directions {
		toX, toZ := -edge[1], edge[0]
		off := radius
		if toX > 0 || toZ > 0 {
			off += extra
		}
		pos := treePos(center, toX*off-edge[0]*radius, y-1, toZ*off-edge[1]*radius)
		for along := -radius; along < radius+extra; along++ {
			above := treePos(pos, 0, 1, 0)
			if placed[above] {
				placeExtension := func(p featurePos, chance float32) bool {
					if abs32(p.x-logPos.x)+abs32(p.y-logPos.y)+abs32(p.z-logPos.z) >= 7 || r.NextFloat() > chance {
						return false
					}
					var ok bool
					leaves, ok = treeTryPlaceLeaf(region, p, provider, r, placed, leaves)
					return ok
				}
				first := treePos(pos, 0, 0, 0)
				if placeExtension(first, float32(treeProbability(placer, "hanging_leaves_chance", .16666667))) {
					placeExtension(treePos(first, 0, -1, 0), float32(treeProbability(placer, "hanging_leaves_extension_chance", .33333334)))
				}
			}
			pos = treePos(pos, edge[0], 0, edge[1])
		}
	}
	return leaves
}

func treePoplarRow(region *featureRegion, placer map[string]any, provider any, radius, y, height int32, center featurePos, flip, double bool, r *vanilla.Random, placed map[featurePos]bool, leaves []featurePos) []featurePos {
	extra := int32(0)
	if double {
		extra = 1
	}
	partial := y == height-1 || y == height-2
	for dx := -radius; dx <= radius+extra; dx++ {
		for dz := -radius; dz <= radius+extra; dz++ {
			small := (flip && ((dx > 0 && dz > 0) || (dx < 0 && dz < 0))) || (!flip && ((dx > 0 && dz < 0) || (dx < 0 && dz > 0)))
			cut := radius
			if small {
				cut--
			} else if partial {
				cut++
			}
			a, b := abs32(dx), abs32(dz)
			if partial && (a == radius || b == radius) {
				continue
			}
			remove := int32(0)
			if r.NextFloat() <= float32(treeProbability(placer, "side_hole_chance", .25)) {
				remove = 1
			}
			if a+b > radius*2-(cut+remove) {
				continue
			}
			var ok bool
			leaves, ok = treeTryPlaceLeaf(region, treePos(center, dx, y, dz), provider, r, placed, leaves)
			_ = ok
		}
	}
	return leaves
}

func treePoplarReplaceLogs(region *featureRegion, placer map[string]any, foliageProvider, trunkProvider any, radius, y, height int32, center featurePos, flip, double bool, r *vanilla.Random, placed map[featurePos]bool, leaves []featurePos) []featurePos {
	extra := int32(0)
	if double {
		extra = 1
	}
	partial := y == height-1 || y == height-2
	for dx := -radius; dx <= radius+extra; dx++ {
		for dz := -radius; dz <= radius+extra; dz++ {
			small := (flip && ((dx > 0 && dz > 0) || (dx < 0 && dz < 0))) || (!flip && ((dx > 0 && dz < 0) || (dx < 0 && dz > 0)))
			cut := radius
			if small {
				cut--
			} else if partial {
				cut++
			}
			a, b := abs32(dx), abs32(dz)
			if a+b > radius*2-(cut+2) || !((b == 0 && radius-a >= 4) || (a == 0 && radius-b >= 4)) {
				continue
			}
			expected, _, ok := sampleTreeState(region, foliageProvider, treePos(center, dx, y, dz), r)
			if !ok {
				continue
			}
			p := treePos(center, dx, y, dz)
			actual := region.nativeState(p)
			if actual != expected {
				continue
			}
			axis := "z"
			if b == 0 {
				axis = "x"
			}
			if treeAxis(region, p, trunkProvider, axis, r) {
				delete(placed, p)
				leaves = append(leaves, p)
			}
		}
	}
	return leaves
}
