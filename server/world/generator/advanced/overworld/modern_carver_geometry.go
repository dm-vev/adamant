package overworld

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func (f *ModernFeatures) carveCave(c *chunk.Chunk, target world.ChunkPos, config map[string]any, sourceX, sourceZ int32, r *vanilla.Random, minY, maxY int32, mask *carvingMask) {
	count := sampleInt(config["count"], r)
	if count <= 0 {
		return
	}
	yCfg := config["y"].(map[string]any)
	horizCfg := config["horizontal_radius_multiplier"].(map[string]any)
	vertCfg := config["vertical_radius_multiplier"].(map[string]any)
	startVertRaw, hasStartVert := config["start_vertical_radius_multiplier"]
	var startVertCfg map[string]any
	if hasStartVert {
		startVertCfg = startVertRaw.(map[string]any)
	}
	floorCfg := config["floor_level"].(map[string]any)
	roomVertCfg := config["room_vertical_radius_multiplier"].(map[string]any)
	thickCfg := config["thickness"].(map[string]any)
	weirdBias := config["weird_thickness_bias"] == true
	cMinY, cMaxYPlus1 := int32(c.Range()[0]), int32(c.Range()[1])+1
	seaLevel := f.source.SeaLevel()
	for range count {
		x := float64((sourceX << 4) + int32(r.NextInt(16)))
		y := float64(sampleHeight(yCfg, r, cMinY, cMaxYPlus1, seaLevel))
		z := float64((sourceZ << 4) + int32(r.NextInt(16)))
		horizontal := sampleFloat(horizCfg, r)
		vertical := sampleFloat(vertCfg, r)
		startVertical := float32(1)
		if hasStartVert {
			startVertical = sampleFloat(startVertCfg, r)
		}
		floor := float64(sampleFloat(floorCfg, r))
		tunnels := 1
		if r.NextInt(4) == 0 {
			yScale := float64(sampleFloat(roomVertCfg, r))
			thickness := float32(1 + r.NextFloat()*6)
			horizontalRadius := 1.5 + float64(thickness)
			carveCaveEllipsoid(target, x+1, y, z, horizontalRadius, horizontalRadius*yScale, floor, minY, maxY, mask)
			tunnels += int(r.NextInt(4))
		}
		for range tunnels {
			horizontalRotation := r.NextFloat() * float32(2*math.Pi)
			verticalRotation := (r.NextFloat() - 0.5) / 4
			thickness := sampleFloat(thickCfg, r)
			if weirdBias && r.NextInt(10) == 0 {
				thickness *= r.NextFloat()*r.NextFloat()*3 + 1
			}
			maxDistance := int32(112)
			distance := maxDistance - r.NextInt(maxDistance/4)
			tunnelRandom := r.NextLong()
			f.caveTunnel(target, tunnelRandom, x, y, z, float64(horizontal), float64(vertical), float32(thickness), horizontalRotation, verticalRotation, 0, distance, float64(startVertical), floor, minY, maxY, mask)
		}
	}
}

func (f *ModernFeatures) caveTunnel(target world.ChunkPos, seed int64, x, y, z, horizontalRadiusMultiplier, verticalRadiusMultiplier float64, thickness, horizontalRotation, verticalRotation float32, step, distance int32, yScale, floor float64, minY, maxY int32, mask *carvingMask) {
	r := vanilla.NewLegacyRandom(seed)
	split := r.NextInt(distance/2) + distance/4
	steep := r.NextInt(6) == 0
	var yRota, xRota float32
	for current := step; current < distance; current++ {
		hr := 1.5 + float64(vanilla.Sin(float64(float32(math.Pi)*float32(current)/float32(distance)))*thickness)
		vr := hr * yScale
		cosX := vanilla.Cos(float64(verticalRotation))
		x += float64(vanilla.Cos(float64(horizontalRotation)) * cosX)
		y += float64(vanilla.Sin(float64(verticalRotation)))
		z += float64(vanilla.Sin(float64(horizontalRotation)) * cosX)
		if steep {
			verticalRotation *= .92
		} else {
			verticalRotation *= .7
		}
		verticalRotation += xRota * .1
		horizontalRotation += yRota * .1
		xRota *= .9
		yRota *= .75
		xRota += (r.NextFloat() - r.NextFloat()) * r.NextFloat() * 2
		yRota += (r.NextFloat() - r.NextFloat()) * r.NextFloat() * 4
		if current == split && thickness > 1 {
			f.caveTunnel(target, r.NextLong(), x, y, z, horizontalRadiusMultiplier, verticalRadiusMultiplier, r.NextFloat()*.5+.5, horizontalRotation-float32(math.Pi/2), verticalRotation/3, current, distance, 1, floor, minY, maxY, mask)
			f.caveTunnel(target, r.NextLong(), x, y, z, horizontalRadiusMultiplier, verticalRadiusMultiplier, r.NextFloat()*.5+.5, horizontalRotation+float32(math.Pi/2), verticalRotation/3, current, distance, 1, floor, minY, maxY, mask)
			return
		}
		if r.NextInt(4) != 0 {
			if !carverCanReach(target, x, z, current, distance, thickness) {
				return
			}
			carveCaveEllipsoid(target, x, y, z, hr*horizontalRadiusMultiplier, vr*verticalRadiusMultiplier, floor, minY, maxY, mask)
		}
	}
}

