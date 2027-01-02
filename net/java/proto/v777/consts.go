// Package v777 implements the wire codecs and packet IDs for Minecraft:
// Java Edition 26.3 (protocol version 777).
package v777

// Protocol and data version constants for Minecraft: Java Edition 26.3.
const (
	ProtocolVersion   int32 = 777
	WorldVersion      int32 = 5023
	PackDataMajor     int32 = 121
	PackResourceMajor int32 = 97
)

// Handshake intentions (C2S 0x00).
const (
	IntentionStatus   int32 = 1
	IntentionLogin    int32 = 2
	IntentionTransfer int32 = 3
)

// Handshake packet IDs.
const (
	HandshakeC2SIntention int32 = 0x00
)

// Status packet IDs.
const (
	StatusS2CResponse int32 = 0x00
	StatusS2CPong     int32 = 0x01

	StatusC2SRequest int32 = 0x00
	StatusC2SPing    int32 = 0x01
)

// Login packet IDs.
const (
	LoginS2CDisconnect  int32 = 0x00
	LoginS2CHello       int32 = 0x01
	LoginS2CFinished    int32 = 0x02
	LoginS2CCompression int32 = 0x03
	LoginS2CCustomQuery int32 = 0x04
	LoginS2CCookieReq   int32 = 0x05

	LoginC2SHello        int32 = 0x00
	LoginC2SKey          int32 = 0x01
	LoginC2SCustomAnswer int32 = 0x02
	LoginC2SAcknowledged int32 = 0x03
	LoginC2SCookieResp   int32 = 0x04
)

// Configuration packet IDs.
const (
	ConfigS2CCookieRequest         int32 = 0x00
	ConfigS2CCustomPayload         int32 = 0x01
	ConfigS2CDisconnect            int32 = 0x02
	ConfigS2CFinishConfiguration   int32 = 0x03
	ConfigS2CKeepAlive             int32 = 0x04
	ConfigS2CPing                  int32 = 0x05
	ConfigS2CResetChat             int32 = 0x06
	ConfigS2CRegistryData          int32 = 0x07
	ConfigS2CResourcePackPop       int32 = 0x08
	ConfigS2CResourcePackPush      int32 = 0x09
	ConfigS2CPostEffects           int32 = 0x0A
	ConfigS2CStoreCookie           int32 = 0x0B
	ConfigS2CTransfer              int32 = 0x0C
	ConfigS2CUpdateEnabledFeatures int32 = 0x0D
	ConfigS2CUpdateTags            int32 = 0x0E
	ConfigS2CSelectKnownPacks      int32 = 0x0F
	ConfigS2CCustomReportDetails   int32 = 0x10
	ConfigS2CServerLinks           int32 = 0x11
	ConfigS2CClearDialog           int32 = 0x12
	ConfigS2CShowDialog            int32 = 0x13
	ConfigS2CCodeOfConduct         int32 = 0x14

	ConfigC2SClientInformation   int32 = 0x00
	ConfigC2SCookieResponse      int32 = 0x01
	ConfigC2SCustomPayload       int32 = 0x02
	ConfigC2SFinishConfiguration int32 = 0x03
	ConfigC2SKeepAlive           int32 = 0x04
	ConfigC2SPong                int32 = 0x05
	ConfigC2SResourcePack        int32 = 0x06
	ConfigC2SSelectKnownPacks    int32 = 0x07
	ConfigC2SCustomClickAction   int32 = 0x08
	ConfigC2SAcceptCodeOfConduct int32 = 0x09
)

