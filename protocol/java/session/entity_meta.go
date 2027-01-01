package session

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	javatext "github.com/dm-vev/adamant/protocol/java/text"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// javaEntityTypeID resolves the protocol-aware numeric minecraft:entity_type registry ID for e.
func javaEntityTypeID(data *javadata.Table, e world.Entity) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	canonical := world.CanonicalEntityID(e)
	if id, _, _, ok := data.ResolveEntityType(canonical); ok {
		return id
	}
	if id, _, _, ok := data.ResolveEntityType(world.CanonicalEntityTypeID(e.H().Type().EncodeEntity())); ok {
		return id
	}
	if id, _, _, ok := data.ResolveEntityType("minecraft:pig"); ok {
		return id
	}
	return 0
}

// isHurtingProjectile reports whether e is a vanilla AbstractHurtingProjectile
// whose spawn packet encodes the owner entity ID and is followed by ProjectilePower.
func isHurtingProjectile(e world.Entity) bool {
	if e == nil || e.H() == nil || e.H().Type() == nil {
		return false
	}
	switch world.CanonicalEntityTypeID(e.H().Type().EncodeEntity()) {
	case "minecraft:dragon_fireball", "minecraft:fireball", "minecraft:small_fireball", "minecraft:wither_skull":
		return true
	default:
		return false
	}
}

// entitySpawnData computes the VarInt data field for PlayS2CAddEntityPacket.
func (s *Session) entitySpawnData(e world.Entity) int32 {
	if ent, ok := e.(*entity.Ent); ok {
		switch e.H().Type() {
		case entity.FallingBlockType:
			if fb, ok := ent.Behaviour().(*entity.FallingBlockBehaviour); ok {
				return blockToJavaStateID(s.table(), s.blockRegistry(), fb.Block())
			}
		case entity.ArrowType:
			if owner := ent.ProjectileOwner(); owner != nil {
				if id, ok := s.lookupEntityID(owner); ok {
					return id
				}
			}
		default:
			if isHurtingProjectile(e) {
				if owner := ent.ProjectileOwner(); owner != nil {
					if id, ok := s.lookupEntityID(owner); ok {
						return id
					}
				}
			}
			if fh, ok := ent.Behaviour().(*entity.FishingHookBehaviour); ok && fh.Owner() != nil {
				if id, ok := s.lookupEntityID(fh.Owner()); ok {
					return id
				}
			}
		}
	}
	if p, ok := e.(*entity.Painting); ok {
		return javaHorizontalDirection(p.Facing())
	}
	return 0
}

// javaHorizontalDirection converts cube.Direction to Java Direction ordinal
// (North=2, South=3, West=4, East=5). HangingEntity rejects 0 (Down) and 1 (Up).
func javaHorizontalDirection(d cube.Direction) int32 {
	switch d {
	case cube.North:
		return 2
	case cube.South:
		return 3
	case cube.West:
		return 4
	case cube.East:
		return 5
	default:
		return 3
	}
}

