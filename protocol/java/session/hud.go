package session

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/player/debug"
	"github.com/dm-vev/adamant/server/player/dialogue"
	"github.com/dm-vev/adamant/server/player/form"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/input"
	"github.com/dm-vev/adamant/server/player/scoreboard"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// SendMessage sends a chat message via PlayS2CSystemChat.
func (s *Session) SendMessage(t text.Text) {
	s.writePacket(&v777.PlayS2CSystemChatPacket{Content: javatext.NBT(t), Overlay: false})
}

// SendTip displays t as the main screen title.
func (s *Session) SendTip(t text.Text) {
	s.SendTitle(t)
}

// SendPopup displays t on the action bar above the hotbar.
func (s *Session) SendPopup(t text.Text) {
	s.SendActionBarMessage(t)
}

// SendJukeboxPopup displays t on the action bar above the hotbar.
func (s *Session) SendJukeboxPopup(t text.Text) {
	s.SendActionBarMessage(t)
}

// SendToast displays a formatted toast notification line in system chat.
func (s *Session) SendToast(title, message text.Text) {
	combined := text.Text{}.Append(title)
	if !title.IsZero() && !message.IsZero() {
		combined = combined.Append(text.Literal(": "))
	}
	combined = combined.Append(message)
	s.SendMessage(combined)
}

// SetTitleDurations sets the fade-in, stay, and fade-out durations for titles.
func (s *Session) SetTitleDurations(fadeIn, remain, fadeOut time.Duration) {
	inTicks := int32(fadeIn.Milliseconds() / 50)
	stayTicks := int32(remain.Milliseconds() / 50)
	outTicks := int32(fadeOut.Milliseconds() / 50)
	s.titleFadeIn.Store(inTicks)
	s.titleStay.Store(stayTicks)
	s.titleFadeOut.Store(outTicks)
	s.writePacket(&v777.PlayS2CSetTitlesAnimationPacket{
		FadeIn:  inTicks,
		Stay:    stayTicks,
		FadeOut: outTicks,
	})
}

// SendTitle sends the main title text with current title timings.
func (s *Session) SendTitle(t text.Text) {
	s.writePacket(&v777.PlayS2CSetTitlesAnimationPacket{
		FadeIn:  s.titleFadeIn.Load(),
		Stay:    s.titleStay.Load(),
		FadeOut: s.titleFadeOut.Load(),
	})
	s.writePacket(&v777.PlayS2CSetTitleTextPacket{Text: javatext.NBT(t)})
}

// SendSubtitle sends the subtitle text.
func (s *Session) SendSubtitle(t text.Text) {
	s.writePacket(&v777.PlayS2CSetSubtitleTextPacket{Text: javatext.NBT(t)})
}

// SendActionBarMessage displays t in the action bar slot.
func (s *Session) SendActionBarMessage(t text.Text) {
	s.writePacket(&v777.PlayS2CSetActionBarTextPacket{Text: javatext.NBT(t)})
}

// SendBossBarID adds or updates a named boss bar on the client.
func (s *Session) SendBossBarID(id string, title text.Text, colour bossbar.Colour, health float64) {
	if id == "" {
		id = "default"
	}
	prog := float32(max(0, min(health, 1)))
	col := bossBarColorID(colour)
	nbtTitle := javatext.NBT(title)

	s.bossBarMu.Lock()
	if s.bossBars == nil {
		s.bossBars = make(map[string]uuid.UUID)
	}
	uid, exists := s.bossBars[id]
	if !exists {
		uid = uuid.NewSHA1(uuid.NameSpaceOID, []byte("bossbar:"+id))
		s.bossBars[id] = uid
	}
	s.bossBarMu.Unlock()

	if !exists {
		s.writePacket(&v777.PlayS2CBossEventPacket{
			UUID:     uid,
			Op:       v777.BossOpAdd,
			Name:     nbtTitle,
			Progress: prog,
			Color:    col,
			Overlay:  0,
		})
		return
	}
	s.writePacket(&v777.PlayS2CBossEventPacket{UUID: uid, Op: v777.BossOpUpdateName, Name: nbtTitle})
	s.writePacket(&v777.PlayS2CBossEventPacket{UUID: uid, Op: v777.BossOpUpdateProgress, Progress: prog})
	s.writePacket(&v777.PlayS2CBossEventPacket{UUID: uid, Op: v777.BossOpUpdateStyle, Color: col, Overlay: 0})
}

