package player

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// tagState is what the player shows about itself to others: its tags and the
// last sidebar sent.
type tagState struct {
	// sidebar is the last scoreboard sidebar sent to the client.
	sidebar           string
	sidebarModel      *scoreboard.Model
	sidebarVersion    uint64
	nameTag, scoreTag string
	alwaysShowNameTag bool
}

// SetNameTag changes the name tag displayed over the player in-game. Changing the name tag does not change
// the player's name in, for example, the player list or the chat.
func (p *Player) SetNameTag(name string) {
	p.nameTag = name
	p.updateState()
}

// NameTag returns the current name tag of the Player as shown in-game. It can be changed using SetNameTag.
func (p *Player) NameTag() string {
	return p.nameTag
}

// SetAlwaysShowNameTag changes whether the name tag of the player is shown at all distances instead of only
// when the player is looked at from up close. By default, the name tag is always shown.
func (p *Player) SetAlwaysShowNameTag(alwaysShow bool) {
	p.alwaysShowNameTag = alwaysShow
	p.updateState()
}

// AlwaysShowNameTag returns whether the name tag of the player is shown at all distances. It can be changed
// using SetAlwaysShowNameTag.
func (p *Player) AlwaysShowNameTag() bool {
	return p.alwaysShowNameTag
}

// SetScoreTag changes the score tag displayed over the player in-game. The score tag is displayed under the player's
// name tag. It is formatted following the rules of fmt.Sprintln without a newline at the end; a lone text.Text is
// stored as its legacy string, with § codes, as ScoreTag returns the score tag.
func (p *Player) SetScoreTag(a ...any) {
	tag := format(a)
	if len(a) == 1 {
		if t, ok := a[0].(text.Text); ok {
			tag = t.Legacy()
		}
	}
	p.scoreTag = tag
	p.updateState()
}

// ScoreTag returns the current score tag of the player. It can be changed using SetScoreTag and by default is empty.
func (p *Player) ScoreTag() string {
	return p.scoreTag
}

// HideEntity hides a world.Entity from the Player so that it can under no circumstance see it. Hidden entities can be
// made visible again through a call to ShowEntity.
func (p *Player) HideEntity(e world.Entity) {
	if p.H() != e.H() {
		p.client().StopShowingEntity(e)
	}
}

// ShowEntity shows a world.Entity previously hidden from the Player using HideEntity. It does nothing if the entity
// wasn't currently hidden.
func (p *Player) ShowEntity(e world.Entity) {
	p.client().StartShowingEntity(e)
}

// ViewLayer returns the ViewLayer attached to the player's session.
func (p *Player) ViewLayer() *world.ViewLayer {
	return p.client().ViewLayer()
}

// ViewNameTag overrides the public name tag of the entity for this player. The name tag is a text.Text, taken
// as it is, or a string or another value, formatted by fmt and read as a legacy string, with § codes.
func (p *Player) ViewNameTag(entity world.Entity, nameTag any) {
	p.client().ViewNameTag(entity, textOf(nameTag))
}

// ViewPublicNameTag removes the name tag override of the entity for this player.
func (p *Player) ViewPublicNameTag(entity world.Entity) {
	p.client().ViewPublicNameTag(entity)
}

// ViewAlwaysShowNameTag overrides whether the entity's name tag is shown at all distances for this player.
func (p *Player) ViewAlwaysShowNameTag(entity world.Entity, alwaysShow bool) {
	p.client().ViewAlwaysShowNameTag(entity, alwaysShow)
}

// ViewPublicAlwaysShowNameTag removes the always-show name tag override of the entity for this player.
func (p *Player) ViewPublicAlwaysShowNameTag(entity world.Entity) {
	p.client().ViewPublicAlwaysShowNameTag(entity)
}

// ViewScoreTag overrides the public score tag of the entity for this player. The score tag is read as
// ViewNameTag reads a name tag.
func (p *Player) ViewScoreTag(entity world.Entity, scoreTag any) {
	p.client().ViewScoreTag(entity, textOf(scoreTag))
}

// ViewPublicScoreTag removes the score tag override of the entity for this player.
func (p *Player) ViewPublicScoreTag(entity world.Entity) {
	p.client().ViewPublicScoreTag(entity)
}

// ViewVisibility overrides the public visibility of the entity for this player.
func (p *Player) ViewVisibility(entity world.Entity, level world.VisibilityLevel) {
	p.client().ViewVisibility(entity, level)
}

// RemoveViewLayer removes all view-layer overrides of the entity for this player.
func (p *Player) RemoveViewLayer(entity world.Entity) {
	p.client().RemoveViewLayer(entity)
}

// updateState updates the state of the player to all viewers of the player.
func (p *Player) updateState() {
	if p.c == nil {
		world.BroadcastEntityState(p.tx, p)
		return
	}
	if p.tx == nil || p.tx.Closed() {
		p.c.ViewEntityState(p)
		return
	}
	viewers := p.tx.Viewers(p.Position())
	var b world.Broadcast
	seenSelf := false
	for _, v := range viewers {
		if v == world.Viewer(p.c) {
			seenSelf = true
		}
		if sv, ok := v.(world.EntityStateSharedViewer); ok {
			sv.ViewEntityStateShared(p, &b)
		} else {
			v.ViewEntityState(p)
		}
	}
	if !seenSelf {
		if sv, ok := world.Viewer(p.c).(world.EntityStateSharedViewer); ok {
			sv.ViewEntityStateShared(p, &b)
		} else {
			p.c.ViewEntityState(p)
		}
	}
	p.tx.ReleaseViewers(viewers)
}

