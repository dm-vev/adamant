package codec

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func encode777(w *java.Writer, state State, pk v777.Packet) (int32, bool, error) {
	wireID, valid := wireID777(state, pk.ID())
	if !valid {
		return 0, false, fmt.Errorf("codec: packet %T (id 0x%02X) invalid for state %d in v777", pk, pk.ID(), state)
	}
	pk.Encode(w)
	if err := w.Err(); err != nil {
		return 0, false, fmt.Errorf("codec: encode v777 %T: %w", pk, err)
	}
	return wireID, true, nil
}

func encode775(w *java.Writer, state State, pk v777.Packet) (int32, bool, error) {
	return encodeLegacy(w, 775, state, pk)
}

func encode776(w *java.Writer, state State, pk v777.Packet) (int32, bool, error) {
	return encodeLegacy(w, 776, state, pk)
}

func encodeLegacy(w *java.Writer, proto int32, state State, pk v777.Packet) (int32, bool, error) {
	if _, valid := wireID777(state, pk.ID()); !valid {
		return 0, false, fmt.Errorf("codec: packet %T (id 0x%02X) invalid for state %d", pk, pk.ID(), state)
	}
	wireID, send := wireID775776(state, pk.ID())
	if !send {
		return 0, false, nil
	}
	var err error
	switch state {
	case StateLogin:
		encodeLegacyLogin(proto, w, pk)
	case StateConfig:
		pk.Encode(w)
	case StatePlay:
		if pk.ID() == v777.PlayS2CUpdateAdvancements {
			return 0, false, fmt.Errorf("codec: v%d PlayS2CUpdateAdvancements requires 26.3 PositionedAdvancement translation", proto)
		}
		err = encodeLegacyPlay(proto, w, pk)
	}
	if err == nil {
		err = w.Err()
	}
	if err != nil {
		return 0, false, fmt.Errorf("codec: encode v%d %T: %w", proto, pk, err)
	}
	return wireID, true, nil
}

func encodeLegacyLogin(proto int32, w *java.Writer, pk v777.Packet) {
	if p, ok := pk.(*v777.LoginFinishedPacket); ok && proto == 775 {
		v777.EncodeGameProfile(w, p.Profile)
		return
	}
	pk.Encode(w)
}

func encodeLegacyPlay(proto int32, w *java.Writer, pk v777.Packet) error {
	mapParticle := particleMapper(proto)
	switch p := pk.(type) {
	case *v777.PlayS2CLoginPacket:
		encodeLegacyPlayLogin(proto, w, p)
	case *v777.PlayS2CRespawnPacket:
		encodeLegacySpawnInfo(w, p.CommonPlayerSpawnInfo)
		w.Byte(p.DataToKeep)
	case *v777.PlayS2CLevelChunkWithLightPacket:
		p.EncodeWith(w, false)
	case *v777.PlayS2CLightUpdatePacket:
		p.EncodeWith(w, false)
	case *v777.PlayS2CPlayerChatPacket:
		p.EncodeWith(w, false)
	case *v777.PlayS2CAnimatePacket:
		return encodeLegacyAnimate(w, p)
	case *v777.PlayS2CSwingAnimationPacket:
		return encodeLegacySwing(w, p)
	case *v777.PlayS2CExplodePacket:
		encodeLegacyExplode(w, p, mapParticle)
	case *v777.PlayS2CLevelParticlesPacket:
		encodeLegacyLevelParticles(w, p, mapParticle)
	case *v777.PlayS2CMoveEntityPosPacket:
		dx, dy, dz := sumVecDelta(p.Delta)
		w.VarInt(p.EntityID)
		w.Int16(dx)
		w.Int16(dy)
		w.Int16(dz)
		w.Bool(p.OnGround)
	case *v777.PlayS2CMoveEntityPosRotPacket:
		dx, dy, dz := sumVecDelta(p.Delta)
		w.VarInt(p.EntityID)
		w.Int16(dx)
		w.Int16(dy)
		w.Int16(dz)
		w.Angle(p.YRot)
		w.Angle(p.XRot)
		w.Bool(p.OnGround)
	case *v777.PlayS2CMoveEntityRotPacket:
		w.VarInt(p.EntityID)
		w.Angle(p.YRot)
		w.Angle(p.XRot)
		w.Bool(p.OnGround)
	case *v777.PlayS2CEntityPositionSyncPacket:
		w.VarInt(p.EntityID)
		v777.EncodePositionMoveRotation(w, v777.PositionMoveRotation{
			Pos:   endPosFromPath(p.Position),
			Yaw:   p.YRot,
			Pitch: p.XRot,
		})
		w.Bool(p.OnGround)
	case *v777.PlayS2COpenSignEditorPacket:
		w.Position(p.Pos)
		w.Bool(p.IsFrontText)
	case *v777.PlayS2CSetPlayerTeamPacket:
		if proto == 775 {
			encodeLegacyTeam775(w, p)
		} else {
			p.Encode(w)
		}
	default:
		return encodeLegacyDataCarriers(w, pk, mapParticle)
	}
	return nil
}

