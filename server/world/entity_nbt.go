package world

import (
	"encoding/binary"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// entityFromData reads an entity from the decoded NBT data passed and returns
// an EntityHandle, or nil if the data has a position or rotation Java
// Entity.load refuses to load the entity with.
func entityFromData(t EntityType, id int64, data map[string]any) *EntityHandle {
	if !entityNBTLoadable(data) {
		return nil
	}
	var typeID string
	if t != nil {
		typeID = t.EncodeEntity()
	}
	handle := &EntityHandle{
		t:         t,
		typeID:    typeID,
		typeBit:   entityTypeBit(typeID),
		cond:      sync.NewCond(&sync.Mutex{}),
		worldless: &atomic.Bool{},
		closed:    make(chan struct{}),
		data:      EntityData{AlwaysShowNameTag: true},
	}
	binary.LittleEndian.PutUint64(handle.id[8:], uint64(id))
	handle.decodeNBT(data)
	t.DecodeNBT(data, &handle.data)
	return handle
}

// decodeNBT restores the shared fields and the identity of a newly loaded actor.
func (e *EntityHandle) decodeNBT(m map[string]any) {
	e.applyNBT(m, nil)
	// Only restore identity and passenger links on initial load. A patch
	// must not invalidate the world's indexes or reconnect a dismounted rider.
	state := entityNBTState(m)
	if words, ok := state["UUID"].([]int32); ok && len(words) == 4 {
		var id uuid.UUID
		for i, word := range words {
			binary.BigEndian.PutUint32(id[i*4:], uint32(word))
		}
		if binary.LittleEndian.Uint64(id[8:]) == binary.LittleEndian.Uint64(e.id[8:]) {
			e.id = id
		}
	}
	if words, ok := state["VehicleUUID"].([]int32); ok && len(words) == 4 {
		for i, word := range words {
			binary.BigEndian.PutUint32(e.pendingVehicle[i*4:], uint32(word))
		}
	}
}

func entityNBTState(m map[string]any) map[string]any {
	state, ok := m["adamant:state"].(map[string]any)
	if !ok {
		state, _ = m["adamant:java"].(map[string]any)
	}
	return state
}

// applyNBT reads the full snapshot on load. During a merge, only read fields
// touched by the patch: native floats and short tick counts can be less
// precise than the current live values.
func (e *EntityHandle) applyNBT(m, patch map[string]any) {
	changed := func(key string) bool {
		if patch == nil {
			return true
		}
		_, ok := patch[key]
		return ok
	}

	e.data.NativeNBT = CloneNativeEntityNBT(m)
	if changed("Pos") {
		e.data.Pos = clampEntityPos(readVec3(m, "Pos"))
	}
	if changed("Motion") {
		e.data.Vel = readVec3(m, "Motion")
		for i, v := range e.data.Vel {
			// Java Entity.load drops a motion over 10 blocks a tick, which
			// would sweep the collision of the entity over that many blocks.
			// One that is not a number goes the same way.
			if !(math.Abs(v) <= 10) {
				e.data.Vel[i] = 0
			}
		}
	}
	if changed("Rotation") {
		e.data.Rot = readRotation(m)
	} else {
		if changed("Yaw") {
			e.data.Rot[0] = entityNBTNumber(m["Yaw"])
		}
		if changed("Pitch") {
			e.data.Rot[1] = entityNBTNumber(m["Pitch"])
		}
	}
	if changed("Age") {
		age, _ := nativeEntityNBTInt(m["Age"])
		e.data.Age = time.Duration(max(math.MinInt16, min(age, math.MaxInt16))) * entityTick
	}
	if changed("Fire") {
		fire, _ := nativeEntityNBTInt(m["Fire"])
		e.data.FireDuration = time.Duration(max(0, min(fire, math.MaxInt16))) * entityTick
	}
	if changed("OnGround") {
		ground, _ := nativeEntityNBTInt(m["OnGround"])
		e.data.OnGround = ground != 0
	}
	if changed("FallDistance") {
		e.data.FallDistance = entityFallDistance(entityNBTNumber(m["FallDistance"]))
	}
	if changed("NameTag") || changed("CustomName") {
		e.data.Name, _ = m["NameTag"].(string)
		if e.data.Name == "" {
			e.data.Name, _ = m["CustomName"].(string)
		}
	}
	if changed("CustomNameVisible") {
		visible, present := nativeEntityNBTInt(m["CustomNameVisible"])
		e.data.AlwaysShowNameTag = !present || visible != 0
	}
	if changed("adamant:state") || changed("adamant:java") {
		e.data.SpawnReason, _ = entityNBTState(m)["SpawnReason"].(string)
	}
	if ecsNBT, ok := m["adamant:ecs"].(map[string]any); ok && changed("adamant:ecs") {
		e.data.Components.DecodeNBT(ecsNBT)
	}
}

// clampEntityPos clamps the position of an entity being loaded into the
// bounds Java Entity.load holds it to.
func clampEntityPos(pos mgl64.Vec3) mgl64.Vec3 {
	bounds := [3]float64{3.0000512e7, 2e7, 3.0000512e7}
	for i, bound := range bounds {
		// Like Mth.clamp, a position that is not a number stays so.
		if pos[i] < -bound {
			pos[i] = -bound
		} else if pos[i] > bound {
			pos[i] = bound
		}
	}
	return pos
}

// entityNBTLoadable reports whether Java Entity.load would load an entity
// with the native NBT passed: it refuses a position that is not a number, or
// a rotation that is not finite.
func entityNBTLoadable(m map[string]any) bool {
	pos, rot := clampEntityPos(readVec3(m, "Pos")), readRotation(m)
	for _, v := range [...]float64{pos[0], pos[1], pos[2], rot[0], rot[1]} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

const entityTick = time.Second / 20

// entityFallDistance keeps invalid or unrepresentable distances out of both
// the live fall calculation and the native float tag.
func entityFallDistance(distance float64) float64 {
	if distance >= 0 && distance <= math.MaxFloat32 {
		return distance
	}
	return 0
}

// encodeNBT builds a detached snapshot of the shared and retained actor data.
func (e *EntityHandle) encodeNBT() map[string]any {
	data := make(map[string]any, max(16, len(e.data.NativeNBT)))
	for key, value := range e.data.NativeNBT {
		switch key {
		case blockRegistryNBTKey, "Pos", "Motion", "Rotation", "adamant:ecs":
			// Do not deep-copy lists and compounds about to be replaced.
		case "CustomName", "CustomNameVisible":
			// Written below only when the live state needs them.
		case "UniqueID":
			// MCDB supplies the actor ID separately on new entities.
			data[key] = e.UniqueID()
		default:
			data[key] = cloneNativeEntityNBTValue(value, false)
		}
	}
	data["Pos"] = []float32{float32(e.data.Pos[0]), float32(e.data.Pos[1]), float32(e.data.Pos[2])}
	data["Motion"] = []float32{float32(e.data.Vel[0]), float32(e.data.Vel[1]), float32(e.data.Vel[2])}
	// BDS saves the rotation as a list; Yaw and Pitch are kept for
	// earlier Adamant versions.
	data["Rotation"] = []float32{float32(e.data.Rot[0]), float32(e.data.Rot[1])}
	data["Yaw"] = float32(e.data.Rot[0])
	data["Pitch"] = float32(e.data.Rot[1])
	data["Fire"] = int16(max(0, min(e.data.FireDuration/entityTick, math.MaxInt16)))
	data["Age"] = int16(max(math.MinInt16, min(e.data.Age/entityTick, math.MaxInt16)))
	data["OnGround"] = byte(0)
	if e.data.OnGround {
		data["OnGround"] = byte(1)
	}
	data["FallDistance"] = float32(entityFallDistance(e.data.FallDistance))
	data["NameTag"] = e.data.Name
	if e.data.Name != "" {
		data["CustomName"] = e.data.Name
		data["CustomNameVisible"] = byte(1)
	}
	if !e.data.AlwaysShowNameTag {
		data["CustomNameVisible"] = byte(0)
	}
	if e.data.SpawnReason != "" || binary.BigEndian.Uint64(e.id[:8]) != 0 || e.data.Riding != nil || e.pendingVehicle != uuid.Nil || data["adamant:state"] != nil || data["adamant:java"] != nil {
		extraData := entityNBTState(data)
		if extraData == nil {
			extraData = make(map[string]any, 4)
		}
		if e.data.SpawnReason != "" {
			extraData["SpawnReason"] = e.data.SpawnReason
		} else {
			delete(extraData, "SpawnReason")
		}
		if binary.BigEndian.Uint64(e.id[:8]) != 0 {
			words := make([]int32, 4)
			for i := range words {
				words[i] = int32(binary.BigEndian.Uint32(e.id[i*4:]))
			}
			extraData["UUID"] = words
		} else {
			delete(extraData, "UUID")
		}
		delete(extraData, "VehicleUUID")
		vehicle := e.pendingVehicle
		if e.data.Riding != nil {
			vehicle = e.data.Riding.id
		}
		if vehicle != uuid.Nil {
			words := make([]int32, 4)
			for i := range words {
				words[i] = int32(binary.BigEndian.Uint32(vehicle[i*4:]))
			}
			extraData["VehicleUUID"] = words
		}
		delete(data, "adamant:java")
		data["adamant:state"] = extraData
	}
	if ecsNBT := e.data.Components.EncodeNBT(); len(ecsNBT) > 0 {
		data["adamant:ecs"] = CloneNativeEntityNBT(ecsNBT)
	}
	return data
}

func entityNBTNumber(value any) float64 {
	switch v := value.(type) {
	case float32:
		return float64(v)
	case float64:
		return v
	default:
		n, _ := nativeEntityNBTInt(value)
		return float64(n)
	}
}

// readEntityFloats accepts both typed input and the lists returned by the
// binary NBT decoder. Keep doubles intact until after load validation.
func readEntityFloats(value any, dst []float64) bool {
	switch list := value.(type) {
	case []any:
		if len(list) != len(dst) {
			return false
		}
		for i, v := range list {
			dst[i] = entityNBTNumber(v)
		}
	case []float32:
		if len(list) != len(dst) {
			return false
		}
		for i, v := range list {
			dst[i] = float64(v)
		}
	case []float64:
		if len(list) != len(dst) {
			return false
		}
		copy(dst, list)
	default:
		return false
	}
	return true
}

func readVec3(m map[string]any, key string) (v mgl64.Vec3) {
	readEntityFloats(m[key], v[:])
	return v
}

// readRotation reads the rotation BDS saves as a list of yaw and pitch, or
// the Yaw and Pitch earlier Adamant versions saved.
func readRotation(m map[string]any) cube.Rotation {
	var rot cube.Rotation
	if !readEntityFloats(m["Rotation"], rot[:]) {
		rot = cube.Rotation{entityNBTNumber(m["Yaw"]), entityNBTNumber(m["Pitch"])}
	}
	return rot
}