func carverCanReach(target world.ChunkPos, x, z float64, current, total int32, thickness float32) bool {
	midX, midZ := float64((int32(target[0])<<4)+8), float64((int32(target[1])<<4)+8)
	dx, dz := x-midX, z-midZ
	remaining := float64(total - current)
	rr := float64(thickness + 2.0 + 16.0)
	return dx*dx+dz*dz-remaining*remaining <= rr*rr
}

func carveCaveEllipsoid(target world.ChunkPos, x, y, z, horizontalRadius, verticalRadius, floor float64, minY, maxY int32, mask *carvingMask) {
	if minY > maxY || mask.height <= 0 || !(horizontalRadius > 0) || math.IsInf(horizontalRadius, 0) || !(verticalRadius > 0) || math.IsInf(verticalRadius, 0) {
		return
	}
	centerX, centerZ := float64((int32(target[0])<<4)+8), float64((int32(target[1])<<4)+8)
	if math.Abs(x-centerX) > 16+horizontalRadius*2 || math.Abs(z-centerZ) > 16+horizontalRadius*2 {
		return
	}
	chunkMinX, chunkMinZ := int32(target[0])<<4, int32(target[1])<<4
	minX := maxInt(int(math.Floor(x-horizontalRadius))-int(chunkMinX)-1, 0)
	maxX := minInt(int(math.Floor(x+horizontalRadius))-int(chunkMinX), 15)
	minZ := maxInt(int(math.Floor(z-horizontalRadius))-int(chunkMinZ)-1, 0)
	maxZ := minInt(int(math.Floor(z+horizontalRadius))-int(chunkMinZ), 15)
	minCarveY := int32(maxInt(int(math.Floor(y-verticalRadius))-1, int(minY)))
	maxCarveY := int32(minInt(int(math.Floor(y+verticalRadius))+1, int(maxY)))
	mHeight, mMinY := int(mask.height), int(mask.minY)
	mBits := mask.bits
	for lx := minX; lx <= maxX; lx++ {
		wx := chunkMinX + int32(lx)
		xd := (float64(wx) + .5 - x) / horizontalRadius
		xd2 := xd * xd
		if xd2 >= 1 {
			continue
		}
		for lz := minZ; lz <= maxZ; lz++ {
			wz := chunkMinZ + int32(lz)
			zd := (float64(wz) + .5 - z) / horizontalRadius
			zd2 := zd * zd
			if xd2+zd2 >= 1 {
				continue
			}
			colBase := (lz+(lx<<4))*mHeight - mMinY
			for wy := maxCarveY; wy > minCarveY; wy-- {
				yd := (float64(wy) - .5 - y) / verticalRadius
				if yd <= floor || xd2+yd*yd+zd2 >= 1 {
					continue
				}
				idx := colBase + int(wy)
				mBits[idx>>6] |= uint64(1) << uint(idx&63)
			}
		}
	}
}

func carveCanyonEllipsoid(target world.ChunkPos, x, y, z, horizontalRadius, verticalRadius float64, cMinY int32, width []float32, minY, maxY int32, mask *carvingMask) {
	if minY > maxY || mask.height <= 0 || !(horizontalRadius > 0) || math.IsInf(horizontalRadius, 0) || !(verticalRadius > 0) || math.IsInf(verticalRadius, 0) {
		return
	}
	centerX, centerZ := float64((int32(target[0])<<4)+8), float64((int32(target[1])<<4)+8)
	if math.Abs(x-centerX) > 16+horizontalRadius*2 || math.Abs(z-centerZ) > 16+horizontalRadius*2 {
		return
	}
	chunkMinX, chunkMinZ := int32(target[0])<<4, int32(target[1])<<4
	minX := maxInt(int(math.Floor(x-horizontalRadius))-int(chunkMinX)-1, 0)
	maxX := minInt(int(math.Floor(x+horizontalRadius))-int(chunkMinX), 15)
	minZ := maxInt(int(math.Floor(z-horizontalRadius))-int(chunkMinZ)-1, 0)
	maxZ := minInt(int(math.Floor(z+horizontalRadius))-int(chunkMinZ), 15)
	minCarveY := int32(maxInt(int(math.Floor(y-verticalRadius))-1, int(minY)))
	maxCarveY := int32(minInt(int(math.Floor(y+verticalRadius))+1, int(maxY)))
	if maxCarveY > cMinY+int32(len(width)) {
		maxCarveY = cMinY + int32(len(width))
	}
	mHeight, mMinY := int(mask.height), int(mask.minY)
	mBits := mask.bits
	for lx := minX; lx <= maxX; lx++ {
		wx := chunkMinX + int32(lx)
		xd := (float64(wx) + .5 - x) / horizontalRadius
		xd2 := xd * xd
		if xd2 >= 1 {
			continue
		}
		for lz := minZ; lz <= maxZ; lz++ {
			wz := chunkMinZ + int32(lz)
			zd := (float64(wz) + .5 - z) / horizontalRadius
			xz2 := xd2 + zd*zd
			if xz2 >= 1 {
				continue
			}
			colBase := (lz+(lx<<4))*mHeight - mMinY
			for wy := maxCarveY; wy > minCarveY; wy-- {
				idxW := wy - cMinY - 1
				if idxW < 0 {
					break
				}
				yd := (float64(wy) - .5 - y) / verticalRadius
				if xz2*float64(width[idxW])+yd*yd/6 >= 1 {
					continue
				}
				idx := colBase + int(wy)
				mBits[idx>>6] |= uint64(1) << uint(idx&63)
			}
		}
	}
}