// paintingVariantName converts a Bedrock motive ID (PascalCase or snake_case)
// to a Java minecraft:painting_variant registry identifier.
func paintingVariantName(motive string) string {
	if motive == "" {
		return "minecraft:kebab"
	}
	motive = strings.TrimPrefix(motive, "minecraft:")
	var b strings.Builder
	b.WriteString("minecraft:")
	runes := []rune(motive)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 && runes[i-1] != '_' && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// buildEntityMetadata builds the protocol-compatible entity data entries (indices 0..20+) for e.
func (s *Session) buildEntityMetadata(e world.Entity) []v777.EntityDataEntry {
	data := s.table()
	entries := s.buildBaseEntityMetadata(e)
	var beh entity.Behaviour
	if holder, ok := e.(interface{ Behaviour() entity.Behaviour }); ok {
		beh = holder.Behaviour()
	}
	switch e.H().Type().EncodeEntity() {
	case "minecraft:item":
		var st item.Stack
		if ib, ok := beh.(*entity.ItemBehaviour); ok {
			st = ib.Item()
		}
		entries = append(entries, v777.EntityDataEntry{
			Index: 8, Serializer: v777.SerItemStack, Value: encodeItemStack(data, st),
		})
	case "minecraft:tnt":
		entries = appendTNTMetadata(data, s.blockRegistry(), entries, beh)
	case "minecraft:arrow":
		entries = appendArrowMetadata(entries, beh)
	case "minecraft:area_effect_cloud":
		entries = appendCloudMetadata(data, entries, beh)
	case "minecraft:fireworks_rocket":
		entries = s.appendFireworkMetadata(data, entries, beh)
	case "minecraft:painting":
		entries = appendPaintingMetadata(data, entries, e)
	case "minecraft:ender_crystal":
		entries = appendEndCrystalMetadata(entries, e)
	case "minecraft:eye_of_ender_signal":
		entries = append(entries, v777.EntityDataEntry{
			Index: 8, Serializer: v777.SerItemStack, Value: encodeItemStack(data, item.NewStack(item.EnderEye{}, 1)),
		})
	case "minecraft:boat", "minecraft:chest_boat":
		entries = appendBoatMetadata(entries, beh)
	case "minecraft:xp_orb":
		if orb, ok := beh.(*entity.ExperienceOrbBehaviour); ok {
			entries = append(entries, v777.EntityDataEntry{
				Index: 8, Serializer: v777.SerInt, Value: int32(max(0, orb.Experience())),
			})
		}
	case "minecraft:fishing_hook":
		if fh, ok := beh.(*entity.FishingHookBehaviour); ok {
			var hookedID int32
			if h := fh.HookedIn(); h != nil {
				if id, found := s.lookupEntityID(h); found {
					hookedID = id + 1
				}
			}
			entries = append(entries,
				v777.EntityDataEntry{Index: 8, Serializer: v777.SerInt, Value: hookedID},
				v777.EntityDataEntry{Index: 9, Serializer: v777.SerBoolean, Value: fh.Biting()},
			)
		}
	default:
		if living, ok := e.(entity.Living); ok {
			entries = s.appendLivingMetadata(entries, e, living)
		}
	}
	return filterEntitySerializers(data, entries)
}

func filterEntitySerializers(data *javadata.Table, entries []v777.EntityDataEntry) []v777.EntityDataEntry {
	if data == nil || data.Protocol() >= 777 {
		return entries
	}
	maxSer := int32(data.EntityDataSerializerCount())
	if maxSer <= 0 || maxSer > v777.SerDyeColor {
		maxSer = v777.SerDyeColor // Serializer 43 (DYE_COLOR) was added in 777.
	}
	out := entries[:0]
	for _, entry := range entries {
		if entry.Serializer >= 0 && entry.Serializer < maxSer {
			out = append(out, entry)
		}
	}
	return out
}

func (s *Session) buildBaseEntityMetadata(e world.Entity) []v777.EntityDataEntry {
	nameTag, nameVisible := s.resolvedNameTag(e)
	var nameOpt java.Optional[any]
	if nameTag != "" {
		nameOpt = java.Some(javatext.NBT(text.ParseLegacy(nameTag)))
	}
	return []v777.EntityDataEntry{
		{Index: 0, Serializer: v777.SerByte, Value: s.entitySharedFlags(e)},
		{Index: 1, Serializer: v777.SerInt, Value: entityAirTicks(e)},
		{Index: 2, Serializer: v777.SerOptionalComponent, Value: nameOpt},
		{Index: 3, Serializer: v777.SerBoolean, Value: nameVisible},
		{Index: 4, Serializer: v777.SerBoolean, Value: entitySilent(e)},
		{Index: 5, Serializer: v777.SerBoolean, Value: entityNoGravity(e)},
		{Index: 6, Serializer: v777.SerPose, Value: entityPose(e)},
		{Index: 7, Serializer: v777.SerInt, Value: entityFrozenTicks(e)},
	}
}

func (s *Session) entitySharedFlags(e world.Entity) byte {
	var flags byte
	if f, ok := e.(interface{ OnFireDuration() time.Duration }); ok && f.OnFireDuration() > 0 {
		flags |= 0x01
	}
	if sn, ok := e.(interface{ Sneaking() bool }); ok && sn.Sneaking() {
		flags |= 0x02
	}
	if sp, ok := e.(interface{ Sprinting() bool }); ok && sp.Sprinting() {
		flags |= 0x08
	}
	if sw, ok := e.(interface{ Swimming() bool }); ok && sw.Swimming() {
		flags |= 0x10
	}
	if s.entityInvisible(e) {
		flags |= 0x20
	}
	if gl, ok := e.(interface{ Gliding() bool }); ok && gl.Gliding() {
		flags |= 0x80
	}
	return flags
}

func (s *Session) entityInvisible(e world.Entity) bool {
	if s.viewLayer != nil && s.viewLayerActive.Load() {
		vis := s.viewLayer.Visibility(e)
		if vis == world.EnforceInvisible() {
			return true
		}
		if vis == world.EnforceVisible() {
			return false
		}
	}
	if gm, ok := e.(interface{ GameMode() world.GameMode }); ok && !gm.GameMode().Visible() {
		return true
	}
	if inv, ok := e.(interface{ Invisible() bool }); ok && inv.Invisible() {
		return true
	}
	return false
}

func (s *Session) resolvedNameTag(e world.Entity) (name string, visible bool) {
	visible = true
	if nt, ok := e.(interface{ NameTag() string }); ok {
		name = nt.NameTag()
	} else if ent, ok := e.(*entity.Ent); ok {
		if nt, ok := ent.Behaviour().(interface{ NameTag() string }); ok {
			name = nt.NameTag()
		}
	}
	if as, ok := e.(interface{ AlwaysShowNameTag() bool }); ok {
		visible = as.AlwaysShowNameTag()
	} else if ent, ok := e.(*entity.Ent); ok {
		if as, ok := ent.Behaviour().(interface{ AlwaysShowNameTag() bool }); ok {
			visible = as.AlwaysShowNameTag()
		}
	}
	if s.viewLayer != nil && s.viewLayerActive.Load() {
		if ov, ok := s.viewLayer.NameTag(e); ok {
			name = ov
		}
		if ov, ok := s.viewLayer.AlwaysShowNameTag(e); ok {
			visible = ov
		}
	}
	return name, visible && name != ""
}

func entityAirTicks(e world.Entity) int32 {
	if br, ok := e.(interface{ AirSupply() time.Duration }); ok {
		ticks := int32(br.AirSupply().Milliseconds() / 50)
		if ticks < 0 {
			return 0
		}
		return ticks
	}
	return 300
}

func entitySilent(e world.Entity) bool {
	if sl, ok := e.(interface{ Silent() bool }); ok {
		return sl.Silent()
	}
	return false
}

func entityNoGravity(e world.Entity) bool {
	if im, ok := e.(interface{ Immobile() bool }); ok {
		return im.Immobile()
	}
	return false
}

func entityFrozenTicks(e world.Entity) int32 {
	if fr, ok := e.(interface{ FrozenTicks() int }); ok {
		return int32(max(0, min(fr.FrozenTicks(), 140)))
	}
	return 0
}

func entityPose(e world.Entity) int32 {
	if living, ok := e.(entity.Living); ok && living.Dead() {
		return v777.PoseDying
	}
	if wp, ok := e.(interface {
		WardenPose() (emerging, digging, roaring, sniffing, sonicBoom bool)
	}); ok {
		emerging, digging, roaring, sniffing, _ := wp.WardenPose()
		switch {
		case emerging:
			return v777.PoseEmerging
		case digging:
			return v777.PoseDigging
		case roaring:
			return v777.PoseRoaring
		case sniffing:
			return v777.PoseSniffing
		}
	}
	if sl, ok := e.(interface{ Sleeping() (cube.Pos, bool) }); ok {
		if _, ok := sl.Sleeping(); ok {
			return v777.PoseSleeping
		}
	}
	if gl, ok := e.(interface{ Gliding() bool }); ok && gl.Gliding() {
		return v777.PoseFallFlying
	}
	if sw, ok := e.(interface{ Swimming() bool }); ok && sw.Swimming() {
		return v777.PoseSwimming
	}
	if cr, ok := e.(interface{ Crawling() bool }); ok && cr.Crawling() {
		return v777.PoseSwimming
	}
	if sn, ok := e.(interface{ Sneaking() bool }); ok && sn.Sneaking() {
		return v777.PoseCrouching
	}
	return v777.PoseStanding
}

func (s *Session) appendLivingMetadata(entries []v777.EntityDataEntry, e world.Entity, living entity.Living) []v777.EntityDataEntry {
	var handStates byte
	if us, ok := e.(interface{ UsingItem() bool }); ok && us.UsingItem() {
		handStates |= 0x01
		if uo, ok := e.(interface{ UsingOffHand() bool }); ok && uo.UsingOffHand() {
			handStates |= 0x02
		}
	}
	health := float32(living.Health())
	if living.Dead() || health < 0 {
		health = 0
	}
	particles, ambience := livingEffectParticles(s.table(), living.Effects())
	var sleepPos java.Optional[java.Position]
	if sl, ok := e.(interface{ Sleeping() (cube.Pos, bool) }); ok {
		if pos, sleeping := sl.Sleeping(); sleeping {
			sleepPos = java.Some(java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])})
		}
	}
	entries = append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerByte, Value: handStates},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerFloat, Value: health},
		v777.EntityDataEntry{Index: 10, Serializer: v777.SerParticles, Value: particles},
		v777.EntityDataEntry{Index: 11, Serializer: v777.SerBoolean, Value: ambience},
		v777.EntityDataEntry{Index: 12, Serializer: v777.SerInt, Value: int32(0)},
		v777.EntityDataEntry{Index: 13, Serializer: v777.SerInt, Value: int32(0)},
		v777.EntityDataEntry{Index: 14, Serializer: v777.SerOptionalBlockPos, Value: sleepPos},
	)
	if _, isPlayer := e.(Controllable); isPlayer || e.H().Type().EncodeEntity() == "minecraft:player" {
		return s.appendPlayerMetadata(entries, e)
	}
	return appendMobMetadata(s.table(), s.blockRegistry(), entries, e)
}

