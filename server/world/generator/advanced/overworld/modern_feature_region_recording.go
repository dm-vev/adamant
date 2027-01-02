package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// recordsAt reports whether side outputs at p are kept: those of the target
// chunk, or any of the origin being recorded.
func (r *featureRegion) recordsAt(p featurePos) bool {
	return r.inTarget(p) || r.recordingAt(p) != nil
}

// recordingAt returns the step recording what is written at p, if any.
func (r *featureRegion) recordingAt(p featurePos) *originStep {
	if r.recordBeyondOrigin && p.x>>4 == r.writeOriginX && p.z>>4 == r.writeOriginZ {
		return nil
	}
	return r.recording
}

// markPostProcessing marks pos for post-processing in the target chunk or in
// the record of the running origin.
func (r *featureRegion) markPostProcessing(pos cube.Pos) {
	p := featurePos{int32(pos[0]), int32(pos[1]), int32(pos[2])}
	if r.inTarget(p) {
		r.result.MarkForPostProcessing(pos, r.c.Range())
	} else if recording := r.recordingAt(p); recording != nil {
		recording.markers = append(recording.markers, pos)
	}
}

// addEntity adds an entity spawned at pos to the target chunk or to the
// record of the running origin, which spawns it for the chunk it lands in.
func (r *featureRegion) addEntity(pos cube.Pos, spawn func() *world.EntityHandle) {
	p := featurePos{int32(pos[0]), int32(pos[1]), int32(pos[2])}
	if r.inTarget(p) {
		r.result.Entities = append(r.result.Entities, spawn())
	} else if recording := r.recordingAt(p); recording != nil {
		recording.entities = append(recording.entities, recordedEntity{pos: pos, spawn: spawn})
	}
}

// scheduleTick schedules a generated tick in the target chunk or in the
// record of the running origin.
func (r *featureRegion) scheduleTick(tick chunk.ScheduledTick) {
	p := featurePos{int32(tick.Pos[0]), int32(tick.Pos[1]), int32(tick.Pos[2])}
	if r.inTarget(p) {
		r.result.ScheduleTick(tick)
	} else if recording := r.recordingAt(p); recording != nil {
		recording.ticks = append(recording.ticks, tick)
	}
}

func (r *featureRegion) hasBlockActorAt(pos cube.Pos, recording *originStep) bool {
	if len(r.blockActorRecords) != 0 {
		if _, ok := r.blockActorRecords[pos]; ok {
			return true
		}
	}
	if len(r.blockActorData) != 0 {
		if _, ok := r.blockActorData[pos]; ok {
			return true
		}
	}
	if recording != nil && len(recording.actors) != 0 {
		if _, ok := recording.actors[pos]; ok {
			return true
		}
	}
	for _, actor := range r.result.BlockEntities {
		if actor.Pos == pos {
			return true
		}
	}
	return false
}

func (r *featureRegion) removeBlockEntityPayloads(pos cube.Pos) {
	if r.oversizedActorMaps() {
		r.discardActorMaps = true
	}
	if len(r.blockActorRecords) != 0 {
		delete(r.blockActorRecords, pos)
	}
	if len(r.blockActorData) != 0 {
		delete(r.blockActorData, pos)
	}
	if recording := r.recordingAt(featurePos{int32(pos[0]), int32(pos[1]), int32(pos[2])}); recording != nil && len(recording.actors) != 0 {
		delete(recording.actors, pos)
	}
	if len(r.result.BlockEntities) != 0 {
		entities := r.result.BlockEntities
		kept := entities[:0]
		for _, actor := range entities {
			if actor.Pos != pos {
				kept = append(kept, actor)
			}
		}
		r.result.BlockEntities = kept
	}
}
