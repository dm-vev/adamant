package world

import (
	"fmt"
	"image/color"
	"strconv"

	"github.com/dm-vev/adamant/server/block/cube"
)

// completePixels fills the missing representation after validating that
// at least one buffer is complete. Preserve exact native pixels when present.
func (data *MapData) completePixels() {
	if len(data.Colors) != mapPixelCount {
		data.Colors = mapColoursFromNative(data.NativeColors)
	} else if len(data.NativeColors) != mapPixelCount*4 {
		data.NativeColors = make([]byte, mapPixelCount*4)
		for i, packed := range data.Colors {
			c := MapColourRGBA(packed)
			data.NativeColors[i*4], data.NativeColors[i*4+1], data.NativeColors[i*4+2], data.NativeColors[i*4+3] = c.R, c.G, c.B, c.A
		}
	}
}

func mapColoursFromNative(native []byte) []byte {
	colors := make([]byte, mapPixelCount)
	converted := make(map[uint32]byte, 256)
	for i := range colors {
		if native[i*4+3] == 0 {
			continue
		}
		r, g, b := native[i*4], native[i*4+1], native[i*4+2]
		rgb := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
		if packed, ok := converted[rgb]; ok {
			colors[i] = packed
			continue
		}
		bestDistance := uint64(^uint64(0))
		var best byte
		for id := 1; id < len(mapColours); id++ {
			for brightness := byte(0); brightness < 4; brightness++ {
				c := MapColourRGBA(byte(id<<2) | brightness)
				dr, dg, db := int64(r)-int64(c.R), int64(g)-int64(c.G), int64(b)-int64(c.B)
				distance := uint64(dr*dr + dg*dg + db*db)
				if distance < bestDistance {
					bestDistance, best = distance, byte(id<<2)|brightness
				}
			}
		}
		converted[rgb], colors[i] = best, best
	}
	return colors
}

// MapColourRGBA expands a Java packed map color to the RGBA color used by map packets.
func MapColourRGBA(packed byte) color.RGBA {
	id, brightness := packed>>2, packed&3
	if id == 0 || int(id) >= len(mapColours) {
		return color.RGBA{}
	}
	base := mapColours[id]
	modifier := [...]uint32{180, 220, 255, 135}[brightness]
	return color.RGBA{R: uint8((base >> 16 & 0xff) * modifier / 255), G: uint8((base >> 8 & 0xff) * modifier / 255), B: uint8((base & 0xff) * modifier / 255), A: 0xff}
}

// Java MapColor IDs/RGB values from the mapped Java 26.3 MapColor registry.
var mapColours = [...]uint32{
	0, 8368696, 16247203, 13092807, 16711680, 10526975, 10987431, 31744,
	16777215, 10791096, 9923917, 7368816, 4210943, 9402184, 16776437,
	14188339, 11685080, 6724056, 15066419, 8375321, 15892389, 5000268,
	10066329, 5013401, 8339378, 3361970, 6704179, 6717235, 10040115,
	1644825, 16445005, 6085589, 4882687, 55610, 8476209, 7340544,
	13742497, 10441252, 9787244, 7367818, 12223780, 6780213, 10505550,
	3746083, 8874850, 5725276, 8014168, 4996700, 4993571, 5001770,
	9321518, 2430480, 12398641, 9715553, 6035741, 1474182, 3837580,
	5647422, 1356933, 6579300, 14200723, 8365974,
}

type mapColourBlock interface{ MapColourIndex() (byte, bool) }