func (s *Session) appendPlayerMetadata(entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	mainHand := v777.ArmRight
	skinParts := byte(0x7F)
	if e.H() == s.ent {
		mainHand = s.mainHand.Load()
		if s.skinPartsSet.Load() {
			skinParts = byte(s.skinParts.Load())
		}
	}
	var absorption float32
	if ab, ok := e.(interface{ Absorption() float64 }); ok {
		absorption = float32(ab.Absorption())
	}
	return append(entries,
		v777.EntityDataEntry{Index: 15, Serializer: v777.SerHumanoidArm, Value: mainHand},
		v777.EntityDataEntry{Index: 16, Serializer: v777.SerByte, Value: skinParts},
		v777.EntityDataEntry{Index: 17, Serializer: v777.SerFloat, Value: absorption},
		v777.EntityDataEntry{Index: 18, Serializer: v777.SerInt, Value: int32(0)},
		v777.EntityDataEntry{Index: 19, Serializer: v777.SerOptionalUnsignedInt, Value: java.None[int32]()},
		v777.EntityDataEntry{Index: 20, Serializer: v777.SerOptionalUnsignedInt, Value: java.None[int32]()},
	)
}

var ageableMobIDs = map[string]struct{}{
	"minecraft:armadillo": {}, "minecraft:axolotl": {}, "minecraft:bee": {},
	"minecraft:camel": {}, "minecraft:camel_husk": {}, "minecraft:cat": {},
	"minecraft:chicken": {}, "minecraft:cow": {}, "minecraft:dolphin": {},
	"minecraft:donkey": {}, "minecraft:fox": {}, "minecraft:frog": {},
	"minecraft:glow_squid": {}, "minecraft:goat": {}, "minecraft:happy_ghast": {},
	"minecraft:hoglin": {}, "minecraft:horse": {}, "minecraft:llama": {},
	"minecraft:mooshroom": {}, "minecraft:mule": {}, "minecraft:nautilus": {},
	"minecraft:ocelot": {}, "minecraft:panda": {}, "minecraft:parrot": {},
	"minecraft:pig": {}, "minecraft:polar_bear": {}, "minecraft:rabbit": {},
	"minecraft:sheep": {}, "minecraft:skeleton_horse": {}, "minecraft:sniffer": {},
	"minecraft:squid": {}, "minecraft:strider": {}, "minecraft:trader_llama": {},
	"minecraft:turtle": {}, "minecraft:villager": {}, "minecraft:wandering_trader": {},
	"minecraft:wolf": {}, "minecraft:zombie_horse": {}, "minecraft:zombie_nautilus": {},
}

