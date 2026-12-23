package player

import (
	"log/slog"
	"math"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
	"golang.org/x/text/language"
)

// Config holds options that a Player can be created with.
type Config struct {
	// Client is the client of the player, nil if a remote client does not
	// play it. It is never a typed nil: a nil pointer of a type that
	// implements client.Client counts as a client.
	Client client.Client
	// Log is the logger of the player, which it logs errors of its game
	// through. If nil, slog.Default() is used.
	Log *slog.Logger
	// Left, if not nil, is called once as the player leaves with its
	// client: after it closed its menu and before its inventories are
	// cleared. The server then saves the player and stops counting it
	// online. tx is nil if the player is no longer in any world.
	Left func(tx *world.Tx, p *Player)
	// QuitMessage, unless zero, is written to the chat with the name of the
	// player as it leaves with its client.
	QuitMessage chat.Translation
	// Chat is the chat that the player writes messages to and unsubscribes
	// from on leave. If nil, chat.Global is used.
	Chat *chat.Chat
	// AntiCheat is what the player is checked by: the checks the game runs
	// on what its client asks. If nil, the player is not checked, as a
	// player made without a server is not; a Server passes its own.
	AntiCheat *anticheat.Config
	// AntiCheatExempt, if not nil, is asked whether the player skips a
	// check, anticheat.All standing for every check.
	AntiCheatExempt func(p *Player, c anticheat.Check) bool
	// Permissions, if not nil, returns what the player may do: its level and
	// the abilities of its role, which the player is held to as it builds,
	// mines, uses switches, opens containers and attacks. If nil, the player
	// has the permissions of a member, client.MemberPermissions.
	Permissions func(p *Player) client.Permissions

	Skin skin.Skin
	XUID string
	UUID uuid.UUID
	// DataUUID is the UUID the data of the player is kept by: its record
	// and its spawn points. uuid.Nil means UUID. A server that keys its
	// players by name keeps their data by their names, whatever UUID their
	// clients send.
	DataUUID uuid.UUID
	Name     string
	Locale   language.Tag
	GameMode world.GameMode

	Position               mgl64.Vec3
	Rotation               cube.Rotation
	Velocity               mgl64.Vec3
	Health                 float64
	MaxHealth              float64
	FoodTick               int
	Food                   int
	Exhaustion, Saturation float64
	AirSupply              int
	MaxAirSupply           int
	TimeSinceRest          int32
	EnchantmentSeed        int64
	Experience             int
	HeldSlot               int
	Inventory              *inventory.Inventory
	OffHand                *inventory.Inventory
	Armour                 *inventory.Armour
	EnderChestInventory    *inventory.Inventory
	FireTicks              int64
	FallDistance           float64
	Effects                []effect.Effect
	UnlockedRecipes        []string
	RaidOmenPosition       cube.Pos
	HasRaidOmenPosition    bool
	ShoulderLeft           map[string]any
	ShoulderRight          map[string]any
	// JavaState retains source-only player data not represented by Bedrock.
	ExtraState map[string]any
	// Components holds NBT-encoded persistent ECS components registered via
	// ecs.WithCodec.
	Components map[string]any
	// Respawn data retains the player's Java respawn destination and transition angles.
	RespawnDimension world.Dimension
	RespawnPosition  cube.Pos
	RespawnRotation  cube.Rotation
	HasRespawnPoint  bool
}

// Apply applies fields from a Config to a world.EntityData, filling out empty
// fields with reasonable defaults.
func (cfg Config) Apply(data *world.EntityData) {
	conf := fillDefaults(cfg)

	data.Name, data.Pos, data.Rot = conf.Name, conf.Position, conf.Rotation
	pdata := newPlayerData(cfg, conf)
	playerUUID := conf.DataUUID
	if playerUUID == uuid.Nil {
		playerUUID = conf.UUID
	}
	pdata.dataUUID = playerUUID
	initPortalTravel(pdata, playerUUID)
	pdata.hunger.setState(conf.Food, conf.FoodTick, conf.Exhaustion, conf.Saturation)
	pdata.experience.Add(conf.Experience)
	if len(conf.Components) > 0 {
		data.Components.DecodeNBT(conf.Components)
	}
	data.Data = pdata
}

