package world

import (
	"context"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
)

// UpdateMap advances Java's player-centred map raster by the current scan stripe.
func (w *World) UpdateMap(id int64, player cube.Pos) (MapData, error) {
	var data MapData
	var updateErr error
	task := w.Do(func(tx *Tx) { data, updateErr = tx.Maps().Update(id, player) })
	if err := task.Wait(context.Background()); err != nil {
		return MapData{}, err
	}
	return data, updateErr
}

// Update explores the Java map renderer's current player-centered scan stripe.
func (h MapTransaction) Update(id int64, player cube.Pos) (MapData, error) {
	tx := h.tx
	w := tx.World()
	tx.lockShared()
	defer tx.unlockShared()
	data, err := w.MapData(id)
	if err != nil {
		return MapData{}, err
	}
	if data.Locked || !data.Tracking {
		return data, nil
	}
	dimensionID, ok := DimensionID(w.Dimension())
	if !ok || data.Dimension != int32(dimensionID) {
		return data, nil
	}
	factor := 1 << data.Scale
	playerX := (player[0]-int(data.CenterX))/factor + 64
	playerZ := (player[2]-int(data.CenterZ))/factor + 64
	radius := 128 / factor
	if w.Dimension() == Nether {
		radius /= 2
	}
	step := int(tx.CurrentTick()+1) & 15
	startX, endX := playerX-radius+1, playerX+radius
	startZ, endZ := playerZ-radius-1, playerZ+radius
	changed := false
	patchMinX, patchMinY, patchMaxX, patchMaxY := 128, 128, -1, -1
	for imgX := startX; imgX < endX; imgX++ {
		if imgX&15 != step {
			continue
		}
		previousHeight := 0.0
		for imgZ := startZ; imgZ < endZ; imgZ++ {
			if imgX < 0 || imgZ < -1 || imgX >= 128 || imgZ >= 128 {
				continue
			}
			dx, dz := imgX-playerX, imgZ-playerZ
			distanceSquared := dx*dx + dz*dz
			ditherBlack := distanceSquared > (radius-2)*(radius-2)
			sampleX := (int(data.CenterX)/factor + imgX - 64) * factor
			sampleZ := (int(data.CenterZ)/factor + imgZ - 64) * factor
			if !tx.mapSampleReadable(sampleX, sampleZ, factor) {
				// A region leaves pixels of columns it does not own as they
				// are.
				continue
			}
			pixel, averageHeight, err := sampleMapPixelShaded(tx, sampleX, sampleZ, factor, imgX, imgZ, previousHeight)
			if err != nil {
				return MapData{}, err
			}
			previousHeight = averageHeight
			if imgZ < 0 || distanceSquared >= radius*radius || ditherBlack && (imgX+imgZ)&1 == 0 {
				continue
			}
			index := imgZ*128 + imgX
			if data.Colors[index] != pixel {
				data.Colors[index], changed = pixel, true
				if len(data.NativeColors) == mapPixelCount*4 {
					c := MapColourRGBA(pixel)
					data.NativeColors[index*4], data.NativeColors[index*4+1] = c.R, c.G
					data.NativeColors[index*4+2], data.NativeColors[index*4+3] = c.B, c.A
				}
				patchMinX, patchMinY = min(patchMinX, imgX), min(patchMinY, imgZ)
				patchMaxX, patchMaxY = max(patchMaxX, imgX), max(patchMaxY, imgZ)
			}
		}
	}
	if changed {
		if err := w.StoreMapData(data); err != nil {
			return MapData{}, err
		}
		width, height := patchMaxX-patchMinX+1, patchMaxY-patchMinY+1
		patch := MapPixelPatch{X: patchMinX, Y: patchMinY, Width: width, Height: height, Colors: make([]byte, width*height)}
		for row := range height {
			copy(patch.Colors[row*width:(row+1)*width], data.Colors[(patchMinY+row)*128+patchMinX:(patchMinY+row)*128+patchMaxX+1])
		}
		data.PixelPatch = &patch
	}
	data.ColorsChanged = changed
	return data, nil
}

