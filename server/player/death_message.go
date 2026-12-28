package player

import (
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"golang.org/x/text/language"
)

type deathKey string

func (k deathKey) Resolve(language.Tag) string { return "%" + string(k) }

func deathTranslation(key string, params int, fallback string) chat.Translation {
	return chat.Translate(deathKey(key), params, fallback)
}

// Death message translations from the Bedrock en_US.lang death.attack keys.
var (
	deathGeneric         = deathTranslation("death.attack.generic", 1, "%s died")
	deathPlayer          = deathTranslation("death.attack.player", 2, "%s was slain by %s")
	deathMob             = deathTranslation("death.attack.mob", 2, "%s was slain by %s")
	deathArrow           = deathTranslation("death.attack.arrow", 2, "%s was shot by %s")
	deathTrident         = deathTranslation("death.attack.trident", 2, "%s was impaled to death by %s")
	deathFireball        = deathTranslation("death.attack.fireball", 2, "%s was fireballed by %s")
	deathThrown          = deathTranslation("death.attack.thrown", 2, "%s was pummeled by %s")
	deathThorns          = deathTranslation("death.attack.thorns", 2, "%s was killed trying to hurt %s")
	deathFall            = deathTranslation("death.attack.fall", 1, "%s hit the ground too hard")
	deathInFire          = deathTranslation("death.attack.inFire", 1, "%s went up in flames")
	deathOnFire          = deathTranslation("death.attack.onFire", 1, "%s burned to death")
	deathLava            = deathTranslation("death.attack.lava", 1, "%s tried to swim in lava")
	deathMagma           = deathTranslation("death.attack.magma", 1, "%s discovered the floor was lava")
	deathInWall          = deathTranslation("death.attack.inWall", 1, "%s suffocated in a wall")
	deathDrown           = deathTranslation("death.attack.drown", 1, "%s drowned")
	deathOutOfWorld      = deathTranslation("death.attack.outOfWorld", 1, "%s fell out of the world")
	deathExplosion       = deathTranslation("death.attack.explosion", 1, "%s blew up")
	deathExplosionBy     = deathTranslation("death.attack.explosion.player", 2, "%s was blown up by %s")
	deathFireworks       = deathTranslation("death.attack.fireworks", 1, "%s went off with a bang")
	deathMagic           = deathTranslation("death.attack.magic", 1, "%s was killed by magic")
	deathWither          = deathTranslation("death.attack.wither", 1, "%s withered away")
	deathLightning       = deathTranslation("death.attack.lightningBolt", 1, "%s was struck by lightning")
	deathFlyIntoWall     = deathTranslation("death.attack.flyIntoWall", 1, "%s experienced kinetic energy")
	deathStarve          = deathTranslation("death.attack.starve", 1, "%s starved to death")
	deathFreeze          = deathTranslation("death.attack.freeze", 1, "%s froze to death")
	deathCactus          = deathTranslation("death.attack.cactus", 1, "%s was pricked to death")
	deathSweetBerry      = deathTranslation("death.attack.sweetBerry", 1, "%s was poked to death by a sweet berry bush")
	deathAnvil           = deathTranslation("death.attack.anvil", 1, "%s was squashed by a falling anvil")
	deathFallingBlock    = deathTranslation("death.attack.fallingBlock", 1, "%s was squashed by a falling block")
	deathStalactite      = deathTranslation("death.attack.stalactite", 1, "%s was skewered by a falling stalactite")
	deathStalagmite      = deathTranslation("death.attack.stalagmite", 1, "%s was impaled on a stalagmite")
	deathBadRespawnPoint = deathTranslation("death.attack.badRespawnPoint.message", 1, "%s was killed by [Intentional Game Design]")
	deathGenericKill     = deathTranslation("death.attack.genericKill", 1, "%s was killed")
)

