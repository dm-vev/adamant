package overworld

func (s *modernSurface) oreVeinMaterial(x, y, z int32, copper, iron, richness, gap float32) (string, bool) {
	for _, vein := range [...]struct {
		density        float32
		ore, raw, fill string
	}{
		{copper, "copper_ore", "raw_copper_block", "granite"},
		{iron, "deepslate_iron_ore", "raw_iron_block", "tuff"},
	} {
		if vein.density <= 0 {
			continue
		}
		random := s.oreRandom.At(x, y, z)
		if random.NextFloat() > vein.density {
			continue
		}
		if random.NextFloat() < richness && gap < 0 {
			if random.NextFloat() < 0.02 {
				return vein.raw, true
			}
			return vein.ore, true
		}
		return vein.fill, true
	}
	return "", false
}

func (s *modernSurface) surfaceMaterial(b string, x, y, z, stoneAbove, stoneBelow, surfaceDepth int, notUnderwater, notUnderDeepWater, onFloor, underFloor, deepUnderFloor, veryDeepUnderFloor bool, gx, gz int, bandNoise float64) string {
	clayNoise := bandNoise >= -0.909 && bandNoise <= -0.5454 || bandNoise >= -0.1818 && bandNoise <= 0.1818 || bandNoise >= 0.5454 && bandNoise <= 0.909
	ceiling := stoneBelow <= 1
	if onFloor {
		if b == "wooded_badlands" && y >= 97+surfaceDepth*2 {
			if clayNoise {
				return "coarse_dirt"
			}
			if notUnderwater {
				return "grass_block"
			}
			return "dirt"
		}
		if (b == "swamp" && y >= 62 && y < modernSeaLevel || b == "mangrove_swamp" && y >= 60 && y < modernSeaLevel) && s.swamp.Sample64(float64(x), 0, float64(z)) >= 0 {
			return "water"
		}
	}
	if b == "badlands" || b == "eroded_badlands" || b == "wooded_badlands" {
		if onFloor {
			if y >= 256 {
				return "orange_terracotta"
			}
			if y+stoneAbove >= 74+surfaceDepth {
				if clayNoise {
					return "terracotta"
				}
				return s.band(y, x, z)
			}
			if notUnderwater {
				if ceiling {
					return "red_sandstone"
				}
				return "red_sand"
			}
			if surfaceDepth > 0 {
				return "orange_terracotta"
			}
			if !notUnderDeepWater {
				return "white_terracotta"
			}
			if ceiling {
				return "stone"
			}
			return "gravel"
		}
		if y+stoneAbove >= 63-surfaceDepth {
			if y+stoneAbove >= 63 && y+stoneAbove < 74+surfaceDepth {
				return "orange_terracotta"
			}
			return s.band(y, x, z)
		}
		if underFloor && notUnderDeepWater {
			return "white_terracotta"
		}
	}
	if onFloor && notUnderwater {
		if b == "frozen_ocean" || b == "deep_frozen_ocean" {
			if surfaceDepth <= 0 {
				return "air"
			}
		}
		if material := s.biomeSurface(b, x, y, z, gx, gz, ceiling, notUnderwater, bandNoise); material != "" {
			return material
		}
	}
	if notUnderDeepWater {
		if onFloor && (b == "frozen_ocean" || b == "deep_frozen_ocean") && surfaceDepth <= 0 {
			return "water"
		}
		if underFloor {
			if material := s.underBiomeSurface(b, x, y, z, gx, gz, ceiling, notUnderwater, bandNoise); material != "" {
				return material
			}
		}
		if deepUnderFloor && (b == "warm_ocean" || b == "beach" || b == "snowy_beach") {
			return "sandstone"
		}
		if veryDeepUnderFloor && b == "desert" {
			return "sandstone"
		}
	}
	if onFloor {
		if b == "frozen_peaks" || b == "jagged_peaks" {
			return "stone"
		}
		if b == "warm_ocean" || b == "lukewarm_ocean" || b == "deep_lukewarm_ocean" {
			if ceiling {
				return "sandstone"
			}
			return "sand"
		}
		if ceiling {
			return "stone"
		}
		return "gravel"
	}
	return ""
}

func (s *modernSurface) frozenPeaksSurface(x, z, gx, gz int) string {
	if surfaceSteep(gx, gz) {
		return "packed_ice"
	}
	if n := s.packedIce.Sample64(float64(x), 0, float64(z)); n >= 0 && n <= 0.2 {
		return "packed_ice"
	}
	if n := s.ice.Sample64(float64(x), 0, float64(z)); n >= 0 && n <= 0.025 {
		return "ice"
	}
	return "snow_block"
}