var zombieLikeBabyIDs = map[string]struct{}{
	"minecraft:zombie": {}, "minecraft:husk": {}, "minecraft:drowned": {},
	"minecraft:zombie_villager": {}, "minecraft:zombified_piglin": {}, "minecraft:zoglin": {},
	"minecraft:frostbite": {},
}

func appendMobMetadata(data *javadata.Table, reg world.BlockRegistry, entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	if data == nil {
		data = javadata.Latest()
	}
	var mobFlags byte
	if entityNoGravity(e) {
		mobFlags |= 0x01
	}
	if ag, ok := e.(interface{ Aggressive() bool }); ok && ag.Aggressive() {
		mobFlags |= 0x04
	}
	entries = append(entries, v777.EntityDataEntry{Index: 15, Serializer: v777.SerByte, Value: mobFlags})
	cid := world.CanonicalEntityID(e)
	wireID := cid
	if _, resolved, _, ok := data.ResolveEntityType(cid); ok && resolved != "" {
		wireID = resolved
	} else if _, resolved, _, ok := data.ResolveEntityType(world.CanonicalEntityTypeID(e.H().Type().EncodeEntity())); ok && resolved != "" {
		wireID = resolved
	}
	if wireID == "minecraft:ender_dragon" {
		if dp, ok := e.(interface{ DragonPhaseID() int32 }); ok {
			entries = append(entries, v777.EntityDataEntry{
				Index: 16, Serializer: v777.SerInt, Value: dp.DragonPhaseID(),
			})
		}
	}
	if wireID == "minecraft:enderman" {
		entries = appendEndermanMetadata(data, reg, entries, e)
	}
	if wireID == "minecraft:ghast" {
		if ch, ok := e.(interface{ Charging() bool }); ok {
			entries = append(entries, v777.EntityDataEntry{
				Index: 16, Serializer: v777.SerBoolean, Value: ch.Charging(),
			})
		}
	}
	if wireID == "minecraft:blaze" {
		if br, ok := e.(interface{ Burning() bool }); ok {
			var flags byte
			if br.Burning() {
				flags |= 0x01
			}
			entries = append(entries, v777.EntityDataEntry{
				Index: 16, Serializer: v777.SerByte, Value: flags,
			})
		}
	}
	if wireID == "minecraft:witch" {
		drinking := false
		if us, ok := e.(interface{ UsingItem() bool }); ok {
			drinking = us.UsingItem()
		}
		entries = append(entries,
			v777.EntityDataEntry{Index: 16, Serializer: v777.SerBoolean, Value: false},
			v777.EntityDataEntry{Index: 17, Serializer: v777.SerBoolean, Value: drinking},
		)
	}
	entries = appendAgeableMobMetadata(entries, wireID, e)
	if sh, ok := e.(*entity.Sheep); ok && wireID == "minecraft:sheep" {
		wool := byte(sh.WoolColor() & 0x0F)
		if sh.Sheared() {
			wool |= 0x10
		}
		entries = append(entries, v777.EntityDataEntry{Index: 18, Serializer: v777.SerByte, Value: wool})
	}
	if wireID == "minecraft:shulker" {
		entries = appendShulkerMetadata(entries, e)
	}
	if sc, ok := e.(*entity.SulfurCube); ok && wireID == "minecraft:sulfur_cube" {
		entries = append(entries,
			v777.EntityDataEntry{Index: 16, Serializer: v777.SerBoolean, Value: sc.Baby()},
			v777.EntityDataEntry{Index: 17, Serializer: v777.SerBoolean, Value: false},
			v777.EntityDataEntry{Index: 18, Serializer: v777.SerInt, Value: int32(sc.Size())},
			v777.EntityDataEntry{Index: 19, Serializer: v777.SerInt, Value: int32(sc.MaxFuse())},
			v777.EntityDataEntry{Index: 20, Serializer: v777.SerBoolean, Value: sc.FromBucket()},
		)
	}
	if wireID == "minecraft:warden" {
		if wa, ok := e.(interface{ ClientAnger() int }); ok {
			entries = append(entries, v777.EntityDataEntry{
				Index: 16, Serializer: v777.SerInt, Value: int32(wa.ClientAnger()),
			})
		}
	}
	entries = appendVillagerMetadata(data, entries, wireID, e)
	return entries
}