var deathByKey = map[string]chat.Translation{
	"death.attack.generic":                 deathGeneric,
	"death.attack.genericKill":             deathGenericKill,
	"death.attack.fall":                    deathFall,
	"death.attack.inFire":                  deathInFire,
	"death.attack.onFire":                  deathOnFire,
	"death.attack.lava":                    deathLava,
	"death.attack.magma":                   deathMagma,
	"death.attack.inWall":                  deathInWall,
	"death.attack.drown":                   deathDrown,
	"death.attack.outOfWorld":              deathOutOfWorld,
	"death.attack.explosion":               deathExplosion,
	"death.attack.fireworks":               deathFireworks,
	"death.attack.magic":                   deathMagic,
	"death.attack.wither":                  deathWither,
	"death.attack.lightningBolt":           deathLightning,
	"death.attack.flyIntoWall":             deathFlyIntoWall,
	"death.attack.starve":                  deathStarve,
	"death.attack.freeze":                  deathFreeze,
	"death.attack.cactus":                  deathCactus,
	"death.attack.sweetBerry":              deathSweetBerry,
	"death.attack.anvil":                   deathAnvil,
	"death.attack.fallingBlock":            deathFallingBlock,
	"death.attack.stalactite":              deathStalactite,
	"death.attack.stalagmite":              deathStalagmite,
	"death.attack.badRespawnPoint.message": deathBadRespawnPoint,
}

var deathByKeyKiller = map[string]chat.Translation{
	"death.attack.player":           deathPlayer,
	"death.attack.mob":              deathMob,
	"death.attack.arrow":            deathArrow,
	"death.attack.trident":          deathTrident,
	"death.attack.fireball":         deathFireball,
	"death.attack.thrown":           deathThrown,
	"death.attack.thorns":           deathThorns,
	"death.attack.explosion":        deathExplosionBy,
	"death.attack.explosion.player": deathExplosionBy,
}

// keyedDeathMessage resolves custom damage sources that declare a Bedrock
// death.attack translation key via DeathMessageKey().
func keyedDeathMessage(victim string, src world.DamageSource) (chat.Translation, []any, bool) {
	keyed, ok := src.(interface{ DeathMessageKey() string })
	if !ok {
		return chat.Translation{}, nil, false
	}
	key := keyed.DeathMessageKey()
	if key == "" {
		return chat.Translation{}, nil, false
	}
	if killer := entity.DamageSourceKiller(src); killer != nil {
		if t, known := deathByKeyKiller[key]; known {
			return t, []any{victim, entityDisplayName(killer)}, true
		}
		return deathTranslation(key+".player", 2, "%s was killed by %s"), []any{victim, entityDisplayName(killer)}, true
	}
	if t, known := deathByKey[key]; known {
		return t, []any{victim}, true
	}
	if key == "death.attack.fireball" {
		return deathTranslation(key, 1, "%s was fireballed"), []any{victim}, true
	}
	return deathTranslation(key, 1, "%s died"), []any{victim}, true
}

