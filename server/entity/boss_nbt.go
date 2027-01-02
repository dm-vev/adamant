package entity

import (
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
)

const (
	wardenBaseMovementSpeed  = float64(float32(0.3))
	phantomBaseMovementSpeed = 0.7
	witherBaseMovementSpeed  = float64(float32(0.6))
)

func nativeBossMovementSpeed(n map[string]any, fallback float64) float64 {
	attributes, _ := n["Attributes"].([]any)
	for _, value := range attributes {
		attribute, ok := value.(map[string]any)
		if !ok || attribute["Name"] != "minecraft:movement" {
			continue
		}
		if current, ok := attribute["Current"]; ok {
			v := nativeNBTNumber(current)
			if !isFiniteFloat(v) {
				return fallback
			}
			return max(0, min(1024, v))
		}
	}
	return fallback
}

func nativeBossHealth(n map[string]any, fallback float64) float64 {
	for _, attr := range readNativeMobAttributes(n) {
		if attr.Name == "minecraft:health" && isFiniteFloat(attr.Current) && attr.Current > 0 {
			return attr.Current
		}
	}
	if _, ok := n["Health"]; ok {
		h := float64(nbtconv.Float32(n, "Health"))
		if isFiniteFloat(h) && h > 0 {
			return h
		}
	}
	return fallback
}

func encodeBossNBT(d *world.EntityData, attrs []nativeMobAttr, state map[string]any) map[string]any {
	native := cloneNativeMobNBT(d.NativeNBT)
	if native == nil {
		native = make(map[string]any)
	}
	native["Attributes"] = encodeNativeMobAttributes(readNativeMobAttributes(d.NativeNBT), attrs)
	return mergeNativeMobExtraState(native, state)
}

var _ world.EntityType = wardenType{}
var _ Living = (*warden)(nil)