func appendAgeableMobMetadata(entries []v777.EntityDataEntry, wireID string, e world.Entity) []v777.EntityDataEntry {
	baby, ok := e.(interface{ Baby() bool })
	if !ok {
		return entries
	}
	switch {
	case wireID == "minecraft:piglin":
		entries = append(entries,
			v777.EntityDataEntry{Index: 16, Serializer: v777.SerBoolean, Value: false},
			v777.EntityDataEntry{Index: 17, Serializer: v777.SerBoolean, Value: baby.Baby()},
		)
	case func() bool { _, ok := zombieLikeBabyIDs[wireID]; return ok }():
		entries = append(entries, v777.EntityDataEntry{Index: 16, Serializer: v777.SerBoolean, Value: baby.Baby()})
	case func() bool { _, ok := ageableMobIDs[wireID]; return ok }():
		entries = append(entries,
			v777.EntityDataEntry{Index: 16, Serializer: v777.SerBoolean, Value: baby.Baby()},
			v777.EntityDataEntry{Index: 17, Serializer: v777.SerBoolean, Value: false},
		)
	}
	return entries
}

func resolveVillagerData(data *javadata.Table, vType, prof string, level int) v777.EntityVillagerData {
	if data == nil {
		data = javadata.Latest()
	}
	typeID, ok := data.VillagerTypeID(vType)
	if !ok {
		typeID, _ = data.VillagerTypeID("minecraft:plains")
	}
	profID, ok := data.VillagerProfessionID(prof)
	if !ok {
		profID, _ = data.VillagerProfessionID("minecraft:none")
	}
	if level < 1 {
		level = 1
	}
	return v777.EntityVillagerData{
		TypeID:       typeID,
		ProfessionID: profID,
		Level:        int32(level),
	}
}

