package world

import (
	"encoding/binary"

	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// EncodeNBT emits the source actor's listener data fields without dropping active selection/travel state.
func (d *VibrationData) EncodeNBT() map[string]any {
	out := map[string]any{"event_delay": int32(max(0, d.TravelTime)), "selector": encodeSelector(d.Selector)}
	if d.HasCurrent {
		out["event"] = encodeVibration(d.Current)
	}
	return out
}

// DecodeVibrationData restores a listener payload. ReloadParticle is true after load, matching Java Data.CODEC.
func DecodeVibrationData(m map[string]any) VibrationData {
	d := VibrationData{ReloadParticle: true}
	if n, ok := m["event_delay"]; ok {
		d.TravelTime = max(0, int(asInt64(n)))
	}
	if e, ok := m["event"].(map[string]any); ok {
		d.Current, d.HasCurrent = decodeVibration(e)
	}
	if selector, ok := m["selector"].(map[string]any); ok {
		d.Selector = decodeSelector(selector)
	}
	return d
}

// EncodeListenerNBT returns the actor's Java-compatible nested NBT field.
func (d *VibrationData) EncodeListenerNBT() map[string]any {
	return map[string]any{"listener": d.EncodeNBT()}
}

func encodeSelector(s VibrationSelector) map[string]any {
	m := map[string]any{"tick": int64(-1)}
	if s.HasCandidate {
		m["event"] = encodeVibration(s.Candidate)
		m["tick"] = s.Tick
	}
	return m
}
func decodeSelector(m map[string]any) VibrationSelector {
	s := VibrationSelector{Tick: -1}
	if n, ok := m["tick"]; ok {
		s.Tick = asInt64(n)
	}
	if e, ok := m["event"].(map[string]any); ok {
		s.Candidate, s.HasCandidate = decodeVibration(e)
	}
	return s
}
func encodeVibration(info VibrationInfo) map[string]any {
	m := map[string]any{"game_event": string(info.Event), "distance": info.Distance, "pos": []float64{info.Position[0], info.Position[1], info.Position[2]}}
	if info.SourceID != uuid.Nil {
		m["source"] = vibrationUUIDNBT(info.SourceID)
	}
	if info.ProjectileOwnerID != uuid.Nil {
		m["projectile_owner"] = vibrationUUIDNBT(info.ProjectileOwnerID)
	}
	return m
}
func decodeVibration(m map[string]any) (VibrationInfo, bool) {
	event, ok := m["game_event"].(string)
	if !ok {
		return VibrationInfo{}, false
	}
	pos, ok := m["pos"].([]float64)
	if !ok || len(pos) != 3 {
		if p, ok := m["pos"].([]any); ok && len(p) == 3 {
			pos = []float64{asFloat64(p[0]), asFloat64(p[1]), asFloat64(p[2])}
		} else {
			return VibrationInfo{}, false
		}
	}
	info := VibrationInfo{Event: GameEvent(event), Distance: float32(asFloat64(m["distance"])), Position: mgl64.Vec3{pos[0], pos[1], pos[2]}}
	info.SourceID = decodeVibrationUUID(m["source"])
	info.ProjectileOwnerID = decodeVibrationUUID(m["projectile_owner"])
	return info, true
}

func vibrationUUIDNBT(id uuid.UUID) []int32 {
	return []int32{
		int32(binary.BigEndian.Uint32(id[0:4])), int32(binary.BigEndian.Uint32(id[4:8])),
		int32(binary.BigEndian.Uint32(id[8:12])), int32(binary.BigEndian.Uint32(id[12:16])),
	}
}

func decodeVibrationUUID(value any) uuid.UUID {
	words, ok := value.([]int32)
	if !ok || len(words) != 4 {
		return uuid.Nil
	}
	var id uuid.UUID
	for i, word := range words {
		binary.BigEndian.PutUint32(id[i*4:], uint32(word))
	}
	return id
}
func asInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case uint32:
		return int64(n)
	case uint64:
		return int64(n)
	default:
		return 0
	}
}
func asFloat64(v any) float64 {
	switch n := v.(type) {
	case float32:
		return float64(n)
	case float64:
		return n
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}
