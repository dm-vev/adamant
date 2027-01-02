package entity

import "github.com/dm-vev/adamant/server/world"

type raidSpawn struct {
	t      hostileType
	raidID int64
	wave   int
	leader bool
}

func (c raidSpawn) Apply(d *world.EntityData) {
	c.t.Apply(d)
	r := d.Data.(raiderBehaviour).raider()
	r.raidID, r.raidWave, r.raidLeader = c.raidID, c.wave, c.leader
}

// newRaidSpawner installs the raid before publishing the handle to the world.
func newRaidSpawner(opts world.EntitySpawnOpts, id string, raidID int64, wave int, leader bool) *world.EntityHandle {
	if id == entityWitchType.EncodeEntity() {
		return opts.New(entityWitchType, witchConfig{RaidID: raidID, RaidWave: wave, RaidLeader: leader})
	}
	if !hostileRaidMob(id) {
		return nil
	}
	t := hostileTypeFor(id)
	return opts.New(t, raidSpawn{t: t, raidID: raidID, wave: wave, leader: leader})
}