func (s *modernSurface) biomeSurface(b string, x, y, z, gx, gz int, ceiling, notUnderwater bool, bandNoise float64) string {
	surface := bandNoise / 8.25
	switch b {
	case "frozen_peaks":
		return s.frozenPeaksSurface(x, z, gx, gz)
	case "snowy_slopes":
		if surfaceSteep(gx, gz) {
			return "stone"
		}
		if n := s.powderSnow.Sample64(float64(x), 0, float64(z)); n >= 0.35 && n <= 0.6 {
			return "powder_snow"
		}
		return "snow_block"
	case "jagged_peaks":
		if surfaceSteep(gx, gz) {
			return "stone"
		}
		return "snow_block"
	case "grove":
		if n := s.powderSnow.Sample64(float64(x), 0, float64(z)); n >= 0.35 && n <= 0.6 {
			return "powder_snow"
		}
		return "snow_block"
	case "stony_peaks":
		if n := s.calcite.Sample64(float64(x), 0, float64(z)); n >= -0.0125 && n <= 0.0125 {
			return "calcite"
		}
		return "stone"
	case "stony_shore":
		if n := s.gravel.Sample64(float64(x), 0, float64(z)); n >= -0.05 && n <= 0.05 {
			if ceiling {
				return "stone"
			}
			return "gravel"
		}
		return "stone"
	case "windswept_hills":
		if surface >= 1 {
			return "stone"
		}
	case "beach", "snowy_beach", "warm_ocean", "desert":
		if ceiling {
			return "sandstone"
		}
		return "sand"
	case "dripstone_caves":
		return "stone"
	case "ice_caves":
		return iceCavesSurface(ceiling, surface)
	case "sulfur_caves":
		if material := s.sulfurMaterial(x, y, z); material != "" {
			return material
		}
		return "stone"
	case "windswept_savanna":
		if surface >= 1.75 {
			return "stone"
		}
		if surface >= -0.5 {
			return "coarse_dirt"
		}
	case "windswept_gravelly_hills":
		if surface >= 2 {
			if ceiling {
				return "stone"
			}
			return "gravel"
		}
		if surface >= 1 {
			return "stone"
		}
		if surface >= -1 {
			return "grass_block"
		}
	case "old_growth_pine_taiga", "old_growth_spruce_taiga":
		if surface >= 1.75 {
			return "coarse_dirt"
		}
		if surface >= -0.95 {
			return "podzol"
		}
	case "ice_spikes":
		return "snow_block"
	case "mushroom_fields":
		return "mycelium"
	case "dappled_forest":
		if s.smallPatch.Sample64(float64(x), 0, float64(z)) >= 1.2 {
			return "coarse_dirt"
		}
	}
	if notUnderwater {
		return "grass_block"
	}
	return "dirt"
}

func (s *modernSurface) underBiomeSurface(b string, x, y, z, gx, gz int, ceiling, notUnderwater bool, bandNoise float64) string {
	surface := bandNoise / 8.25
	switch b {
	case "frozen_peaks":
		if surfaceSteep(gx, gz) {
			return "packed_ice"
		}
		if n := s.packedIce.Sample64(float64(x), 0, float64(z)); n >= -0.5 && n <= 0.2 {
			return "packed_ice"
		}
		if n := s.ice.Sample64(float64(x), 0, float64(z)); n >= -0.0625 && n <= 0.025 {
			return "ice"
		}
		if notUnderwater {
			return "snow_block"
		}
	case "snowy_slopes":
		if surfaceSteep(gx, gz) {
			return "stone"
		}
		if n := s.powderSnow.Sample64(float64(x), 0, float64(z)); n >= 0.45 && n <= 0.58 && notUnderwater {
			return "powder_snow"
		}
		if notUnderwater {
			return "snow_block"
		}
	case "jagged_peaks":
		return "stone"
	case "grove":
		if n := s.powderSnow.Sample64(float64(x), 0, float64(z)); n >= 0.45 && n <= 0.58 && notUnderwater {
			return "powder_snow"
		}
	case "stony_peaks":
		if n := s.calcite.Sample64(float64(x), 0, float64(z)); n >= -0.0125 && n <= 0.0125 {
			return "calcite"
		}
		return "stone"
	case "stony_shore":
		if n := s.gravel.Sample64(float64(x), 0, float64(z)); n >= -0.05 && n <= 0.05 {
			if ceiling {
				return "stone"
			}
			return "gravel"
		}
		return "stone"
	case "windswept_hills":
		if surface >= 1 {
			return "stone"
		}
	case "beach", "snowy_beach", "warm_ocean", "desert":
		// SurfaceRuleData shares its sand and sandstone rule between the
		// floor and the blocks under it.
		if ceiling {
			return "sandstone"
		}
		return "sand"
	case "dripstone_caves":
		return "stone"
	case "ice_caves":
		return "packed_ice"
	case "sulfur_caves":
		if material := s.sulfurMaterial(x, y, z); material != "" {
			return material
		}
		return "stone"
	case "mangrove_swamp":
		return "mud"
	case "windswept_savanna":
		if surface >= 1.75 {
			return "stone"
		}
	case "windswept_gravelly_hills":
		if surface >= 2 {
			if ceiling {
				return "stone"
			}
			return "gravel"
		}
		if surface >= 1 {
			return "stone"
		}
		if surface >= -1 {
			return "dirt"
		}
		if ceiling {
			return "stone"
		}
		return "gravel"
	}
	return "dirt"
}

func surfaceSteep(gx, gz int) bool { return gx <= -4 || gz >= 4 }

func (s *modernSurface) sulfurMaterial(x, y, z int) string {
	n := s.sulfurGradient.Sample64(float64(x), float64(y), float64(z))
	if n >= -0.4 && n <= -0.1 {
		return "cinnabar"
	}
	if n >= 0 && n <= 0.4 {
		return "sulfur"
	}
	if n >= 0.4 {
		return "cinnabar"
	}
	return ""
}

func iceCavesSurface(ceiling bool, surface float64) string {
	if ceiling {
		return "packed_ice"
	}
	if surface >= 0.5 {
		return "calcite"
	}
	return "snow_block"
}