// RemoveBossBar removes the default boss bar.
func (s *Session) RemoveBossBar() {
	s.RemoveBossBarID("default")
}

// RemoveBossBarID removes the boss bar identified by id.
func (s *Session) RemoveBossBarID(id string) {
	if id == "" {
		id = "default"
	}
	s.bossBarMu.Lock()
	uid, exists := s.bossBars[id]
	if exists {
		delete(s.bossBars, id)
	}
	s.bossBarMu.Unlock()
	if exists {
		s.writePacket(&v777.PlayS2CBossEventPacket{UUID: uid, Op: v777.BossOpRemove})
	}
}

func bossBarColorID(c bossbar.Colour) int32 {
	switch c {
	case bossbar.Pink():
		return 0
	case bossbar.Blue():
		return 1
	case bossbar.Red():
		return 2
	case bossbar.Green():
		return 3
	case bossbar.Yellow():
		return 4
	case bossbar.Purple(), bossbar.RebeccaPurple():
		return 5
	case bossbar.White():
		return 6
	}
	return 5
}

// SendScoreboard displays sb in the client's sidebar objective slot.
func (s *Session) SendScoreboard(sb *scoreboard.Scoreboard) {
	if sb == nil {
		return
	}
	const objName = "sidebar"
	lines := sb.Lines()
	display := javatext.NBT(sb.Name())

	s.scoreboardMu.Lock()
	created := s.scoreboardName != ""
	prevLines := slices.Clone(s.scoreboardLines)
	newOwners := make([]string, len(lines))
	for i := range lines {
		newOwners[i] = fmt.Sprintf("\u00a7%x\u00a7r", i)
	}
	s.scoreboardName = objName
	s.scoreboardLines = newOwners
	s.scoreboardMu.Unlock()

	method := int8(0)
	if created {
		method = 2
	}
	s.writePacket(&v777.PlayS2CSetObjectivePacket{
		ObjectiveName: objName,
		Method:        method,
		DisplayName:   display,
		RenderType:    0,
		NumberFormat:  java.Some(v777.NumberFormat{Type: 0}),
	})
	if !created {
		s.writePacket(&v777.PlayS2CSetDisplayObjectivePacket{Slot: 1, ObjectiveName: objName})
	}
	for i := len(lines); i < len(prevLines); i++ {
		s.writePacket(&v777.PlayS2CResetScorePacket{
			Owner:         prevLines[i],
			ObjectiveName: java.Some(objName),
		})
	}
	for i, line := range lines {
		s.writePacket(&v777.PlayS2CSetScorePacket{
			Owner:         newOwners[i],
			ObjectiveName: objName,
			Score:         int32(len(lines) - i),
			Display:       java.Some(javatext.NBT(line)),
			NumberFormat:  java.Some(v777.NumberFormat{Type: 0}),
		})
	}
}

// RemoveScoreboard removes the sidebar objective from the client.
func (s *Session) RemoveScoreboard() {
	s.scoreboardMu.Lock()
	name := s.scoreboardName
	s.scoreboardName = ""
	s.scoreboardLines = nil
	s.scoreboardMu.Unlock()
	if name == "" {
		return
	}
	s.writePacket(&v777.PlayS2CSetObjectivePacket{ObjectiveName: name, Method: 1})
}

// SendCommandOutput writes command output messages to system chat.
func (s *Session) SendCommandOutput(o client.CommandOutput) {
	for _, msg := range o.Messages {
		s.SendMessage(msg.Text)
	}
}

// SendHealth sends health/max-health and caches health for PlayS2CSetHealth.
func (s *Session) SendHealth(health, maxHP, absorption float64) {
	ex := s.extras()
	ex.mu.Lock()
	h := max(0, health)
	ab := max(0, absorption)
	ex.lastHealth = h
	absChanged := ab != ex.lastAbsorption
	ex.lastAbsorption = ab
	food := ex.lastFood
	sat := ex.lastSaturation
	ex.foodSent = true
	ex.mu.Unlock()

	if attrID, ok := s.table().RegistryID("minecraft:attribute", "minecraft:max_health"); ok && maxHP > 0 {
		s.writePacket(&v777.PlayS2CUpdateAttributesPacket{
			EntityID: selfEntityID,
			Attributes: []v777.AttributeSnapshot{{
				AttributeID: attrID,
				Base:        maxHP,
			}},
		})
	}
	s.writePacket(&v777.PlayS2CSetHealthPacket{
		Health:     float32(h),
		Food:       int32(food),
		Saturation: float32(sat),
	})
	if absChanged {
		s.writePacket(&v777.PlayS2CSetEntityDataPacket{
			EntityID: selfEntityID,
			Items: filterEntitySerializers(s.table(), []v777.EntityDataEntry{{
				Index:      17,
				Serializer: v777.SerFloat,
				Value:      float32(ab),
			}}),
		})
	}
}

