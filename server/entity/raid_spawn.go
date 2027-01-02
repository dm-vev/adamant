package entity

import "github.com/dm-vev/adamant/server/world"

type raidSpawn struct {
	t      world.EntityType
	raidID int64
	wave   int
	leader bool
}

func (c raidSpawn) Apply(d *world.EntityData) {
	// Both witches and illagers initialise their ordinary defaults from
	// empty NBT. Assign membership before the first open and finalization.
	c.t.DecodeNBT(nil, d)
	r := d.Data.(raiderBehaviour).raider()
	r.raidID, r.raidWave, r.raidLeader = c.raidID, c.wave, c.leader
}

// newRaidSpawner installs the raid before publishing the handle to the world.
func newRaidSpawner(opts world.EntitySpawnOpts, id string, raidID int64, wave int, leader bool) *world.EntityHandle {
	if id != "minecraft:witch" && !hostileRaidMob(id) {
		return nil
	}
	t, ok := DefaultRegistry.Lookup(id)
	if !ok {
		return nil
	}
	return opts.New(t, raidSpawn{t: t, raidID: raidID, wave: wave, leader: leader})
}