func (f *ModernFeatures) carveCanyon(c *chunk.Chunk, target world.ChunkPos, config map[string]any, sourceX, sourceZ int32, r *vanilla.Random, minY, maxY int32, mask *carvingMask) {
	shape := config["shape"].(map[string]any)
	x := float64((sourceX << 4) + int32(r.NextInt(16)))
	y := float64(sampleHeight(config["y"].(map[string]any), r, int32(c.Range()[0]), int32(c.Range()[1])+1, f.source.SeaLevel()))
	z := float64((sourceZ << 4) + int32(r.NextInt(16)))
	rotation := r.NextFloat() * float32(2*math.Pi)
	vertical := sampleFloat(config["vertical_rotation"].(map[string]any), r)
	yScale := float64(sampleFloatValue(shape["y_scale"], r))
	thickness := sampleFloat(shape["thickness"].(map[string]any), r)
	distance := int32(112 * sampleFloat(shape["distance_factor"].(map[string]any), r))
	f.canyonTunnel(c, target, r.NextLong(), x, y, z, thickness, rotation, vertical, 0, distance, yScale, shape, minY, maxY, mask)
}

func (f *ModernFeatures) canyonTunnel(c *chunk.Chunk, target world.ChunkPos, seed int64, x, y, z float64, thickness, rotation, vertical float32, step, distance int32, yScale float64, shape map[string]any, minY, maxY int32, mask *carvingMask) {
	if distance <= 0 {
		return
	}
	r := vanilla.NewLegacyRandom(seed)
	cMinY := int32(c.Range()[0])
	height := int(c.Range()[1] - c.Range()[0] + 1)
	var widthBuf [512]float32
	var width []float32
	if height <= len(widthBuf) {
		width = widthBuf[:height]
	} else {
		width = make([]float32, height)
	}
	factor := float32(1)
	smooth := int32(featureNumber(shape["width_smoothness"]))
	if smooth <= 0 {
		panic("overworld: invalid canyon width smoothness")
	}
	for i := range width {
		if i == 0 || r.NextInt(smooth) == 0 {
			factor = 1 + r.NextFloat()*r.NextFloat()
		}
		width[i] = factor * factor
	}
	horizFactorCfg := shape["horizontal_radius_factor"].(map[string]any)
	vDefault, _ := shape["vertical_radius_default_factor"].(float64)
	vCenter, _ := shape["vertical_radius_center_factor"].(float64)
	vDef32, vCen32 := float32(vDefault), float32(vCenter)
	var yRota, xRota float32
	for current := step; current < distance; current++ {
		hr := 1.5 + float64(vanilla.Sin(float64(float32(current)*float32(math.Pi)/float32(distance)))*thickness)
		vr := hr * yScale
		hr *= float64(sampleFloat(horizFactorCfg, &r))
		center := float32(1) - float32(math.Abs(float64(float32(.5)-float32(current)/float32(distance))))*2
		factor := vDef32 + vCen32*center
		vr = float64(factor) * vr * float64(float32(.75)+float32(.25)*r.NextFloat())
		cosV := vanilla.Cos(float64(vertical))
		sinV := vanilla.Sin(float64(vertical))
		x += float64(vanilla.Cos(float64(rotation)) * cosV)
		y += float64(sinV)
		z += float64(vanilla.Sin(float64(rotation)) * cosV)
		vertical *= .7
		vertical += xRota * .05
		rotation += yRota * .05
		xRota *= .8
		yRota *= .5
		xRota += (r.NextFloat() - r.NextFloat()) * r.NextFloat() * 2
		yRota += (r.NextFloat() - r.NextFloat()) * r.NextFloat() * 4
		if r.NextInt(4) != 0 {
			if !carverCanReach(target, x, z, current, distance, thickness) {
				return
			}
			carveCanyonEllipsoid(target, x, y, z, hr, vr, cMinY, width, minY, maxY, mask)
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