// newPlayerData makes the data of a player of the configuration conf, which
// fillDefaults made of cfg.
func newPlayerData(cfg, conf Config) *playerData {
	slot := new(uint32)
	atomic.StoreUint32(slot, uint32(conf.HeldSlot))
	unlockedRecipes := recipeSet(conf.UnlockedRecipes)
	var raidOmenPos *cube.Pos
	if conf.HasRaidOmenPosition {
		pos := conf.RaidOmenPosition
		raidOmenPos = &pos
	}
	pdata := &playerData{
		xuid:                conf.XUID,
		ui:                  inventory.New(54, nil),
		inv:                 conf.Inventory,
		enderChest:          conf.EnderChestInventory,
		offHand:             conf.OffHand,
		armour:              conf.Armour,
		hunger:              newHungerManager(),
		health:              entity.NewHealthManager(conf.Health, conf.MaxHealth), // 20, 20
		experience:          entity.NewExperienceManager(),
		effects:             entity.NewEffectManager(conf.Effects...),
		locale:              conf.Locale,
		cooldowns:           make(map[string]time.Time),
		mc:                  &entity.MovementComputer{Gravity: 0.08, Drag: 0.02, DragBeforeGravity: true},
		heldSlot:            slot,
		gameMode:            conf.GameMode,
		skin:                conf.Skin,
		enchantSeed:         conf.EnchantmentSeed,
		c:                   conf.Client,
		log:                 logging.Sub(conf.Log, logging.Player),
		leftHook:            conf.Left,
		quitMessage:         conf.QuitMessage,
		chat:                conf.Chat,
		acConf:              conf.AntiCheat,
		acExempt:            conf.AntiCheatExempt,
		permissions:         conf.Permissions,
		h:                   NopHandler{},
		speed:               0.1,
		flightSpeed:         0.05,
		verticalFlightSpeed: 1.0,
		scale:               1.0,
		airSupplyTicks:      conf.AirSupply,
		maxAirSupplyTicks:   conf.MaxAirSupply,
		timeSinceRest:       conf.TimeSinceRest,
		breathing:           true,
		nameTag:             conf.Name,
		alwaysShowNameTag:   true,
		fireTicks:           conf.FireTicks,
		fallDistance:        conf.FallDistance,
		raidOmenPosition:    raidOmenPos,
		unlockedRecipes:     unlockedRecipes,
		shoulderLeft:        cfg.ShoulderLeft,
		shoulderRight:       cfg.ShoulderRight,
		extraState:          world.CloneNativeEntityNBT(conf.ExtraState),
		wardenSpawnTracker:  decodePlayerWardenTracker(conf.ExtraState),
		respawnDimension:    conf.RespawnDimension,
		respawnPosition:     conf.RespawnPosition,
		respawnRotation:     conf.RespawnRotation,
		hasRespawnPoint:     conf.HasRespawnPoint,
	}
	return pdata
}

// initPortalTravel makes the portal travel of the player data pdata, whose
// data is saved under playerUUID.
func initPortalTravel(pdata *playerData, playerUUID uuid.UUID) {
	pdata.portalTravel = entity.NewPortalTravelComputer()
	// NetherPortalBlock.getPortalTransitionTime: players wait the
	// players_nether_portal_(creative|default)_delay ticks; end portals are
	// immediate.
	pdata.portalTravel.Delay = portalDelay(pdata)
	pdata.portalTravel.Teleport = portalTeleport
	pdata.portalTravel.TeleportAllowed = portalTeleportAllowed
	pdata.portalTravel.DestinationWorld = portalDestination(pdata)
	pdata.portalTravel.SpawnPoint = portalSpawnPoint(pdata, playerUUID)
	pdata.portalTravel.SpawnRotation = portalSpawnRotation(pdata)
	pdata.portalTravel.Player = true
	// Only players create a portal at the destination when no linked portal exists.
	pdata.portalTravel.CreatePortal = true
}

// portalDelay returns the delay of the portal travel of the player data:
// players wait the ticks of the game rule of their game mode, and end portals
// are immediate.
func portalDelay(pdata *playerData) func(tx *world.Tx, target world.Dimension) time.Duration {
	return func(tx *world.Tx, target world.Dimension) time.Duration {
		if target == world.End {
			return 0
		}
		rule := "players_nether_portal_default_delay"
		if pdata.gameMode != nil && pdata.gameMode.CreativeInventory() {
			rule = "players_nether_portal_creative_delay"
		}
		return time.Duration(max(0, tx.World().GameRuleInt(rule))) * time.Second / 20
	}
}

// portalTeleport teleports a traveller to a point of a portal.
func portalTeleport(e entity.Traveller, pos mgl64.Vec3, rotation cube.Rotation, velocity mgl64.Vec3) {
	p := e.(*Player)
	p.data.Rot = rotation
	p.forceTeleport(pos)
	p.data.Vel = velocity
	p.SetVelocity(velocity)
}

// portalTeleportAllowed asks the handler of the traveller if it may teleport.
func portalTeleportAllowed(e entity.Traveller, pos mgl64.Vec3) bool {
	return e.(*Player).dispatchTeleportEvent(pos)
}