// broadcastAction shows an entity action performed by p to all viewers and p's
// own client, sharing encoded broadcast payloads when viewers support
// world.EntityBroadcastViewer.
func (p *Player) broadcastAction(a world.EntityAction) {
	if p.c == nil {
		world.BroadcastEntityAction(p.tx, p, a)
		return
	}
	if p.tx == nil || p.tx.Closed() {
		p.c.ViewEntityAction(p, a)
		return
	}
	viewers := p.tx.Viewers(p.Position())
	var b world.Broadcast
	seenSelf := false
	for _, v := range viewers {
		if v == world.Viewer(p.c) {
			seenSelf = true
		}
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityActionShared(p, a, &b)
		} else {
			v.ViewEntityAction(p, a)
		}
	}
	if !seenSelf {
		if bv, ok := world.Viewer(p.c).(world.EntityBroadcastViewer); ok {
			bv.ViewEntityActionShared(p, a, &b)
		} else {
			p.c.ViewEntityAction(p, a)
		}
	}
	p.tx.ReleaseViewers(viewers)
}

// broadcastVelocity shows p's velocity to all viewers and p's own client,
// sharing encoded broadcast payloads when viewers support
// world.EntityBroadcastViewer.
func (p *Player) broadcastVelocity(vel mgl64.Vec3) {
	if p.c == nil {
		world.BroadcastEntityVelocity(p.tx, p, vel)
		return
	}
	if p.tx == nil || p.tx.Closed() {
		p.c.ViewEntityVelocity(p, vel)
		return
	}
	viewers := p.tx.Viewers(p.Position())
	var b world.Broadcast
	seenSelf := false
	for _, v := range viewers {
		if v == world.Viewer(p.c) {
			seenSelf = true
		}
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityVelocityShared(p, vel, &b)
		} else {
			v.ViewEntityVelocity(p, vel)
		}
	}
	if !seenSelf {
		if bv, ok := world.Viewer(p.c).(world.EntityBroadcastViewer); ok {
			bv.ViewEntityVelocityShared(p, vel, &b)
		} else {
			p.c.ViewEntityVelocity(p, vel)
		}
	}
	p.tx.ReleaseViewers(viewers)
}

// broadcastHeldItems shows p's held items to all viewers and p's own client,
// sharing encoded broadcast payloads when viewers support
// world.EntityBroadcastViewer.
func (p *Player) broadcastHeldItems() {
	if p.c == nil {
		world.BroadcastEntityItems(p.tx, p)
		return
	}
	if p.tx == nil || p.tx.Closed() {
		p.c.ViewEntityItems(p)
		return
	}
	viewers := p.tx.Viewers(p.Position())
	var b world.Broadcast
	seenSelf := false
	for _, v := range viewers {
		if v == world.Viewer(p.c) {
			seenSelf = true
		}
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityItemsShared(p, &b)
		} else {
			v.ViewEntityItems(p)
		}
	}
	if !seenSelf {
		if bv, ok := world.Viewer(p.c).(world.EntityBroadcastViewer); ok {
			bv.ViewEntityItemsShared(p, &b)
		} else {
			p.c.ViewEntityItems(p)
		}
	}
	p.tx.ReleaseViewers(viewers)
}

// viewers returns a list of all viewers of the Player.
func (p *Player) viewers() ([]world.Viewer, bool) {
	viewers, ok := borrowViewers(p.tx, p.Position())
	// viewers() centralises acquisition of the pooled slice so every broadcast path can share the same reuse logic.
	// We append the session lazily if needed, but crucially we still return the borrowed slice so callers can hand it
	// back to the pool once done.
	if !ok {
		if p.c != nil {
			return []world.Viewer{p.c}, false
		}
		return nil, false
	}
	if p.c != nil && slices.Index(viewers, world.Viewer(p.c)) == -1 {
		viewers = append(viewers, p.c)
	}
	return viewers, true
}

// withinChunkRadius checks if the position provided is within the chunk radius of the player.
func (p *Player) withinChunkRadius(pos mgl64.Vec3) bool {
	pPos := p.Position()
	if !finiteVec3(pPos) || !finiteVec3(pos) {
		return false
	}
	const maxCoord = 1e15
	if math.Abs(pPos.X()) > maxCoord || math.Abs(pPos.Z()) > maxCoord || math.Abs(pos.X()) > maxCoord || math.Abs(pos.Z()) > maxCoord {
		return false
	}
	playerChunkX, playerChunkZ := int64(math.Floor(pPos.X()))>>4, int64(math.Floor(pPos.Z()))>>4
	posChunkX, posChunkZ := int64(math.Floor(pos.X()))>>4, int64(math.Floor(pos.Z()))>>4
	r := int64(p.client().ChunkRadius())
	if r < 0 {
		return false
	}
	return absDiffWithin(playerChunkX, posChunkX, r) && absDiffWithin(playerChunkZ, posChunkZ, r)
}

func absDiffWithin(a, b, limit int64) bool {
	if a > b {
		return uint64(a)-uint64(b) <= uint64(limit)
	}
	return uint64(b)-uint64(a) <= uint64(limit)
}
