package effect

import (
	"maps"
	"sync"
	"sync/atomic"
)

type effectRegistrySnapshot struct {
	byID      []Type
	extraByID map[int]Type
	byType    map[Type]int
}

const maxDirectEffectID = 256

// Register registers an Effect with a specific ID, Bedrock's numbering of
// effects, which the world format saves effects by and Bedrock clients are
// sent. An Effect instance may be created by creating a struct instance in
// this package like effect.regeneration{}.
func Register(id int, e Type) {
	effectMu.Lock()
	defer effectMu.Unlock()

	effects[id] = e
	effectIds[e] = id
	publishEffectSnapshotLocked()
}

// init registers all implemented effects.
func init() {
	entries := [...]struct {
		id int
		e  Type
	}{
		{1, Speed},
		{2, Slowness},
		{3, Haste},
		{4, MiningFatigue},
		{5, Strength},
		{6, InstantHealth},
		{7, InstantDamage},
		{8, JumpBoost},
		{9, Nausea},
		{10, Regeneration},
		{11, Resistance},
		{12, FireResistance},
		{13, WaterBreathing},
		{14, Invisibility},
		{15, Blindness},
		{16, NightVision},
		{17, Hunger},
		{18, Weakness},
		{19, Poison},
		{20, Wither},
		{21, HealthBoost},
		{22, Absorption},
		{23, Saturation},
		{24, Levitation},
		{25, FatalPoison},
		{26, ConduitPower},
		{27, SlowFalling},
		{28, BadOmen},
		{29, HeroOfTheVillage},
		{30, Darkness},
		{31, TrialOmen},
		{32, RaidOmen},
		{33, WindCharged},
		{34, Weaving},
		{35, Oozing},
		{36, Infested},
		{37, BreathOfTheNautilus},
		{38, Freezing},
	}
	effectMu.Lock()
	for _, entry := range entries {
		effects[entry.id] = entry.e
		effectIds[entry.e] = entry.id
	}
	publishEffectSnapshotLocked()
	effectMu.Unlock()
}

var (
	effectMu   sync.Mutex
	effects    = map[int]Type{}
	effectIds  = map[Type]int{}
	effectSnap atomic.Pointer[effectRegistrySnapshot]
)

func publishEffectSnapshotLocked() {
	maxID := -1
	for id, e := range effects {
		if e != nil && id >= 0 && id < maxDirectEffectID && id > maxID {
			maxID = id
		}
	}
	var byID []Type
	if maxID >= 0 {
		byID = make([]Type, maxID+1)
	}
	var extra map[int]Type
	for id, e := range effects {
		if e != nil && id >= 0 && id < len(byID) {
			byID[id] = e
		} else {
			if extra == nil {
				extra = make(map[int]Type)
			}
			extra[id] = e
		}
	}
	byType := make(map[Type]int, len(effectIds))
	maps.Copy(byType, effectIds)
	effectSnap.Store(&effectRegistrySnapshot{
		byID:      byID,
		extraByID: extra,
		byType:    byType,
	})
}

// ByID attempts to return an effect by the ID it was registered with. If found, the effect found
// is returned and the bool true.
func ByID(id int) (Type, bool) {
	snap := effectSnap.Load()
	if snap == nil {
		return nil, false
	}
	if id >= 0 && id < len(snap.byID) {
		if e := snap.byID[id]; e != nil {
			return e, true
		}
	}
	if snap.extraByID == nil {
		return nil, false
	}
	e, ok := snap.extraByID[id]
	return e, ok
}

// ID attempts to return the ID an effect was registered with. If found, the id is returned and
// the bool true.
func ID(e Type) (int, bool) {
	if e == nil {
		return 0, false
	}
	snap := effectSnap.Load()
	if snap == nil {
		return 0, false
	}
	id, ok := snap.byType[e]
	return id, ok
}