func sampleMapPixelShaded(tx *Tx, x, z, scale, imgX, imgZ int, previousHeight float64) (byte, float64, error) {
	if tx.World().Dimension() == Nether {
		noise := int32(x + z*231871)
		noise = noise*noise*31287121 + noise*11
		colorID := byte(11)
		if uint32(noise)>>20&1 == 0 {
			colorID = 10
		}
		return colorID<<2 | 1, 100, nil
	}
	var colorCounts [256]int
	var colorOrder [256]byte
	orderLength, waterDepth := 0, 0
	averageHeight := 0.0
	area := scale * scale
	for dx := range scale {
		for dz := range scale {
			sampleX, sampleZ := x+dx, z+dz
			columnY := tx.HighestBlock(sampleX, sampleZ) + 1
			if columnY <= tx.Range().Min() {
				colorID := byte(11) // Java substitutes bedrock below the world surface.
				if colorCounts[colorID] == 0 {
					colorOrder[orderLength], orderLength = colorID, orderLength+1
				}
				colorCounts[colorID]++
				averageHeight += float64(tx.Range().Min()) / float64(area)
				continue
			}
			columnY = min(columnY-1, tx.Range().Max())
			for ; columnY >= tx.Range().Min(); columnY-- {
				block := tx.Block(cube.Pos{sampleX, columnY, sampleZ})
				colorID, ok := mapColorID(block)
				if !ok {
					return 0, 0, fmt.Errorf("map renderer has no mapped Java color for %T (%s)", block, blockName(block))
				}
				if colorID == 0 {
					continue
				}
				if colorCounts[colorID] == 0 {
					colorOrder[orderLength], orderLength = colorID, orderLength+1
				}
				colorCounts[colorID]++
				if _, fluid := tx.Liquid(cube.Pos{sampleX, columnY, sampleZ}); fluid {
					for belowY := columnY - 1; belowY > tx.Range().Min(); belowY-- {
						if _, fluid := tx.Liquid(cube.Pos{sampleX, belowY, sampleZ}); !fluid {
							break
						}
						waterDepth++
					}
				}
				break
			}
			if columnY < tx.Range().Min() {
				columnY = tx.Range().Min()
			}
			averageHeight += float64(columnY) / float64(area)
		}
	}
	if orderLength == 0 {
		return 0, averageHeight, nil
	}
	best, count := colorOrder[0], colorCounts[colorOrder[0]]
	for _, color := range colorOrder[1:orderLength] {
		if colorCounts[color] > count {
			best, count = color, colorCounts[color]
		}
	}
	waterDepth /= area
	brightness := 1
	if best == 12 {
		diff := float64(waterDepth)*0.1 + float64((imgX+imgZ)&1)*0.2
		if diff < 0.5 {
			brightness = 2
		} else if diff > 0.9 {
			brightness = 0
		}
	} else {
		diff := (averageHeight-previousHeight)*4.0/float64(scale+4) + (float64((imgX+imgZ)&1)-0.5)*0.4
		if diff > 0.6 {
			brightness = 2
		} else if diff < -0.6 {
			brightness = 0
		}
	}
	return best<<2 | byte(brightness), averageHeight, nil
}

func mapColorID(block Block) (byte, bool) {
	if mapped, ok := block.(mapColourBlock); ok {
		if packed, found := mapped.MapColourIndex(); found {
			return packed >> 2, true
		}
	}
	name, properties := block.EncodeBlock()
	definition, ok := mapColorsByBlock[name]
	if !ok {
		return 0, false
	}
	color := definition.base
	if definition.axis {
		if properties["pillar_axis"] == "y" {
			color = definition.top
		} else {
			color = definition.side
		}
	}
	if definition.wheat {
		if age, ok := mapBlockIntProperty(properties, "age"); ok && age >= 6 {
			color = 18
		} else {
			color = 7
		}
	}
	if definition.bed && properties["part"] != "foot" {
		color = 8
	}
	if definition.whiteSpecial {
		color = 8
	}
	return color, true
}

func mapBlockIntProperty(properties map[string]any, key string) (int, bool) {
	switch value := properties[key].(type) {
	case int:
		return value, true
	case int8:
		return int(value), true
	case int16:
		return int(value), true
	case int32:
		return int(value), true
	case int64:
		return int(value), true
	case uint8:
		return int(value), true
	case uint16:
		return int(value), true
	case uint32:
		return int(value), true
	case uint64:
		return int(value), true
	case string:
		n, err := strconv.Atoi(value)
		return n, err == nil
	}
	return 0, false
}

func blockName(b Block) string { name, _ := b.EncodeBlock(); return name }