// SendFood sends food & saturation and preserves cached health in PlayS2CSetHealth.
func (s *Session) SendFood(food int, saturation, _ float64) {
	ex := s.extras()
	ex.mu.Lock()
	if ex.foodSent && ex.lastFood == food && ex.lastSaturation == saturation {
		ex.mu.Unlock()
		return
	}
	ex.lastFood = food
	ex.lastSaturation = saturation
	ex.foodSent = true
	health := ex.lastHealth
	ex.mu.Unlock()

	s.writePacket(&v777.PlayS2CSetHealthPacket{
		Health:     float32(health),
		Food:       int32(food),
		Saturation: float32(saturation),
	})
}

// SendExperience sends the player's experience bar progress, level, and total experience.
func (s *Session) SendExperience(level int, progress float64) {
	clamped := min(max(progress, 0), 1)
	total := int32(xpAtLevel(level) + int(math.Floor(clamped*float64(xpForNextLevel(level)))))
	ex := s.extras()
	ex.mu.Lock()
	ex.lastLevel = int32(level)
	ex.lastXP = float32(progress)
	ex.mu.Unlock()
	s.writePacket(&v777.PlayS2CSetExperiencePacket{
		Progress:        float32(progress),
		ExperienceLevel: int32(level),
		TotalExperience: total,
	})
}

func xpAtLevel(level int) int {
	switch {
	case level <= 0:
		return 0
	case level <= 16:
		return level*level + 6*level
	case level <= 31:
		return int(2.5*float64(level*level) - 40.5*float64(level) + 360)
	default:
		return int(4.5*float64(level*level) - 162.5*float64(level) + 2220)
	}
}

func xpForNextLevel(level int) int {
	switch {
	case level <= 0:
		return 7
	case level >= 30:
		return 112 + (level-30)*9
	case level >= 15:
		return 37 + (level-15)*5
	default:
		return 7 + level*2
	}
}

// SendEffect sends a newly added mob effect to the client.
func (s *Session) SendEffect(e effect.Effect) {
	s.sendSelfEffect(e)
}

// SendEffectModification updates an existing mob effect on the client.
func (s *Session) SendEffectModification(e effect.Effect) {
	s.sendSelfEffect(e)
}

func (s *Session) sendSelfEffect(e effect.Effect) {
	if _, lasting := e.Type().(effect.LastingType); !lasting {
		return
	}
	var ticks int32
	if e.Infinite() {
		ticks = -1
	} else {
		if e.Duration() <= 0 {
			return
		}
		ticks = int32(e.Duration().Milliseconds() / 50)
		if ticks < 1 {
			ticks = 1
		}
	}
	name, ok := effect.Name(e.Type())
	if !ok {
		return
	}
	id, _, _, ok := s.table().ResolveMobEffect("minecraft:" + name)
	if !ok {
		return
	}
	var flags byte = 0x04 // showIcon
	if e.Ambient() {
		flags |= 0x01
	}
	if !e.ParticlesHidden() {
		flags |= 0x02
	}
	amp := int32(max(0, e.Level()-1))
	s.writePacket(&v777.PlayS2CUpdateMobEffectPacket{
		EntityID:      selfEntityID,
		EffectID:      id,
		Amplifier:     amp,
		DurationTicks: ticks,
		Flags:         flags,
	})
}

// SendEffectRemoval removes a mob effect from the client HUD.
func (s *Session) SendEffectRemoval(t effect.Type) {
	name, ok := effect.Name(t)
	if !ok {
		return
	}
	id, _, _, ok := s.table().ResolveMobEffect("minecraft:" + name)
	if !ok {
		return
	}
	s.writePacket(&v777.PlayS2CRemoveMobEffectPacket{
		EntityID: selfEntityID,
		EffectID: id,
	})
}

// SendSpeed sends the movement speed attribute for the player entity.
func (s *Session) SendSpeed(speed float64) {
	s.sendBaseSpeed(speed, false)
}

