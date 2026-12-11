package session

import (
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// The players of the clients a session lists are those of the Roster of
// its Config: the Roster lists and unlists them, in an order of its own,
// through the ListPlayer and UnlistPlayer of each session listed. Bedrock
// sessions share a pre-encoded PlayerList entry with their skin and abilities;
// players of other protocols (such as Java Edition) are listed with their
// handle's runtime ID and a valid fallback Steve skin.

// roster returns the Roster of the session: that of its Config, or an
// empty one for a session made without New.
func (s *Session) roster() *client.Roster {
	if s.conf.Roster == nil {
		return new(client.Roster)
	}
	return s.conf.Roster
}

// ListPlayer lists p to the client of s: it maps the entity of p to a
// runtime ID of s, and writes its player list entry (and abilities for a
// Bedrock session other than s). Players of non-Bedrock protocols are listed
// using p.Identity and a fallback Steve skin. The session counts itself open
// from when it is shown itself.
func (s *Session) ListPlayer(p client.Listed) {
	o, ok := p.Client.(*Session)
	if !ok {
		s.listForeignPlayer(p)
		return
	}
	runtimeID(o, s)
	sendSessionTo(o, s)
	if o == s {
		sessionsOpen.Add(1)
	}
}

// UnlistPlayer removes p from the player list of the client of s, and the
// runtime ID of its entity. The session counts itself closed once it is
// shown itself unlisted.
func (s *Session) UnlistPlayer(p client.Listed) {
	o, ok := p.Client.(*Session)
	if !ok {
		s.unlistForeignPlayer(p)
		return
	}
	unsendSessionFrom(o, s)
	if o == s {
		sessionsOpen.Add(-1)
	}
}

// sendAbilities updates player-list permissions even for clients in another
// dimension. The payload was built on the target player's world owner.
func (s *Session) sendAbilities(data mc.AbilityData) {
	s.roster().Update(func(players []client.Listed) {
		for _, p := range players {
			if other, ok := p.Client.(*Session); ok && other != s {
				other.writePacket(&mc.UpdateAbilitiesPacket{AbilityData: data})
			}
		}
	})
}

// sendSessionTo writes the player list entry of s to the session to, and
// the abilities of s if to is another session.
func sendSessionTo(s, to *Session) {
	to.writePacket(s.playerListEntry())
	if data := s.abilities.Load(); data != nil && s != to {
		to.writePacket(&mc.UpdateAbilitiesPacket{AbilityData: *data})
	}
}

// fallbackSteveSkin is a valid opaque 64x64 fallback skin sent in
// PlayerListPacket for players of non-Bedrock protocols (e.g. Java Edition).
var fallbackSteveSkin = func() skin.Skin {
	sk := skin.New(64, 64)
	sk.ModelConfig = skin.ModelConfig{Default: "geometry.humanoid.custom"}
	for i := 0; i+3 < len(sk.Pix); i += 4 {
		sk.Pix[i], sk.Pix[i+1], sk.Pix[i+2], sk.Pix[i+3] = 0xC8, 0x96, 0x7A, 0xFF
	}
	return sk
}()

// listForeignPlayer maps p.Handle (if non-nil) to a runtime ID in s and sends
// a PlayerListPacket add entry for p.Identity with fallbackSteveSkin and its
// initial AbilityData when an entity handle is present.
func (s *Session) listForeignPlayer(p client.Listed) {
	var uniqueID int64
	if p.Handle != nil {
		assignRuntimeID(p.Handle, s)
		uniqueID = p.Handle.UniqueID()
	}
	id := listedUUID(p)
	s.writePacket(&mc.PlayerListPacket{Entries: []mc.PlayerListEntry{{
		ActionType:     mc.PlayerListActionAdd,
		UUID:           id,
		EntityUniqueID: uniqueID,
		Username:       p.Identity.Name,
		XUID:           p.Identity.XUID,
		BuildPlatform:  int32(mc.DeviceUnknown),
		Skin:           skinToProtocol(fallbackSteveSkin, s.primary().Version),
	}}})
	if uniqueID != 0 {
		s.writePacket(&mc.UpdateAbilitiesPacket{AbilityData: s.foreignAbilityData(id, uniqueID)})
	}
}

func (s *Session) foreignAbilityData(id uuid.UUID, uniqueID int64) mc.AbilityData {
	perms := client.MemberPermissions()
	if s.conf.Permissions != nil && id != uuid.Nil {
		perms = s.conf.Permissions(id)
	}
	abilities := roleAbilities(world.GameModeSurvival, perms)
	return mc.AbilityData{
		EntityUniqueID:     uniqueID,
		PlayerPermissions:  permissionLevel(perms.Role),
		CommandPermissions: commandLevel(perms.Level),
		Layers: []mc.AbilityLayer{{
			Type:             mc.AbilityLayerTypeBase,
			Abilities:        mc.AbilityCount - 1,
			Values:           abilities,
			FlySpeed:         0.05,
			VerticalFlySpeed: 1.0,
			WalkSpeed:        mc.AbilityBaseWalkSpeed,
		}},
	}
}

// unlistForeignPlayer removes p.Handle (if mapped) from s's runtime ID maps
// and sends a PlayerListPacket remove entry for p.Identity.
func (s *Session) unlistForeignPlayer(p client.Listed) {
	if p.Handle != nil {
		removeRuntimeID(p.Handle, s)
	}
	s.writePacket(&mc.PlayerListPacket{
		Entries: []mc.PlayerListEntry{{
			ActionType: mc.PlayerListActionRemove,
			UUID:       listedUUID(p),
		}},
	})
}

func listedUUID(p client.Listed) uuid.UUID {
	if p.Identity.UUID != uuid.Nil {
		return p.Identity.UUID
	}
	if p.Handle != nil {
		return p.Handle.UUID()
	}
	return uuid.Nil
}

// runtimeID maps the entity of s to its runtime ID in the session to, and
// returns it.
func runtimeID(s, to *Session) uint64 {
	return assignRuntimeID(s.ent, to)
}

func assignRuntimeID(h *world.EntityHandle, to *Session) uint64 {
	to.entityMutex.Lock()
	defer to.entityMutex.Unlock()

	if runtimeID, ok := to.entityRuntimeIDs[h]; ok {
		to.entities[runtimeID] = h
		return runtimeID
	}
	runtimeID := to.runtimeIDOf(h)
	to.entityRuntimeIDs[h] = runtimeID
	to.entities[runtimeID] = h
	return runtimeID
}

func removeRuntimeID(h *world.EntityHandle, from *Session) {
	from.entityMutex.Lock()
	if id, ok := from.entityRuntimeIDs[h]; ok {
		// Only remove the runtime ID when the mapping exists to avoid deleting unrelated entities.
		delete(from.entities, id)
		delete(from.entityRuntimeIDs, h)
	}
	from.entityMutex.Unlock()
}

// unsendSessionFrom removes the runtime ID of the entity of s from the
// session from, and s from its player list.
func unsendSessionFrom(s, from *Session) {
	removeRuntimeID(s.ent, from)

	from.writePacket(&mc.PlayerListPacket{
		Entries: []mc.PlayerListEntry{{
			ActionType: mc.PlayerListActionRemove,
			UUID:       s.ent.UUID(),
		}},
	})
}
