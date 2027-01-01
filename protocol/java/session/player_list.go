package session

import (
	"crypto/md5"
	"slices"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// ClientMoving reports whether the player is currently applying a client-reported move.
func (s *Session) ClientMoving() bool { return s.moving.Load() }

// HandlingInput reports whether the session is currently handling an incoming packet.
func (s *Session) HandlingInput() bool { return s.handlingInput.Load() }

// ViewerEntity returns the entity handle associated with this session.
func (s *Session) ViewerEntity() *world.EntityHandle { return s.ent }

// Bind attaches the session to its entity handle and lists the player on the roster.
func (s *Session) Bind(h *world.EntityHandle, sk skin.Skin) {
	s.entityMu.Lock()
	if s.entityRuntimeIDs == nil {
		s.entityRuntimeIDs = make(map[*world.EntityHandle]int32)
	}
	if s.entities == nil {
		s.entities = make(map[int32]*world.EntityHandle)
	}
	if s.entityUUIDs == nil {
		s.entityUUIDs = make(map[*world.EntityHandle]uuid.UUID)
	}
	if s.hiddenEntities == nil {
		s.hiddenEntities = make(map[uuid.UUID]struct{})
	}
	s.ent = h
	s.skin = sk
	if h != nil {
		s.entityRuntimeIDs[h] = selfEntityID
		s.entities[selfEntityID] = h
		s.entityUUIDs[h] = h.UUID()
	}
	s.entityMu.Unlock()

	if s.conf.Roster == nil {
		s.conf.Roster = new(client.Roster)
	}
	s.conf.Roster.List(client.Listed{
		Identity: s.identity,
		Handle:   h,
		Client:   s,
	})
}

// Spawn initializes client gameplay state, chunk loading, inventories, and the reader loop.
func (s *Session) Spawn(c Controllable, tx *world.Tx) {
	if c != nil {
		ctrl := c
		s.control.Store(&ctrl)
		ex := s.extras()
		ex.mu.Lock()
		ex.selfCtrl = c
		ex.mu.Unlock()
		s.cachedGameMode.Store(GameTypeFromMode(c.GameMode()))
		s.lastPos = c.Position()
		s.lastRot = c.Rotation()
	}
	if tx != nil && tx.World() != nil {
		s.dimMu.Lock()
		s.lastWorldSeed = tx.World().Seed()
		s.hasWorldSeed = true
		s.dimMu.Unlock()
	}

	s.SendHealth(c.Health(), c.MaxHealth(), c.Absorption())
	s.SendFood(c.Food(), 5, 0)
	s.SendExperience(c.ExperienceLevel(), c.ExperienceProgress())
	s.SendGameMode(c)
	s.SendAbilities(c)
	s.sendBaseSpeed(c.Speed(), true)
	s.SendPermissions(c)

	held := 0
	if slotPtr := s.heldSlot.Load(); slotPtr != nil {
		held = int(*slotPtr)
	}
	s.SendHeldSlot(held, c, true)

	pos := c.Position()
	rot := c.Rotation()
	s.sendSelfTeleport(pos, float32(rot.Yaw()), float32(rot.Pitch()), true)
	s.initChunkLoader(tx, pos)

	for _, ef := range c.Effects() {
		s.SendEffect(ef)
	}
	s.ViewEntityState(c)
	s.ResyncInventory()
	s.sendArmorAttributes(true)
	s.sendCommands(tx, c)
	s.commandsDirty.Store(false)
	s.SendPlayerSpawn(pos)
	if tx != nil && tx.World() != nil {
		s.SetPlayerSpawn(tx.World().Spawn(), tx.World().Dimension())
	}
	if s.ent != nil {
		s.ent.SetController(s)
	}
	if s.conn != nil {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					if s.conf.Log != nil {
						s.conf.Log.Error("Java readPackets panicked", "panic", r)
					}
					s.connClosed(nil)
					s.CloseConnection()
				}
			}()
			s.readPackets()
		}()
		if tx != nil && s.chunkLoader != nil && !s.chunkBatchPending.Load() {
			perTick := int(s.chunksPerTick.Load())
			if perTick <= 0 {
				perTick = 10
			}
			s.loadChunkBatch(tx, perTick)
		}
	}
}