func (s *Session) baseSpeedOf(speed float64, c Controllable) float64 {
	base := speed
	if c != nil {
		if c.Sprinting() {
			base /= 1.3
		}
		for _, ef := range c.Effects() {
			switch ef.Type() {
			case effect.Speed:
				base /= 1 + float64(ef.Level())*0.2
			case effect.Slowness:
				base /= max(0.00001, 1-float64(ef.Level())*0.15)
			}
		}
	}
	if math.Abs(base-0.1) < 1e-6 {
		base = 0.1
	}
	return base
}

func (s *Session) sendBaseSpeed(speed float64, force bool) {
	ex := s.extras()
	ex.mu.Lock()
	c := ex.selfCtrl
	ex.mu.Unlock()

	base := s.baseSpeedOf(speed, c)

	ex.mu.Lock()
	if !force && ex.speedSent && math.Abs(base-ex.lastBaseSpeed) < 1e-6 {
		ex.mu.Unlock()
		return
	}
	ex.lastBaseSpeed = base
	ex.speedSent = true
	ex.mu.Unlock()

	if attrID, ok := s.table().RegistryID("minecraft:attribute", "minecraft:movement_speed"); ok {
		s.writePacket(&v777.PlayS2CUpdateAttributesPacket{
			EntityID: selfEntityID,
			Attributes: []v777.AttributeSnapshot{{
				AttributeID: attrID,
				Base:        base,
			}},
		})
	}
}

func (s *Session) sendArmorAttributes(force bool) {
	var armor, toughness, kbRes float64
	if s.armour != nil {
		for _, st := range s.armour.Slots() {
			if st.Empty() {
				continue
			}
			if a, ok := st.Item().(item.Armour); ok {
				armor += a.DefencePoints()
				toughness += a.Toughness()
				kbRes += a.KnockBackResistance()
			}
		}
	}
	ex := s.extras()
	ex.mu.Lock()
	if !force && ex.armorAttrsSent && ex.lastArmor == armor && ex.lastToughness == toughness && ex.lastKnockbackRes == kbRes {
		ex.mu.Unlock()
		return
	}
	ex.armorAttrsSent = true
	ex.lastArmor = armor
	ex.lastToughness = toughness
	ex.lastKnockbackRes = kbRes
	ex.mu.Unlock()

	data := s.table()
	var attrs []v777.AttributeSnapshot
	if id, ok := data.RegistryID("minecraft:attribute", "minecraft:armor"); ok {
		attrs = append(attrs, v777.AttributeSnapshot{AttributeID: id, Base: armor})
	}
	if id, ok := data.RegistryID("minecraft:attribute", "minecraft:armor_toughness"); ok {
		attrs = append(attrs, v777.AttributeSnapshot{AttributeID: id, Base: toughness})
	}
	if id, ok := data.RegistryID("minecraft:attribute", "minecraft:knockback_resistance"); ok {
		attrs = append(attrs, v777.AttributeSnapshot{AttributeID: id, Base: kbRes})
	}
	if len(attrs) > 0 {
		s.writePacket(&v777.PlayS2CUpdateAttributesPacket{
			EntityID:   selfEntityID,
			Attributes: attrs,
		})
	}
}

// SendAbilities sends flight, invulnerability, and build abilities to the Java client.
func (s *Session) SendAbilities(c Controllable) {
	if c == nil {
		return
	}
	mode := c.GameMode()
	var flags uint8
	if !mode.AllowsTakingDamage() {
		flags |= 0x01
	}
	if c.Flying() {
		flags |= 0x02
	}
	if mode.AllowsFlying() {
		flags |= 0x04
	}
	if mode.CreativeInventory() {
		flags |= 0x08
	}
	flySpeed := float32(c.FlightSpeed())
	if flySpeed <= 0 {
		flySpeed = 0.05
	}
	ex := s.extras()
	ex.mu.Lock()
	speedCtrl := ex.selfCtrl
	ex.mu.Unlock()
	walkSpeed := float32(s.baseSpeedOf(c.Speed(), speedCtrl))
	if walkSpeed <= 0 {
		walkSpeed = 0.1
	}
	s.writePacket(&v777.PlayS2CPlayerAbilitiesPacket{
		Flags:        flags,
		FlyingSpeed:  flySpeed,
		WalkingSpeed: walkSpeed,
	})
}