func appendVillagerMetadata(data *javadata.Table, entries []v777.EntityDataEntry, wireID string, e world.Entity) []v777.EntityDataEntry {
	switch wireID {
	case "minecraft:villager":
		if v, ok := e.(*entity.Villager); ok {
			vd := resolveVillagerData(data, v.Variant(), v.Profession(), v.MerchantLevel())
			entries = append(entries,
				v777.EntityDataEntry{Index: 18, Serializer: v777.SerInt, Value: int32(0)},
				v777.EntityDataEntry{Index: 19, Serializer: v777.SerVillagerData, Value: vd},
			)
		}
	case "minecraft:zombie_villager":
		if zv, ok := e.(interface{ VillagerData() (string, string) }); ok {
			prof, vType := zv.VillagerData()
			converting := false
			if cv, ok := e.(interface{ Converting() bool }); ok {
				converting = cv.Converting()
			}
			vd := resolveVillagerData(data, vType, prof, 1)
			entries = append(entries,
				v777.EntityDataEntry{Index: 17, Serializer: v777.SerInt, Value: int32(0)},
				v777.EntityDataEntry{Index: 18, Serializer: v777.SerBoolean, Value: false},
				v777.EntityDataEntry{Index: 19, Serializer: v777.SerBoolean, Value: converting},
				v777.EntityDataEntry{Index: 20, Serializer: v777.SerVillagerData, Value: vd},
			)
		}
	}
	return entries
}

func appendShulkerMetadata(entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	sh, ok := e.(interface {
		AttachFace() cube.Face
		Peek() uint8
		Color() uint8
	})
	if !ok {
		return entries
	}
	col := sh.Color()
	if col <= 15 {
		col = 15 - col
	} else {
		col = 16
	}
	return append(entries,
		v777.EntityDataEntry{Index: 16, Serializer: v777.SerDirection, Value: int32(sh.AttachFace())},
		v777.EntityDataEntry{Index: 17, Serializer: v777.SerByte, Value: byte(sh.Peek())},
		v777.EntityDataEntry{Index: 18, Serializer: v777.SerByte, Value: byte(col)},
	)
}

func appendEndermanMetadata(data *javadata.Table, reg world.BlockRegistry, entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	carryOpt := java.None[int32]()
	if cb, ok := e.(interface{ CarriedBlock() (world.Block, bool) }); ok {
		if b, has := cb.CarriedBlock(); has && b != nil {
			if sid := blockToJavaStateID(data, reg, b); sid > 0 {
				carryOpt = java.Some(sid)
			}
		}
	}
	creepy := false
	if a, ok := e.(interface{ Angry() bool }); ok {
		creepy = a.Angry()
	}
	staredAt := false
	if st, ok := e.(interface{ StaredAt() bool }); ok {
		staredAt = st.StaredAt()
	}
	return append(entries,
		v777.EntityDataEntry{Index: 16, Serializer: v777.SerOptionalBlockState, Value: carryOpt},
		v777.EntityDataEntry{Index: 17, Serializer: v777.SerBoolean, Value: creepy},
		v777.EntityDataEntry{Index: 18, Serializer: v777.SerBoolean, Value: staredAt},
	)
}