// Play Clientbound (S2C) packet IDs (0x00..0x8F).
const (
	PlayS2CBundleDelimiter          int32 = 0x00
	PlayS2CAddEntity                int32 = 0x01
	PlayS2CAnimate                  int32 = 0x02
	PlayS2CAwardStats               int32 = 0x03
	PlayS2CBlockChangedAck          int32 = 0x04
	PlayS2CBlockDestruction         int32 = 0x05
	PlayS2CBlockEntityData          int32 = 0x06
	PlayS2CBlockEvent               int32 = 0x07
	PlayS2CBlockUpdate              int32 = 0x08
	PlayS2CBossEvent                int32 = 0x09
	PlayS2CChangeDifficulty         int32 = 0x0A
	PlayS2CChunkBatchFinished       int32 = 0x0B
	PlayS2CChunkBatchStart          int32 = 0x0C
	PlayS2CChunksBiomes             int32 = 0x0D
	PlayS2CClearTitles              int32 = 0x0E
	PlayS2CCommandSuggestions       int32 = 0x0F
	PlayS2CCommands                 int32 = 0x10
	PlayS2CContainerClose           int32 = 0x11
	PlayS2CContainerSetContent      int32 = 0x12
	PlayS2CContainerSetData         int32 = 0x13
	PlayS2CContainerSetSlot         int32 = 0x14
	PlayS2CCookieRequest            int32 = 0x15
	PlayS2CCooldown                 int32 = 0x16
	PlayS2CCustomChatCompletions    int32 = 0x17
	PlayS2CCustomPayload            int32 = 0x18
	PlayS2CDamageEvent              int32 = 0x19
	PlayS2CDebugBlockValue          int32 = 0x1A
	PlayS2CDebugChunkValue          int32 = 0x1B
	PlayS2CDebugEntityValue         int32 = 0x1C
	PlayS2CDebugEvent               int32 = 0x1D
	PlayS2CDebugSample              int32 = 0x1E
	PlayS2CDeleteChat               int32 = 0x1F
	PlayS2CDisconnect               int32 = 0x20
	PlayS2CDisguisedChat            int32 = 0x21
	PlayS2CEntityEvent              int32 = 0x22
	PlayS2CEntityPositionSync       int32 = 0x23
	PlayS2CExplode                  int32 = 0x24
	PlayS2CAddTransientBlock        int32 = 0x25
	PlayS2CForgetLevelChunk         int32 = 0x26
	PlayS2CGameEvent                int32 = 0x27
	PlayS2CGameRuleValues           int32 = 0x28
	PlayS2CGameTestHighlightPos     int32 = 0x29
	PlayS2CMountScreenOpen          int32 = 0x2A
	PlayS2CHurtAnimation            int32 = 0x2B
	PlayS2CInitializeBorder         int32 = 0x2C
	PlayS2CKeepAlive                int32 = 0x2D
	PlayS2CLevelChunkWithLight      int32 = 0x2E
	PlayS2CLevelEvent               int32 = 0x2F
	PlayS2CLevelParticles           int32 = 0x30
	PlayS2CLightUpdate              int32 = 0x31
	PlayS2CLogin                    int32 = 0x32
	PlayS2CLowDiskSpaceWarning      int32 = 0x33
	PlayS2CMapItemData              int32 = 0x34
	PlayS2CMerchantOffers           int32 = 0x35
	PlayS2CMoveEntityPos            int32 = 0x36
	PlayS2CMoveEntityPosRot         int32 = 0x37
	PlayS2CMoveMinecartAlongTrack   int32 = 0x38
	PlayS2CMoveEntityRot            int32 = 0x39
	PlayS2CMoveVehicle              int32 = 0x3A
	PlayS2COpenBook                 int32 = 0x3B
	PlayS2COpenScreen               int32 = 0x3C
	PlayS2COpenSignEditor           int32 = 0x3D
	PlayS2CPing                     int32 = 0x3E
	PlayS2CPongResponse             int32 = 0x3F
	PlayS2CPlaceGhostRecipe         int32 = 0x40
	PlayS2CPlayerAbilities          int32 = 0x41
	PlayS2CPlayerChat               int32 = 0x42
	PlayS2CPlayerCombatEnd          int32 = 0x43
	PlayS2CPlayerCombatEnter        int32 = 0x44
	PlayS2CPlayerCombatKill         int32 = 0x45
	PlayS2CPlayerInfoRemove         int32 = 0x46
	PlayS2CPlayerInfoUpdate         int32 = 0x47
	PlayS2CPlayerLookAt             int32 = 0x48
	PlayS2CPlayerPosition           int32 = 0x49
	PlayS2CPlayerRotation           int32 = 0x4A
	PlayS2CRecipeBookAdd            int32 = 0x4B
	PlayS2CRecipeBookRemove         int32 = 0x4C
	PlayS2CRecipeBookSettings       int32 = 0x4D
	PlayS2CRemoveEntities           int32 = 0x4E
	PlayS2CRemoveMobEffect          int32 = 0x4F
	PlayS2CResetScore               int32 = 0x50
	PlayS2CResourcePackPop          int32 = 0x51
	PlayS2CResourcePackPush         int32 = 0x52
	PlayS2CPostEffects              int32 = 0x53
	PlayS2CRespawn                  int32 = 0x54
	PlayS2CRotateHead               int32 = 0x55
	PlayS2CSectionBlocksUpdate      int32 = 0x56
	PlayS2CSelectAdvancementsTab    int32 = 0x57
	PlayS2CServerData               int32 = 0x58
	PlayS2CSetActionBarText         int32 = 0x59
	PlayS2CSetBorderCenter          int32 = 0x5A
	PlayS2CSetBorderLerpSize        int32 = 0x5B
	PlayS2CSetBorderSize            int32 = 0x5C
	PlayS2CSetBorderWarningDelay    int32 = 0x5D
	PlayS2CSetBorderWarningDistance int32 = 0x5E
	PlayS2CSetCamera                int32 = 0x5F
	PlayS2CSetChunkCacheCenter      int32 = 0x60
	PlayS2CSetChunkCacheRadius      int32 = 0x61
	PlayS2CSetCursorItem            int32 = 0x62
	PlayS2CSetDefaultSpawnPosition  int32 = 0x63
	PlayS2CSetDisplayObjective      int32 = 0x64
	PlayS2CSetEntityData            int32 = 0x65
	PlayS2CSetEntityLink            int32 = 0x66
	PlayS2CSetEntityMotion          int32 = 0x67
	PlayS2CSetEquipment             int32 = 0x68
	PlayS2CSetExperience            int32 = 0x69
	PlayS2CSetHealth                int32 = 0x6A
	PlayS2CSetHeldSlot              int32 = 0x6B
	PlayS2CSetObjective             int32 = 0x6C
	PlayS2CSetPassengers            int32 = 0x6D
	PlayS2CSetPlayerInventory       int32 = 0x6E
	PlayS2CSetPlayerTeam            int32 = 0x6F
	PlayS2CSetScore                 int32 = 0x70
	PlayS2CSetSimulationDistance    int32 = 0x71
	PlayS2CSetSubtitleText          int32 = 0x72
	PlayS2CSetTime                  int32 = 0x73
	PlayS2CSetTitleText             int32 = 0x74
	PlayS2CSetTitlesAnimation       int32 = 0x75
	PlayS2CSoundEntity              int32 = 0x76
	PlayS2CSound                    int32 = 0x77
	PlayS2CStartConfiguration       int32 = 0x78
	PlayS2CStopSound                int32 = 0x79
	PlayS2CStoreCookie              int32 = 0x7A
	PlayS2CSwingAnimation           int32 = 0x7B
	PlayS2CSystemChat               int32 = 0x7C
	PlayS2CTabList                  int32 = 0x7D
	PlayS2CTagQuery                 int32 = 0x7E
	PlayS2CTakeItemEntity           int32 = 0x7F
	PlayS2CTeleportEntity           int32 = 0x80
	PlayS2CTestInstanceBlockStatus  int32 = 0x81
	PlayS2CTickingState             int32 = 0x82
	PlayS2CTickingStep              int32 = 0x83
	PlayS2CTransfer                 int32 = 0x84
	PlayS2CUpdateAdvancements       int32 = 0x85
	PlayS2CUpdateAttributes         int32 = 0x86
	PlayS2CUpdateMobEffect          int32 = 0x87
	PlayS2CUpdateRecipes            int32 = 0x88
	PlayS2CUpdateTags               int32 = 0x89
	PlayS2CProjectilePower          int32 = 0x8A
	PlayS2CCustomReportDetails      int32 = 0x8B
	PlayS2CServerLinks              int32 = 0x8C
	PlayS2CWaypoint                 int32 = 0x8D
	PlayS2CClearDialog              int32 = 0x8E
	PlayS2CShowDialog               int32 = 0x8F
)