// SendGameMode notifies the client of its current game mode.
func (s *Session) SendGameMode(c Controllable) {
	if c == nil {
		return
	}
	gm := GameTypeFromMode(c.GameMode())
	s.cachedGameMode.Store(gm)
	s.writePacket(&v777.PlayS2CGameEventPacket{
		Event: v777.GameEventChangeGameMode,
		Param: float32(gm),
	})
	s.SendAbilities(c)
}

// SendPermissions updates OP permission level entity event (24..28) and marks commands dirty.
func (s *Session) SendPermissions(c Controllable) {
	if c == nil {
		return
	}
	lvl := int8(max(0, min(int(cmd.SourceLevel(c)), 4)))
	s.writePacket(&v777.PlayS2CEntityEventPacket{
		EntityID: selfEntityID,
		EventID:  24 + lvl,
	})
	s.SendAbilities(c)
	s.commandsDirty.Store(true)
}

// SendRespawn respawns the player client-side and teleports them to pos.
func (s *Session) SendRespawn(pos mgl64.Vec3, c Controllable) {
	gm := v777.GameTypeSurvival
	if c != nil {
		gm = GameTypeFromMode(c.GameMode())
		s.cachedGameMode.Store(gm)
	}
	cp := chunkPosFromVec(pos)

	s.dimMu.Lock()
	dim := s.dim
	if s.spawnDim != nil && s.spawnDim != dim {
		dim = s.spawnDim
	}
	if dim == nil {
		dim = world.Overworld
	}
	var hashedSeed int64
	if s.hasWorldSeed {
		hashedSeed = hashedWorldSeed(s.lastWorldSeed)
	}
	dimName, dimTypeID := javaDimensionInfo(s.table(), dim)
	s.dim = dim
	s.lastChunkPos = cp
	s.resetClientWorldState()
	s.respawnedChunkReset.Store(true)
	s.writePacket(&v777.PlayS2CRespawnPacket{
		CommonPlayerSpawnInfo: v777.CommonPlayerSpawnInfo{
			DimensionTypeID:  dimTypeID,
			Dimension:        dimName,
			HashedSeed:       hashedSeed,
			GameType:         gm,
			PreviousGameType: java.None[int32](),
			SeaLevel:         dimensionSeaLevel(dim),
		},
		DataToKeep: 0x01,
	})
	s.writePacket(&v777.PlayS2CGameEventPacket{Event: v777.GameEventLevelChunksStart})
	s.writePacket(&v777.PlayS2CSetChunkCacheCenterPacket{X: cp.X(), Z: cp.Z()})
	s.dimMu.Unlock()

	s.resyncPlayerAfterRespawn(pos, c)
}

func (s *Session) resetClientWorldState() {
	s.loadedChunksMu.Lock()
	clear(s.loadedChunks)
	s.loadedChunksMu.Unlock()
	s.chunkBatchPending.Store(false)
	s.knownWeatherRain.Store(false)
	s.knownWeatherThunder.Store(false)
	s.entityMu.Lock()
	var removeIDs []int32
	for h, id := range s.entityRuntimeIDs {
		if h != s.ent {
			removeIDs = append(removeIDs, id)
			delete(s.entityRuntimeIDs, h)
			span := entityIDSpan(h)
			for i := int32(0); i < span; i++ {
				delete(s.entities, id+i)
			}
			delete(s.entityUUIDs, h)
		}
	}
	s.entityMu.Unlock()
	if len(removeIDs) > 0 {
		s.writePacket(&v777.PlayS2CRemoveEntitiesPacket{EntityIDs: removeIDs})
	}
	s.clearVirtualItemFrames()
	s.clearTrackedPositions()
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.passengers)
	clear(ex.pendingLinks)
	clear(ex.wardenSonicBoom)
	ex.foodSent = false
	ex.mu.Unlock()
}

func (s *Session) resyncPlayerAfterRespawn(pos mgl64.Vec3, c Controllable) {
	if c == nil {
		return
	}
	ex := s.extras()
	ex.mu.Lock()
	ex.lastFood = c.Food()
	ex.mu.Unlock()

	rot := c.Rotation()
	s.sendSelfTeleport(pos, float32(rot.Yaw()), float32(rot.Pitch()), true)
	s.resyncPlayerStateAfterRespawn(c)
}