// deathMessage ports DamageSource.getLocalizedDeathMessage onto the Bedrock
// death.attack keys: attacker-based messages name the killer, others only the
// victim. pos is the victim's feet, used to tell in-fire from burning damage.
func deathMessage(victim string, pos cube.Pos, src world.DamageSource, tx *world.Tx) (chat.Translation, []any) {
	one := func(t chat.Translation) (chat.Translation, []any) { return t, []any{victim} }
	two := func(t chat.Translation, killer world.Entity) (chat.Translation, []any) {
		return t, []any{victim, entityDisplayName(killer)}
	}
	switch s := src.(type) {
	case entity.ProjectileDamageSource:
		if s.Owner == nil {
			return one(deathGeneric)
		}
		var id string
		if s.Projectile != nil {
			id = s.Projectile.H().Type().EncodeEntity()
		}
		switch {
		case strings.Contains(id, "arrow"):
			return two(deathArrow, s.Owner)
		case id == "minecraft:thrown_trident":
			return two(deathTrident, s.Owner)
		case id == "minecraft:fireball", id == "minecraft:small_fireball":
			return two(deathFireball, s.Owner)
		}
		return two(deathThrown, s.Owner)
	case entity.AttackDamageSource, entity.SpearDamageSource, entity.MaceSmashDamageSource:
		killer := entity.DamageSourceKiller(src)
		if killer == nil {
			return one(deathGeneric)
		}
		if _, ok := killer.(*Player); ok {
			return two(deathPlayer, killer)
		}
		return two(deathMob, killer)
	case enchantment.ThornsDamageSource:
		if s.Owner == nil {
			return one(deathGeneric)
		}
		return two(deathThorns, s.Owner)
	case entity.ExplosionDamageSource:
		if explosionEntityID(s.Source) == "minecraft:fireworks_rocket" {
			return one(deathFireworks)
		}
		if causing := world.ExplosionCausingEntity(s.Source, tx); causing != nil {
			return two(deathExplosionBy, causing)
		}
		return one(deathExplosion)
	case entity.FallDamageSource:
		return one(deathFall)
	case entity.GlideDamageSource:
		return one(deathFlyIntoWall)
	case entity.SuffocationDamageSource:
		return one(deathInWall)
	case entity.DrowningDamageSource:
		return one(deathDrown)
	case entity.FreezeDamageSource, effect.FreezingDamageSource:
		return one(deathFreeze)
	case entity.VoidDamageSource:
		return one(deathOutOfWorld)
	case entity.LightningDamageSource:
		return one(deathLightning)
	case block.LavaDamageSource:
		return one(deathLava)
	case block.MagmaDamageSource:
		return one(deathMagma)
	case block.StalagmiteDamageSource:
		return one(deathStalagmite)
	case block.DamageSource:
		switch s.Block.(type) {
		case block.Cactus:
			return one(deathCactus)
		case block.SweetBerries:
			return one(deathSweetBerry)
		case block.Anvil:
			return one(deathAnvil)
		case block.PointedDripstone, block.SulfurSpike:
			return one(deathStalactite)
		}
		return one(deathFallingBlock)
	case block.FireDamageSource:
		// Fire and campfire contact is IN_FIRE; damage while merely burning is ON_FIRE.
		switch tx.Block(pos).(type) {
		case block.Fire, block.Campfire:
			return one(deathInFire)
		}
		return one(deathOnFire)
	case effect.WitherDamageSource:
		return one(deathWither)
	case effect.InstantDamageSource, effect.PoisonDamageSource:
		return one(deathMagic)
	case StarvationDamageSource:
		return one(deathStarve)
	}
	if t, args, ok := keyedDeathMessage(victim, src); ok {
		return t, args
	}
	return one(deathGeneric)
}

// explosionEntityID returns the type of the entity that exploded, if any.
func explosionEntityID(src world.ExplosionSource) string {
	var e world.Entity
	switch s := src.(type) {
	case world.EntityExplosionSource:
		e = s.Entity
	case *world.EntityExplosionSource:
		e = s.Entity
	}
	if e == nil {
		return ""
	}
	return e.H().Type().EncodeEntity()
}

// entityDisplayName is Entity.getDisplayName: players use their name, named
// mobs their custom name, and other entities their translated type name,
// as mobName returns it.
func entityDisplayName(e world.Entity) any {
	if p, ok := e.(*Player); ok {
		return p.Name()
	}
	if named, ok := e.(interface{ NameTag() string }); ok && named.NameTag() != "" {
		return named.NameTag()
	}
	return mobName(strings.TrimPrefix(e.H().Type().EncodeEntity(), "minecraft:"))
}

// mobName returns the name of a mob in a death message, of the ID of its
// type without minecraft:: a translation of the name of the type, which
// clients look up, with the ID in words as its fallback for the console,
// which looks no key up, as cave_spider shows as Cave Spider.
func mobName(id string) text.Text {
	return text.Translate("entity."+id+".name", inWords(id))
}

// inWords returns the ID of a type in words, each with a capital letter.
func inWords(id string) string {
	words := strings.Split(id, "_")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// broadcastDeathMessage sends the death message to every player in the world
// when the show_death_messages gamerule allows it.
func (p *Player) broadcastDeathMessage(src world.DamageSource) {
	w := p.tx.World()
	if !w.GameRuleBool("show_death_messages") {
		return
	}
	t, args := deathMessage(p.Name(), cube.PosFromVec3(p.Position()), src, p.tx)
	p.tx.WholeWorld(func(tx *world.Tx) {
		for e := range tx.Players() {
			if other, ok := e.(*Player); ok {
				other.Messaget(t, args...)
			}
		}
	})
}