// Play Serverbound (C2S) packet IDs (0x00..0x44).
const (
	PlayC2SAcceptTeleportation       int32 = 0x00
	PlayC2SAttack                    int32 = 0x01
	PlayC2SBlockEntityTagQuery       int32 = 0x02
	PlayC2SBundleItemSelected        int32 = 0x03
	PlayC2SChangeDifficulty          int32 = 0x04
	PlayC2SChangeGameMode            int32 = 0x05
	PlayC2SChatAck                   int32 = 0x06
	PlayC2SChatCommand               int32 = 0x07
	PlayC2SChatCommandSigned         int32 = 0x08
	PlayC2SChat                      int32 = 0x09
	PlayC2SChatSessionUpdate         int32 = 0x0A
	PlayC2SChunkBatchReceived        int32 = 0x0B
	PlayC2SClientCommand             int32 = 0x0C
	PlayC2SClientTickEnd             int32 = 0x0D
	PlayC2SClientInformation         int32 = 0x0E
	PlayC2SCommandSuggestion         int32 = 0x0F
	PlayC2SConfigurationAcknowledged int32 = 0x10
	PlayC2SContainerButtonClick      int32 = 0x11
	PlayC2SContainerClick            int32 = 0x12
	PlayC2SContainerClose            int32 = 0x13
	PlayC2SContainerSlotStateChanged int32 = 0x14
	PlayC2SCookieResponse            int32 = 0x15
	PlayC2SCustomPayload             int32 = 0x16
	PlayC2SDebugSubscriptionRequest  int32 = 0x17
	PlayC2SEditBook                  int32 = 0x18
	PlayC2SEntityTagQuery            int32 = 0x19
	PlayC2SInteract                  int32 = 0x1A
	PlayC2SJigsawGenerate            int32 = 0x1B
	PlayC2SKeepAlive                 int32 = 0x1C
	PlayC2SLockDifficulty            int32 = 0x1D
	PlayC2SMovePlayerPos             int32 = 0x1E
	PlayC2SMovePlayerPosRot          int32 = 0x1F
	PlayC2SMovePlayerRot             int32 = 0x20
	PlayC2SMovePlayerStatusOnly      int32 = 0x21
	PlayC2SMoveVehicle               int32 = 0x22
	PlayC2SPaddleBoat                int32 = 0x23
	PlayC2SPickItemFromBlock         int32 = 0x24
	PlayC2SPickItemFromEntity        int32 = 0x25
	PlayC2SPingRequest               int32 = 0x26
	PlayC2SPlaceRecipe               int32 = 0x27
	PlayC2SPlayerAbilities           int32 = 0x28
	PlayC2SPlayerAction              int32 = 0x29
	PlayC2SPlayerCommand             int32 = 0x2A
	PlayC2SPlayerInput               int32 = 0x2B
	PlayC2SPlayerLoaded              int32 = 0x2C
	PlayC2SPong                      int32 = 0x2D
	PlayC2SPunch                     int32 = 0x2E
	PlayC2SRecipeBookChangeSettings  int32 = 0x2F
	PlayC2SRecipeBookSeenRecipe      int32 = 0x30
	PlayC2SRenameItem                int32 = 0x31
	PlayC2SResourcePack              int32 = 0x32
	PlayC2SSeenAdvancements          int32 = 0x33
	PlayC2SSelectTrade               int32 = 0x34
	PlayC2SSetBeacon                 int32 = 0x35
	PlayC2SSetCarriedItem            int32 = 0x36
	PlayC2SSetCommandBlock           int32 = 0x37
	PlayC2SSetCommandMinecart        int32 = 0x38
	PlayC2SSetCreativeModeSlot       int32 = 0x39
	PlayC2SSetGameRule               int32 = 0x3A
	PlayC2SSetJigsawBlock            int32 = 0x3B
	PlayC2SSetStructureBlock         int32 = 0x3C
	PlayC2SSetTestBlock              int32 = 0x3D
	PlayC2SSignUpdate                int32 = 0x3E
	PlayC2SSpectatorAction           int32 = 0x3F
	PlayC2STeleportToEntity          int32 = 0x40
	PlayC2STestInstanceBlockAction   int32 = 0x41
	PlayC2SUseItemOn                 int32 = 0x42
	PlayC2SUseItem                   int32 = 0x43
	PlayC2SCustomClickAction         int32 = 0x44
)