func (s *Session) resyncPlayerStateAfterRespawn(c Controllable) {
	if c == nil {
		return
	}
	s.SendHealth(c.Health(), c.MaxHealth(), c.Absorption())
	s.SendExperience(c.ExperienceLevel(), c.ExperienceProgress())
	s.SendSpeed(c.Speed())
	s.SendAbilities(c)
	s.SendPermissions(c)
	s.sendBaseSpeed(c.Speed(), true)
	s.SendHeldSlot(s.currentHeldSlotIndex(), c, true)
	for _, ef := range c.Effects() {
		s.SendEffect(ef)
	}
	s.ViewEntityState(c)
	s.ResyncInventory()
	s.sendArmorAttributes(true)
}

// SendPlayerSpawn sends the world spawn / compass target position.
func (s *Session) SendPlayerSpawn(pos mgl64.Vec3) {
	s.dimMu.RLock()
	dim := s.spawnDim
	if dim == nil {
		dim = s.dim
	}
	s.dimMu.RUnlock()
	if dim == nil {
		dim = world.Overworld
	}
	dimName, _ := javaDimensionInfo(s.table(), dim)
	p := cube.PosFromVec3(pos)
	s.writePacket(&v777.PlayS2CSetDefaultSpawnPositionPacket{
		RespawnData: v777.GlobalPos{
			Dimension: dimName,
			Pos:       java.Position{X: int32(p[0]), Y: int32(p[1]), Z: int32(p[2])},
		},
	})
}

// SetPlayerSpawn updates the player's personal respawn position and dimension.
func (s *Session) SetPlayerSpawn(pos cube.Pos, dim world.Dimension) {
	s.dimMu.Lock()
	s.spawnPos = pos
	if dim != nil {
		s.spawnDim = dim
	}
	targetDim := s.spawnDim
	if targetDim == nil {
		targetDim = s.dim
	}
	s.dimMu.Unlock()
	dimName, _ := javaDimensionInfo(s.table(), targetDim)
	s.writePacket(&v777.PlayS2CSetDefaultSpawnPositionPacket{
		RespawnData: v777.GlobalPos{
			Dimension: dimName,
			Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		},
	})
}

// SendChargeItemComplete is a no-op on Java Edition.
func (s *Session) SendChargeItemComplete() {}

// CorrectMove reconciles an invalid client move by sending an authoritative PlayerPosition.
func (s *Session) CorrectMove(c Controllable, pos, _ mgl64.Vec3, _ uint64) {
	var yaw, pitch float32
	if c != nil {
		rot := c.Rotation()
		yaw, pitch = float32(rot.Yaw()), float32(rot.Pitch())
	}
	s.sendSelfTeleport(pos, yaw, pitch, true)
}

// ShowSkin updates the player's local skin copy.
func (s *Session) ShowSkin(sk skin.Skin) { s.skin = sk }

// ViewSleepingPlayers notifies the player of how many sleepers are in bed.
func (s *Session) ViewSleepingPlayers(sleeping, total int) {
	if sleeping > 0 && total > 0 {
		s.SendActionBarMessage(text.Translate(
			"sleep.players_sleeping",
			fmt.Sprintf("%d/%d players sleeping", sleeping, total),
			text.Literal(fmt.Sprintf("%d", sleeping)),
			text.Literal(fmt.Sprintf("%d", total)),
		))
	}
}

// ViewElderGuardianCurse triggers the Elder Guardian curse effect game event.
func (s *Session) ViewElderGuardianCurse(mgl64.Vec3) {
	s.writePacket(&v777.PlayS2CGameEventPacket{
		Event: v777.GameEventGuardianElderEffect,
		Param: 1,
	})
}

// ViewSpectatedEntity switches the client's camera target to e, or back to self if nil.
func (s *Session) ViewSpectatedEntity(e world.Entity) {
	id := int32(selfEntityID)
	if e != nil {
		id = s.viewEntityID(e)
	}
	s.writePacket(&v777.PlayS2CSetCameraPacket{CameraID: id})
}

// SendForm, CloseForm, SendDialogue, CloseDialogue (Bedrock UI modals; no Java equivalent).
func (s *Session) SendForm(form.Form)                           {}
func (s *Session) CloseForm()                                   {}
func (s *Session) SendDialogue(dialogue.Dialogue, world.Entity) {}
func (s *Session) CloseDialogue()                               {}

