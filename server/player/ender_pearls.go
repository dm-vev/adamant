package player

import (
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
)

// vanishEnderPearls ports ThrownEnderPearl.tick's ender_pearls_vanish_on_death
// check: pearls thrown by a player that has died are discarded instead of
// teleporting the respawned player later.
func (p *Player) vanishEnderPearls() {
	if !p.tx.World().GameRuleBool("ender_pearls_vanish_on_death") {
		return
	}
	for e := range p.tx.EntitiesOfType(func(t world.EntityType) bool { return t == entity.EnderPearlType }) {
		pearl, ok := e.(*entity.Ent)
		if !ok {
			continue
		}
		if b, ok := pearl.Behaviour().(*entity.ProjectileBehaviour); ok && b.Owner() == p.H() {
			_ = pearl.CloseIn(p.tx)
		}
	}
}