func livingEffectParticles(data *javadata.Table, effects []effect.Effect) ([]v777.ParticleOptions, bool) {
	if len(effects) == 0 {
		return nil, false
	}
	if data == nil {
		data = javadata.Latest()
	}
	particleID, _, _, ok := data.ResolveParticleType("minecraft:entity_effect")
	if !ok {
		return nil, false
	}
	var list []v777.ParticleOptions
	allAmbient := true
	for _, ef := range effects {
		if ef.ParticlesHidden() {
			continue
		}
		if !ef.Ambient() {
			allAmbient = false
		}
		c := ef.Type().RGBA()
		argb := int32(uint32(0xFF)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
		list = append(list, v777.ParticleOptions{TypeID: particleID, Color: argb})
	}
	if len(list) == 0 {
		return nil, false
	}
	return list, allAmbient
}

func appendBoatMetadata(entries []v777.EntityDataEntry, beh entity.Behaviour) []v777.EntityDataEntry {
	var hurtTime, hurtDir int32
	var damage float32
	var paddleLeft, paddleRight bool
	if b, ok := beh.(interface {
		RollingAmplitude() int
		RollingDirection() int
		Damage() float64
	}); ok {
		hurtTime = int32(b.RollingAmplitude())
		hurtDir = int32(b.RollingDirection())
		damage = float32(b.Damage())
	}
	if p, ok := beh.(interface {
		PaddleLeft() bool
		PaddleRight() bool
	}); ok {
		paddleLeft = p.PaddleLeft()
		paddleRight = p.PaddleRight()
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerInt, Value: hurtTime},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerInt, Value: hurtDir},
		v777.EntityDataEntry{Index: 10, Serializer: v777.SerFloat, Value: damage},
		v777.EntityDataEntry{Index: 11, Serializer: v777.SerBoolean, Value: paddleLeft},
		v777.EntityDataEntry{Index: 12, Serializer: v777.SerBoolean, Value: paddleRight},
		v777.EntityDataEntry{Index: 13, Serializer: v777.SerInt, Value: int32(0)},
	)
}

func appendTNTMetadata(data *javadata.Table, reg world.BlockRegistry, entries []v777.EntityDataEntry, beh entity.Behaviour) []v777.EntityDataEntry {
	var fuseTicks int32 = 80
	if tb, ok := beh.(interface{ Fuse() time.Duration }); ok {
		fuseTicks = int32(tb.Fuse().Milliseconds() / 50)
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerInt, Value: fuseTicks},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerBlockState, Value: blockToJavaStateID(data, reg, block.TNT{})},
	)
}

func appendArrowMetadata(entries []v777.EntityDataEntry, beh entity.Behaviour) []v777.EntityDataEntry {
	var flags byte
	var color int32 = -1
	if pb, ok := beh.(*entity.ProjectileBehaviour); ok {
		if pb.Critical() {
			flags |= 0x01
		}
		if effects := pb.Potion().Effects(); len(effects) > 0 {
			c := effects[0].Type().RGBA()
			color = int32(c.R)<<16 | int32(c.G)<<8 | int32(c.B)
		}
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerByte, Value: flags},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerByte, Value: byte(0)},
		v777.EntityDataEntry{Index: 10, Serializer: v777.SerBoolean, Value: false},
		v777.EntityDataEntry{Index: 11, Serializer: v777.SerInt, Value: color},
	)
}

func appendCloudMetadata(data *javadata.Table, entries []v777.EntityDataEntry, beh entity.Behaviour) []v777.EntityDataEntry {
	if data == nil {
		data = javadata.Latest()
	}
	var radius float32 = 3.0
	var particle v777.ParticleOptions
	if ab, ok := beh.(*entity.AreaEffectCloudBehaviour); ok {
		radius = float32(ab.Radius())
		if ab.Particle() == entity.CloudParticleDragonBreath {
			if pid, _, _, ok := data.ResolveParticleType("minecraft:dragon_breath"); ok {
				particle = v777.ParticleOptions{TypeID: pid, Power: 1.0}
			}
		} else if pid, _, _, ok := data.ResolveParticleType("minecraft:entity_effect"); ok {
			particle = v777.ParticleOptions{TypeID: pid, Color: -1}
			if effects := ab.Effects(); len(effects) > 0 {
				c := effects[0].Type().RGBA()
				particle.Color = int32(uint32(0xFF)<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
			}
		}
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerFloat, Value: radius},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerBoolean, Value: false},
		v777.EntityDataEntry{Index: 10, Serializer: v777.SerParticle, Value: particle},
	)
}