// Close tears down the session cleanly at most once.
func (s *Session) Close(tx *world.Tx) {
	if !s.teardownStarted.CompareAndSwap(false, true) {
		return
	}
	s.CloseConnection()

	var panicValue any
	run := func(f func()) {
		defer func() {
			if r := recover(); r != nil && panicValue == nil {
				panicValue = r
			}
		}()
		f()
	}
	if s.viewLayer != nil {
		run(func() { _ = s.viewLayer.Close() })
	}
	if tx != nil {
		run(func() { s.closeChunkLoader(tx) })
	}
	run(func() { s.unlist(s.controlled()) })
	run(func() {
		s.entityMu.Lock()
		clear(s.entityRuntimeIDs)
		clear(s.entities)
		clear(s.entityUUIDs)
		clear(s.hiddenEntities)
		s.entityMu.Unlock()
		s.clearTrackedPositions()
		s.control.Store(nil)
		ex := s.extras()
		ex.mu.Lock()
		ex.selfCtrl = nil
		ex.mu.Unlock()
	})
	if panicValue != nil {
		panic(panicValue)
	}
}

// ClearViewLayer removes c from the session's view layer when another
// player (Java or Bedrock) unlists from the shared Roster.
func (s *Session) ClearViewLayer(c client.Controllable) {
	if s != nil && s.viewLayer != nil && c != nil {
		s.viewLayer.Remove(c)
	}
}

func (s *Session) unlist(c Controllable) {
	r := s.roster()
	if r == nil {
		return
	}
	r.Unlist(s)
	if c == nil {
		return
	}
	for _, p := range r.Players() {
		if other, ok := p.Client.(interface{ ClearViewLayer(client.Controllable) }); ok && p.Client != s {
			other.ClearViewLayer(c)
		}
	}
}

// ListPlayer adds or updates a Java or Bedrock player in the Java tab list.
func (s *Session) ListPlayer(p client.Listed) {
	profileID := playerListProfileID(p)
	shortName := truncateProfileName(p.Identity.Name)
	displayName := p.Identity.Name
	if displayName == "" {
		displayName = shortName
	}

	var props []v777.ProfileProperty
	gm := v777.GameTypeSurvival
	if js, ok := p.Client.(*Session); ok {
		props = slices.Clone(js.properties)
		gm = js.cachedGameMode.Load()
	}
	var latency int32
	if p.Client != nil {
		latency = int32(p.Client.Latency().Milliseconds())
	}

	s.writePacket(&v777.PlayS2CPlayerInfoUpdatePacket{
		Actions: v777.PlayerInfoAddPlayer |
			v777.PlayerInfoUpdateGameMode |
			v777.PlayerInfoUpdateListed |
			v777.PlayerInfoUpdateLatency |
			v777.PlayerInfoUpdateDisplayName,
		Entries: []v777.PlayerInfoEntry{{
			ProfileID:   profileID,
			Name:        shortName,
			Properties:  props,
			GameMode:    gm,
			Listed:      true,
			Latency:     latency,
			DisplayName: java.Some(javatext.NBT(text.Literal(displayName))),
		}},
	})
}

// UnlistPlayer removes a player from the Java tab list.
func (s *Session) UnlistPlayer(p client.Listed) {
	s.writePacket(&v777.PlayS2CPlayerInfoRemovePacket{
		ProfileIDs: [][16]byte{playerListProfileID(p)},
	})
}

func playerListProfileID(p client.Listed) uuid.UUID {
	if js, ok := p.Client.(*Session); ok {
		if js.ent != nil && js.ent.UUID() != uuid.Nil {
			return js.ent.UUID()
		}
		if js.identity.UUID != uuid.Nil {
			return js.identity.UUID
		}
	}
	if p.Handle != nil && p.Handle.UUID() != uuid.Nil {
		return p.Handle.UUID()
	}
	if p.Identity.UUID != uuid.Nil {
		return p.Identity.UUID
	}
	return offlinePlayerUUID(p.Identity.Name)
}

func offlinePlayerUUID(name string) uuid.UUID {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0f) | 0x30
	sum[8] = (sum[8] & 0x3f) | 0x80
	return uuid.UUID(sum)
}

func truncateProfileName(name string) string {
	if len(name) <= 16 {
		return name
	}
	// Trim cleanly at UTF-8 rune boundaries up to 16 bytes.
	n := 0
	for i := range name {
		if i > 16 {
			return name[:n]
		}
		n = i
	}
	if len(name) <= 16 {
		return name
	}
	return name[:n]
}