func encodeLegacyDataCarriers(w *java.Writer, pk v777.Packet, mapParticle func(int32) int32) error {
	switch p := pk.(type) {
	case *v777.PlayS2CSetEntityDataPacket:
		return encodeLegacySetEntityData(w, p, mapParticle)
	case *v777.PlayS2CSetEquipmentPacket:
		w.VarInt(p.EntityID)
		for i, eq := range p.Slots {
			slot := eq.Slot & 0x7F
			if i+1 < len(p.Slots) {
				slot |= 0x80
			}
			w.Byte(slot)
			v777.EncodeItemStackWith(w, eq.Item, false, mapComponent775776)
		}
	case *v777.PlayS2CContainerSetContentPacket:
		w.VarInt(p.ContainerID)
		w.VarInt(p.StateID)
		java.WriteSlice(w, p.Items, func(w *java.Writer, it v777.ItemStack) {
			v777.EncodeItemStackWith(w, it, false, mapComponent775776)
		})
		v777.EncodeItemStackWith(w, p.CarriedItem, false, mapComponent775776)
	case *v777.PlayS2CContainerSetSlotPacket:
		w.VarInt(p.ContainerID)
		w.VarInt(p.StateID)
		w.Int16(p.Slot)
		v777.EncodeItemStackWith(w, p.Item, false, mapComponent775776)
	case *v777.PlayS2CSetCursorItemPacket:
		v777.EncodeItemStackWith(w, p.Contents, false, mapComponent775776)
	case *v777.PlayS2CSetPlayerInventoryPacket:
		w.VarInt(p.Slot)
		v777.EncodeItemStackWith(w, p.Contents, false, mapComponent775776)
	case *v777.PlayS2CMerchantOffersPacket:
		w.VarInt(p.ContainerID)
		java.WriteSlice(w, p.Offers, func(w *java.Writer, o v777.MerchantOffer) {
			v777.EncodeMerchantOfferWith(w, o, mapComponent775776)
		})
		w.VarInt(p.VillagerLevel)
		w.VarInt(p.VillagerXP)
		w.Bool(p.ShowProgress)
		w.Bool(p.CanRestock)
	case *v777.PlayS2CUpdateRecipesPacket:
		p.EncodeWith(w, mapComponent775776)
	case *v777.PlayS2CRecipeBookAddPacket:
		p.EncodeWith(w, mapComponent775776)
	case *v777.PlayS2CPlaceGhostRecipePacket:
		p.EncodeWith(w, mapComponent775776)
	default:
		pk.Encode(w)
	}
	return nil
}

func encodeLegacyPlayLogin(proto int32, w *java.Writer, p *v777.PlayS2CLoginPacket) {
	w.Int32(p.PlayerID)
	w.Bool(p.Hardcore)
	java.WriteSlice(w, p.Levels, (*java.Writer).String)
	w.VarInt(p.MaxPlayers)
	w.VarInt(p.ChunkRadius)
	w.VarInt(p.SimulationDistance)
	w.Bool(p.ReducedDebugInfo)
	w.Bool(p.ShowDeathScreen)
	w.Bool(p.DoLimitedCrafting)
	encodeLegacySpawnInfo(w, p.CommonPlayerSpawnInfo)
	if proto >= 776 {
		w.Bool(p.OnlineMode)
	}
	w.Bool(p.EnforcesSecureChat)
}

func encodeLegacySpawnInfo(w *java.Writer, c v777.CommonPlayerSpawnInfo) {
	w.VarInt(c.DimensionTypeID)
	w.String(c.Dimension)
	w.Int64(c.HashedSeed)
	w.Int8(int8(c.GameType))
	prev := int8(-1)
	if c.PreviousGameType.Set {
		prev = int8(c.PreviousGameType.Val)
	}
	w.Int8(prev)
	w.Bool(c.IsDebug)
	w.Bool(c.IsFlat)
	java.WriteOptional(w, c.LastDeathLocation, v777.EncodeGlobalPos)
	w.VarInt(c.PortalCooldown)
	w.VarInt(c.SeaLevel)
}