func (s *Session) appendFireworkMetadata(data *javadata.Table, entries []v777.EntityDataEntry, beh entity.Behaviour) []v777.EntityDataEntry {
	var fw item.Firework
	attachedID := java.None[int32]()
	if fb, ok := beh.(interface {
		Firework() item.Firework
		Attached() bool
		Owner() *world.EntityHandle
	}); ok {
		fw = fb.Firework()
		if fb.Attached() && fb.Owner() != nil {
			if id, ok := s.lookupEntityID(fb.Owner()); ok {
				attachedID = java.Some(id)
			}
		}
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerItemStack, Value: encodeItemStack(data, item.NewStack(fw, 1))},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerOptionalUnsignedInt, Value: attachedID},
		v777.EntityDataEntry{Index: 10, Serializer: v777.SerBoolean, Value: false},
	)
}

func appendPaintingMetadata(data *javadata.Table, entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	if data == nil {
		data = javadata.Latest()
	}
	var dir int32 = 3
	variantName := "minecraft:kebab"
	if p, ok := e.(*entity.Painting); ok {
		dir = javaHorizontalDirection(p.Facing())
		variantName = paintingVariantName(p.Motive().Name)
	}
	variantID, ok := data.RegistryID("painting_variant", variantName)
	if !ok {
		variantID, _ = data.RegistryID("painting_variant", "minecraft:kebab")
	}
	// In 1.21.6+ (including 26.x / v775-v779), HangingEntity.DATA_DIRECTION is
	// index 8 and Painting.DATA_PAINTING_VARIANT_ID is index 9.
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerDirection, Value: dir},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerPaintingVariant, Value: v777.PaintingVariantHolder{ID: variantID}},
	)
}

func appendEndCrystalMetadata(entries []v777.EntityDataEntry, e world.Entity) []v777.EntityDataEntry {
	var beamOpt java.Optional[java.Position]
	var showBottom bool
	if ec, ok := e.(interface {
		ShowBase() bool
		BeamTarget() (mgl64.Vec3, bool)
	}); ok {
		showBottom = ec.ShowBase()
		if target, ok := ec.BeamTarget(); ok {
			beamOpt = java.Some(java.Position{
				X: int32(math.Floor(target[0])),
				Y: int32(math.Floor(target[1])),
				Z: int32(math.Floor(target[2])),
			})
		}
	}
	return append(entries,
		v777.EntityDataEntry{Index: 8, Serializer: v777.SerOptionalBlockPos, Value: beamOpt},
		v777.EntityDataEntry{Index: 9, Serializer: v777.SerBoolean, Value: showBottom},
	)
}

func blockToJavaStateID(data *javadata.Table, reg world.BlockRegistry, b world.Block) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	if b == nil {
		id, _, _, _ := data.ResolveBlockState("minecraft:air", nil)
		return id
	}
	if reg != nil {
		return blockMapForProtocol(data, reg).mapBlock(b)
	}
	name, rawProps := b.EncodeBlock()
	var strProps map[string]string
	if len(rawProps) > 0 {
		strProps = make(map[string]string, len(rawProps))
		for k, v := range rawProps {
			switch val := v.(type) {
			case string:
				strProps[k] = val
			case bool:
				strProps[k] = strconv.FormatBool(val)
			case int:
				strProps[k] = strconv.Itoa(val)
			case int32:
				strProps[k] = strconv.FormatInt(int64(val), 10)
			case uint8:
				strProps[k] = strconv.Itoa(int(val))
			}
		}
	}
	if canonical, ok := bedrockToJavaAlias[name]; ok {
		name = canonical
	}
	name = strings.Replace(name, "minecraft:concrete_powder", "minecraft:white_concrete_powder", 1)
	if id, _, _, ok := data.ResolveBlockState(name, strProps); ok {
		return id
	}
	id, _, _, _ := data.ResolveBlockState("minecraft:sand", nil)
	return id
}