// portalDestination returns the function that finds the world a traveller
// reaches through a portal to the target dimension.
func portalDestination(pdata *playerData) func(tx *world.Tx, target world.Dimension) *world.World {
	return func(tx *world.Tx, target world.Dimension) *world.World {
		source := tx.World()
		if source.Dimension() != world.End || target != world.End {
			return source.PortalDestination(target)
		}
		dimension := pdata.respawnDimension
		if !pdata.hasRespawnPoint || dimension == nil {
			dimension = world.Overworld
		}
		if destination := source.PortalDestination(dimension); destination != nil {
			return destination
		}
		return source.DefaultWorld()
	}
}

// portalSpawnPoint returns the function that finds where a player arrives at
// in the world of the transaction.
func portalSpawnPoint(pdata *playerData, playerUUID uuid.UUID) func(tx *world.Tx) mgl64.Vec3 {
	return func(tx *world.Tx) mgl64.Vec3 {
		pos := pdata.respawnPosition
		if !pdata.hasRespawnPoint {
			pos = tx.World().PlayerSpawn(playerUUID)
		} else if pdata.respawnDimension != tx.World().Dimension() {
			return tx.PlayerSpawnPosition(tx.World().Spawn())
		}
		switch tx.World().Dimension() {
		case world.Overworld:
			if bed, ok := tx.Block(pos).(block.Bed); ok && bed.CanRespawnOn() {
				if safe, ok := bed.SafeSpawn(pos, tx); ok {
					return safe.Vec3Middle()
				}
			}
		case world.Nether:
			if respawn, ok := tx.Block(pos).(block.RespawnBlock); ok && respawn.CanRespawnOn() {
				return pos.Vec3Middle()
			}
		}
		return tx.PlayerSpawnPosition(tx.World().Spawn())
	}
}

// portalSpawnRotation returns the function that finds the rotation of a
// player who arrives at their respawn point.
func portalSpawnRotation(pdata *playerData) func(tx *world.Tx) (cube.Rotation, bool) {
	return func(tx *world.Tx) (cube.Rotation, bool) {
		if !pdata.hasRespawnPoint || pdata.respawnDimension != tx.World().Dimension() {
			return cube.Rotation{}, false
		}
		var spawn mgl64.Vec3
		switch tx.World().Dimension() {
		case world.Overworld:
			bed, ok := tx.Block(pdata.respawnPosition).(block.Bed)
			if !ok || !bed.CanRespawnOn() {
				return cube.Rotation{}, false
			}
			safe, ok := bed.SafeSpawn(pdata.respawnPosition, tx)
			if !ok {
				return cube.Rotation{}, false
			}
			spawn = safe.Vec3Middle()
		case world.Nether:
			respawn, ok := tx.Block(pdata.respawnPosition).(block.RespawnBlock)
			if !ok || !respawn.CanRespawnOn() {
				return cube.Rotation{}, false
			}
			spawn = pdata.respawnPosition.Vec3Middle()
		default:
			return cube.Rotation{}, false
		}
		dx := float64(pdata.respawnPosition[0]) + 0.5 - spawn[0]
		dz := float64(pdata.respawnPosition[2]) + 0.5 - spawn[2]
		yaw := math.Atan2(dz, dx)*180/math.Pi - 90
		yaw = math.Mod(yaw+180, 360)
		if yaw < 0 {
			yaw += 360
		}
		return cube.Rotation{yaw - 180, 0}, true
	}
}

// recipeSet returns the set of the recipes of the IDs passed.
func recipeSet(ids []string) map[string]struct{} {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

// fillDefaults fills empty fields in a Config with reasonable default values.
func fillDefaults(conf Config) Config {
	if conf.Log == nil {
		conf.Log = slog.Default()
	}
	if conf.Chat == nil {
		conf.Chat = chat.Global
	}
	if (conf.Locale == language.Tag{}) {
		conf.Locale = language.BritishEnglish
	}
	if conf.Inventory == nil {
		conf.Inventory = inventory.New(36, nil)
	}
	if conf.EnderChestInventory == nil {
		conf.EnderChestInventory = inventory.New(27, nil)
	}
	if conf.OffHand == nil {
		conf.OffHand = inventory.New(1, nil)
	}
	if conf.Armour == nil {
		conf.Armour = inventory.NewArmour(nil)
	}
	if conf.Food == 0 && conf.FoodTick == 0 && conf.Exhaustion == 0 && conf.Saturation == 0 {
		conf.Food, conf.Saturation = 20, 5
	}
	if conf.EnchantmentSeed == 0 {
		conf.EnchantmentSeed = rand.Int64()
	}
	if conf.MaxAirSupply == 0 {
		conf.AirSupply, conf.MaxAirSupply = 300, 300
	}
	if conf.MaxHealth == 0 {
		conf.MaxHealth, conf.Health = 20, 20
	}
	if conf.GameMode == nil {
		conf.GameMode = world.GameModeSurvival
	}
	if conf.HeldSlot < 0 || conf.HeldSlot > 8 {
		// Clamp corrupted configs to a valid hotbar slot to avoid invalid inventory access.
		conf.HeldSlot = 0
	}
	return conf
}