// Game types (GameType.STREAM_CODEC).
const (
	GameTypeSurvival  int32 = 0
	GameTypeCreative  int32 = 1
	GameTypeAdventure int32 = 2
	GameTypeSpectator int32 = 3
)

// Interaction hands and humanoid arms.
const (
	HandMain int32 = 0
	HandOff  int32 = 1

	ArmLeft  int32 = 0
	ArmRight int32 = 1
)

// EquipmentSlot ordinals.
const (
	EquipmentMainHand uint8 = 0
	EquipmentOffHand  uint8 = 1
	EquipmentFeet     uint8 = 2
	EquipmentLegs     uint8 = 3
	EquipmentChest    uint8 = 4
	EquipmentHead     uint8 = 5
	EquipmentBody     uint8 = 6
	EquipmentSaddle   uint8 = 7
)

// Relative position/rotation flags for PlayS2CPlayerPosition / PlayS2CTeleportEntity.
const (
	RelativeX           int32 = 1 << 0
	RelativeY           int32 = 1 << 1
	RelativeZ           int32 = 1 << 2
	RelativeYRot        int32 = 1 << 3
	RelativeXRot        int32 = 1 << 4
	RelativeDeltaX      int32 = 1 << 5
	RelativeDeltaY      int32 = 1 << 6
	RelativeDeltaZ      int32 = 1 << 7
	RelativeRotateDelta int32 = 1 << 8
)