func encodeLegacyAnimate(w *java.Writer, p *v777.PlayS2CAnimatePacket) error {
	var legacy uint8
	switch p.Action {
	case 0: // WAKE_UP
		legacy = 2
	case 1: // CRIT
		legacy = 4
	case 2: // MAGIC_CRIT
		legacy = 5
	default:
		return fmt.Errorf("unknown v777 animate action %d", p.Action)
	}
	w.VarInt(p.EntityID)
	w.Byte(legacy)
	return nil
}

func encodeLegacySwing(w *java.Writer, p *v777.PlayS2CSwingAnimationPacket) error {
	var action uint8
	switch p.Hand {
	case v777.HandMain:
		action = 0
	case v777.HandOff:
		action = 3
	default:
		return fmt.Errorf("unknown swing hand %d", p.Hand)
	}
	w.VarInt(p.EntityID)
	w.Byte(action)
	return nil
}

func encodeLegacyExplode(w *java.Writer, p *v777.PlayS2CExplodePacket, mapParticle func(int32) int32) {
	v777.EncodeVec3(w, p.Center)
	w.Float32(p.Radius)
	w.Int32(p.BlockCount)
	java.WriteOptional(w, p.PlayerKnockback, v777.EncodeVec3)
	v777.EncodeParticleOptionsWith(w, p.ExplosionParticle, mapParticle, mapComponent775776)
	v777.EncodeSoundEventHolder(w, p.ExplosionSound)
	java.WriteSlice(w, p.BlockParticles, func(w *java.Writer, b v777.WeightedExplosionParticle) {
		v777.EncodeParticleOptionsWith(w, b.Particle, mapParticle, mapComponent775776)
		w.Float32(b.Scaling)
		w.Float32(b.Speed)
		w.VarInt(b.Weight)
	})
}

func encodeLegacyLevelParticles(w *java.Writer, p *v777.PlayS2CLevelParticlesPacket, mapParticle func(int32) int32) {
	w.Bool(p.OverrideLimiter)
	w.Bool(p.AlwaysShow)
	w.Float64(p.X)
	w.Float64(p.Y)
	w.Float64(p.Z)
	w.Float32(p.XDist)
	w.Float32(p.YDist)
	w.Float32(p.ZDist)
	w.Float32(max(p.XMaxSpeed, max(p.YMaxSpeed, p.ZMaxSpeed)))
	w.Int32(p.Count)
	v777.EncodeParticleOptionsWith(w, p.Particle, mapParticle, mapComponent775776)
}

func encodeLegacyTeam775(w *java.Writer, p *v777.PlayS2CSetPlayerTeamPacket) {
	w.String(p.Name)
	w.Int8(p.Method)
	if p.Method == 0 || p.Method == 2 {
		t := p.Parameters.Val
		_ = w.NetworkNBT(t.DisplayName)
		w.Byte(t.Options)
		w.VarInt(t.NameTagVisibility)
		w.VarInt(t.CollisionRule)
		color := t.Color
		if color < 0 || color > 15 {
			color = 21
		}
		w.VarInt(color)
		_ = w.NetworkNBT(t.PlayerPrefix)
		_ = w.NetworkNBT(t.PlayerSuffix)
	}
	if p.Method == 0 || p.Method == 3 || p.Method == 4 {
		java.WriteSlice(w, p.Players, (*java.Writer).String)
	}
}

func encodeLegacySetEntityData(w *java.Writer, p *v777.PlayS2CSetEntityDataPacket, mapParticle func(int32) int32) error {
	w.VarInt(p.EntityID)
	for _, it := range p.Items {
		if it.Serializer == v777.SerDyeColor {
			return fmt.Errorf("entity data serializer SerDyeColor (%d) does not exist before protocol 777", it.Serializer)
		}
		v777.EncodeEntityDataEntryWith(w, it, mapParticle, mapComponent775776)
	}
	w.Byte(0xFF)
	return nil
}

func sumVecDelta(d v777.VecDelta) (int16, int16, int16) {
	if len(d.Steps) == 0 {
		return d.XA, d.YA, d.ZA
	}
	var sx, sy, sz int32
	for _, st := range d.Steps {
		sx += int32(st.XA)
		sy += int32(st.YA)
		sz += int32(st.ZA)
	}
	return clampInt16(sx), clampInt16(sy), clampInt16(sz)
}

func clampInt16(v int32) int16 {
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

func endPosFromPath(p v777.PositionPath) v777.Vec3 {
	if p.Type == 1 && len(p.Steps) > 0 {
		return p.Steps[len(p.Steps)-1].Pos
	}
	return p.EndPosition
}