// RenderBiomePreview applies Java's WATER_ON_MAP_OUTLINES preview to a new explorer map.
func (h MapTransaction) RenderBiomePreview(id int64) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	data, err := w.MapData(id)
	if err != nil {
		return MapData{}, err
	}
	dimensionID, ok := DimensionID(w.Dimension())
	if !ok || data.Dimension != int32(dimensionID) {
		return data, nil
	}
	factor := 1 << data.Scale
	var watery [mapPixelCount]bool
	for z := range 128 {
		for x := range 128 {
			worldX := (int(data.CenterX)/factor + x - 64) * factor
			worldZ := (int(data.CenterZ)/factor + z - 64) * factor
			watery[z*128+x] = biomeWateryMapOutline(tx.previewBiome(cube.Pos{worldX, 63, worldZ}))
		}
	}
	changed := false
	for x := 1; x < 127; x++ {
		for z := 1; z < 127; z++ {
			waterCount := 0
			for dx := -1; dx <= 1; dx++ {
				for dz := -1; dz <= 1; dz++ {
					if (dx != 0 || dz != 0) && watery[(z+dz)*128+x+dx] {
						waterCount++
					}
				}
			}
			brightness, colorID := byte(3), byte(0)
			if watery[z*128+x] {
				colorID = 15 // MapColor.COLOR_ORANGE
				if waterCount > 7 && z%2 == 0 {
					switch (x + int(float32(math.Sin(float64(float32(z)))*7.0))) / 8 % 5 {
					case 0, 4:
						brightness = 0
					case 1, 3:
						brightness = 1
					case 2:
						brightness = 2
					}
				} else if waterCount > 7 {
					colorID = 0
				} else if waterCount > 5 {
					brightness = 1
				} else if waterCount > 3 {
					brightness = 0
				} else if waterCount > 1 {
					brightness = 0
				}
			} else if waterCount > 0 {
				colorID = 26 // MapColor.COLOR_BROWN
				if waterCount > 3 {
					brightness = 1
				}
			}
			if colorID != 0 {
				index, pixel := z*128+x, colorID<<2|brightness
				if data.Colors[index] != pixel {
					data.Colors[index], changed = pixel, true
					if len(data.NativeColors) == mapPixelCount*4 {
						c := MapColourRGBA(pixel)
						data.NativeColors[index*4], data.NativeColors[index*4+1] = c.R, c.G
						data.NativeColors[index*4+2], data.NativeColors[index*4+3] = c.B, c.A
					}
				}
			}
		}
	}
	if changed {
		if err := w.StoreMapData(data); err != nil {
			return MapData{}, err
		}
	}
	data.ColorsChanged = changed
	return data, nil
}

func (w *World) RenderMapBiomePreview(id int64) (MapData, error) {
	var data MapData
	var updateErr error
	task := w.Do(func(tx *Tx) { data, updateErr = tx.Maps().RenderBiomePreview(id) })
	if err := task.Wait(context.Background()); err != nil {
		return MapData{}, err
	}
	return data, updateErr
}

func biomeWateryMapOutline(name string) bool {
	switch name {
	case "ocean", "frozen_ocean", "cold_ocean", "lukewarm_ocean", "warm_ocean",
		"deep_ocean", "deep_cold_ocean", "deep_frozen_ocean", "deep_lukewarm_ocean",
		"river", "frozen_river", "swamp", "mangrove_swamp":
		return true
	default:
		return false
	}
}

// mapSampleReadable reports whether the blocks a map pixel is drawn from,
// factor by factor blocks from x and z, may be read: in a region phase, only
// if the region owns their settled columns.
func (tx *Tx) mapSampleReadable(x, z, factor int) bool {
	if tx.region == nil {
		return true
	}
	lo, hi := chunkPosFromBlockPos(cube.Pos{x, 0, z}), chunkPosFromBlockPos(cube.Pos{x + factor - 1, 0, z + factor - 1})
	for cx := lo[0]; cx <= hi[0]; cx++ {
		for cz := lo[1]; cz <= hi[1]; cz++ {
			if tx.region.column(tx.w, ChunkPos{cx, cz}) == nil {
				return false
			}
		}
	}
	return true
}

// previewBiome returns the name of the biome at pos for a biome preview map.
// A region reads the biomes of columns it does not own from the generator
// instead, as Java always does, or none if the generator cannot tell.
func (tx *Tx) previewBiome(pos cube.Pos) string {
	if tx.region == nil || tx.region.column(tx.w, chunkPosFromBlockPos(pos)) != nil {
		return tx.Biome(pos).String()
	}
	provider, ok := tx.w.conf.Generator.(BiomeAtProvider)
	if !ok {
		return ""
	}
	return strings.TrimPrefix(provider.BiomeAt(int32(pos[0]), int32(pos[1]), int32(pos[2])), "minecraft:")
}