// PlayerInfoUpdate action bitmask flags.
const (
	PlayerInfoAddPlayer         uint8 = 1 << 0
	PlayerInfoInitializeChat    uint8 = 1 << 1
	PlayerInfoUpdateGameMode    uint8 = 1 << 2
	PlayerInfoUpdateListed      uint8 = 1 << 3
	PlayerInfoUpdateLatency     uint8 = 1 << 4
	PlayerInfoUpdateDisplayName uint8 = 1 << 5
	PlayerInfoUpdateListOrder   uint8 = 1 << 6
	PlayerInfoUpdateHat         uint8 = 1 << 7
)

// Heightmap type IDs sent to clients.
const (
	HeightmapWorldSurface           int32 = 1
	HeightmapMotionBlocking         int32 = 4
	HeightmapMotionBlockingNoLeaves int32 = 5
)

// GameEvent IDs (ClientboundGameEventPacket).
const (
	GameEventNoRespawnBlock      uint8 = 0
	GameEventStartRaining        uint8 = 1
	GameEventStopRaining         uint8 = 2
	GameEventChangeGameMode      uint8 = 3
	GameEventWinGame             uint8 = 4
	GameEventDemoEvent           uint8 = 5
	GameEventPlayArrowHitSound   uint8 = 6
	GameEventRainLevelChange     uint8 = 7
	GameEventThunderLevelChange  uint8 = 8
	GameEventPufferFishSting     uint8 = 9
	GameEventGuardianElderEffect uint8 = 10
	GameEventImmediateRespawn    uint8 = 11
	GameEventLimitedCrafting     uint8 = 12
	GameEventLevelChunksStart    uint8 = 13
)

// SoundSource ordinals.
const (
	SoundSourceMaster  int32 = 0
	SoundSourceMusic   int32 = 1
	SoundSourceRecords int32 = 2
	SoundSourceWeather int32 = 3
	SoundSourceBlocks  int32 = 4
	SoundSourceHostile int32 = 5
	SoundSourceNeutral int32 = 6
	SoundSourcePlayers int32 = 7
	SoundSourceAmbient int32 = 8
	SoundSourceVoice   int32 = 9
	SoundSourceUI      int32 = 10
)

// Entity poses (Pose enum 0..17).
const (
	PoseStanding    int32 = 0
	PoseFallFlying  int32 = 1
	PoseSleeping    int32 = 2
	PoseSwimming    int32 = 3
	PoseSpinAttack  int32 = 4
	PoseCrouching   int32 = 5
	PoseLongJumping int32 = 6
	PoseDying       int32 = 7
	PoseCroaking    int32 = 8
	PoseUsingTongue int32 = 9
	PoseSitting     int32 = 10
	PoseRoaring     int32 = 11
	PoseSniffing    int32 = 12
	PoseEmerging    int32 = 13
	PoseDigging     int32 = 14
	PoseSliding     int32 = 15
	PoseShooting    int32 = 16
	PoseInhaling    int32 = 17
)