// ShowHudElement marks a HUD element visible.
func (s *Session) ShowHudElement(e hud.Element) {
	ex := s.extras()
	ex.mu.Lock()
	delete(ex.hiddenHud, e)
	ex.mu.Unlock()
}

// HideHudElement marks a HUD element hidden.
func (s *Session) HideHudElement(e hud.Element) {
	ex := s.extras()
	ex.mu.Lock()
	ex.hiddenHud[e] = true
	ex.mu.Unlock()
}

// HudElementHidden reports whether e is marked hidden.
func (s *Session) HudElementHidden(e hud.Element) bool {
	ex := s.extras()
	ex.mu.Lock()
	defer ex.mu.Unlock()
	return ex.hiddenHud[e]
}

// SendHudUpdates flushes HUD changes (Bedrock-specific).
func (s *Session) SendHudUpdates() {}

// AddDebugShape records a debug shape.
func (s *Session) AddDebugShape(sh debug.Shape) {
	ex := s.extras()
	ex.mu.Lock()
	ex.debugShapes[sh] = struct{}{}
	ex.mu.Unlock()
}

// RemoveDebugShape removes a debug shape.
func (s *Session) RemoveDebugShape(sh debug.Shape) {
	ex := s.extras()
	ex.mu.Lock()
	delete(ex.debugShapes, sh)
	ex.mu.Unlock()
}

// VisibleDebugShapes returns currently tracked debug shapes.
func (s *Session) VisibleDebugShapes() []debug.Shape {
	ex := s.extras()
	ex.mu.Lock()
	defer ex.mu.Unlock()
	out := make([]debug.Shape, 0, len(ex.debugShapes))
	for sh := range ex.debugShapes {
		out = append(out, sh)
	}
	return out
}

// RemoveAllDebugShapes clears all debug shapes.
func (s *Session) RemoveAllDebugShapes() {
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.debugShapes)
	ex.mu.Unlock()
}

// SendDebugShapes flushes debug shape changes.
func (s *Session) SendDebugShapes(world.Dimension) {}

// LockInput locks an input axis.
func (s *Session) LockInput(l input.Lock) {
	ex := s.extras()
	ex.mu.Lock()
	ex.inputLocks[l] = true
	ex.mu.Unlock()
}

// UnlockInput unlocks an input axis.
func (s *Session) UnlockInput(l input.Lock) {
	ex := s.extras()
	ex.mu.Lock()
	delete(ex.inputLocks, l)
	ex.mu.Unlock()
}

// ClearInputLocks clears all input locks.
func (s *Session) ClearInputLocks() {
	ex := s.extras()
	ex.mu.Lock()
	clear(ex.inputLocks)
	ex.mu.Unlock()
}

// InputLocked reports whether l is locked.
func (s *Session) InputLocked(l input.Lock) bool {
	ex := s.extras()
	ex.mu.Lock()
	defer ex.mu.Unlock()
	return ex.inputLocks[l]
}

// SendInputLocks flushes input locks.
func (s *Session) SendInputLocks() {}

// EnableCoordinates is a Bedrock gamerule HUD setting.
func (s *Session) EnableCoordinates(bool) {}

// EnableInstantRespawn sets the immediate respawn game event flag.
func (s *Session) EnableInstantRespawn(enable bool) {
	param := float32(0)
	if enable {
		param = 1
	}
	s.writePacket(&v777.PlayS2CGameEventPacket{
		Event: v777.GameEventImmediateRespawn,
		Param: param,
	})
}

func javaDimensionInfo(data *javadata.Table, dim world.Dimension) (string, int32) {
	if data == nil {
		data = javadata.Latest()
	}
	dimName := "minecraft:overworld"
	if dim != nil {
		if id, ok := world.DimensionID(dim); ok {
			switch id {
			case 1:
				dimName = "minecraft:the_nether"
			case 2:
				dimName = "minecraft:the_end"
			}
		}
	}
	typeID, _ := data.RegistryID("minecraft:dimension_type", dimName)
	return dimName, typeID
}

// GameTypeFromMode converts a world.GameMode to the Java 26.3 GameType ID.
func GameTypeFromMode(gm world.GameMode) int32 {
	switch gm {
	case world.GameModeCreative:
		return v777.GameTypeCreative
	case world.GameModeAdventure:
		return v777.GameTypeAdventure
	case world.GameModeSpectator:
		return v777.GameTypeSpectator
	default:
		return v777.GameTypeSurvival
	}
}