// EntityDataSerializers IDs (0..43).
const (
	SerByte                    int32 = 0
	SerInt                     int32 = 1
	SerLong                    int32 = 2
	SerFloat                   int32 = 3
	SerString                  int32 = 4
	SerComponent               int32 = 5
	SerOptionalComponent       int32 = 6
	SerItemStack               int32 = 7
	SerBoolean                 int32 = 8
	SerRotations               int32 = 9
	SerBlockPos                int32 = 10
	SerOptionalBlockPos        int32 = 11
	SerDirection               int32 = 12
	SerOptionalLivingEntityRef int32 = 13
	SerBlockState              int32 = 14
	SerOptionalBlockState      int32 = 15
	SerParticle                int32 = 16
	SerParticles               int32 = 17
	SerVillagerData            int32 = 18
	SerOptionalUnsignedInt     int32 = 19
	SerPose                    int32 = 20
	SerCatVariant              int32 = 21
	SerCatSoundVariant         int32 = 22
	SerCowVariant              int32 = 23
	SerCowSoundVariant         int32 = 24
	SerWolfVariant             int32 = 25
	SerWolfSoundVariant        int32 = 26
	SerFrogVariant             int32 = 27
	SerPigVariant              int32 = 28
	SerPigSoundVariant         int32 = 29
	SerChickenVariant          int32 = 30
	SerChickenSoundVariant     int32 = 31
	SerZombieNautilusVariant   int32 = 32
	SerOptionalGlobalPos       int32 = 33
	SerPaintingVariant         int32 = 34
	SerSnifferState            int32 = 35
	SerArmadilloState          int32 = 36
	SerCopperGolemState        int32 = 37
	SerWeatheringCopperState   int32 = 38
	SerVector3                 int32 = 39
	SerQuaternion              int32 = 40
	SerResolvableProfile       int32 = 41
	SerHumanoidArm             int32 = 42
	SerDyeColor                int32 = 43
)

// Key DataComponentType registry IDs in 26.3.
const (
	ComponentMaxDamage           int32 = 2
	ComponentDamage              int32 = 3
	ComponentUnbreakable         int32 = 4
	ComponentCustomName          int32 = 6
	ComponentItemName            int32 = 9
	ComponentLore                int32 = 11
	ComponentEnchantments        int32 = 13
	ComponentTooltipDisplay      int32 = 18
	ComponentStoredEnchantments  int32 = 45
	ComponentDyedColor           int32 = 47
	ComponentMapID               int32 = 48
	ComponentChargedProjectiles  int32 = 51
	ComponentBundleContents      int32 = 52
	ComponentPotionContents      int32 = 53
	ComponentWritableBookContent int32 = 56
	ComponentWrittenBookContent  int32 = 57
)

// SlotDisplay registry IDs (minecraft:slot_display, identical in 26.1–26.4.1).
const (
	SlotDisplayEmpty             int32 = 0
	SlotDisplayAnyFuel           int32 = 1
	SlotDisplayWithAnyPotion     int32 = 2
	SlotDisplayOnlyWithComponent int32 = 3
	SlotDisplayItem              int32 = 4
	SlotDisplayItemStack         int32 = 5
	SlotDisplayTag               int32 = 6
	SlotDisplayDyed              int32 = 7
	SlotDisplaySmithingTrim      int32 = 8
	SlotDisplayWithRemainder     int32 = 9
	SlotDisplayComposite         int32 = 10
)

// PlayerAction C2S 0x29 actions.
const (
	ActionStartDestroyBlock   int32 = 0
	ActionChangeDestroyDir    int32 = 1
	ActionAbortDestroyBlock   int32 = 2
	ActionStopDestroyBlock    int32 = 3
	ActionDropAllItems        int32 = 4
	ActionDropItem            int32 = 5
	ActionReleaseUseItem      int32 = 6
	ActionSwapItemWithOffhand int32 = 7
	ActionStab                int32 = 8
)

// PlayerCommand C2S 0x2A actions.
const (
	CmdStopSleeping    int32 = 0
	CmdStartSprinting  int32 = 1
	CmdStopSprinting   int32 = 2
	CmdStartRidingJump int32 = 3
	CmdStopRidingJump  int32 = 4
	CmdOpenInventory   int32 = 5
	CmdStartFallFlying int32 = 6
)

// ClientCommand C2S 0x0C actions.
const (
	ClientCmdPerformRespawn      int32 = 0
	ClientCmdRequestStats        int32 = 1
	ClientCmdRequestGameRuleVals int32 = 2
)

// ContainerInput C2S 0x12 click modes.
const (
	ContainerInputPickup     int32 = 0
	ContainerInputQuickMove  int32 = 1
	ContainerInputSwap       int32 = 2
	ContainerInputClone      int32 = 3
	ContainerInputThrow      int32 = 4
	ContainerInputQuickCraft int32 = 5
	ContainerInputPickupAll  int32 = 6
)

// SignTextSlot values (S2C 0x3D, C2S 0x3E).
const (
	SignSlotBack  int32 = 0
	SignSlotFront int32 = 1
)
