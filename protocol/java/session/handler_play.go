package session

import (
	"fmt"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"golang.org/x/text/language"
)

type rawPacketHandler func(s *Session, r *java.Reader, tx *world.Tx, c Controllable) error

func decodePlay[P v777.Packet](newFn func() P, fn func(*Session, P, *world.Tx, Controllable) error) rawPacketHandler {
	return func(s *Session, r *java.Reader, tx *world.Tx, c Controllable) error {
		pk := newFn()
		pk.Decode(r)
		if r.Err() != nil {
			return fmt.Errorf("decode packet 0x%02X: %w", pk.ID(), r.Err())
		}
		return fn(s, pk, tx, c)
	}
}

var playHandlers = map[int32]rawPacketHandler{
	v777.PlayC2SKeepAlive: decodePlay(func() *v777.PlayC2SKeepAlivePacket { return new(v777.PlayC2SKeepAlivePacket) },
		func(s *Session, pk *v777.PlayC2SKeepAlivePacket, _ *world.Tx, _ Controllable) error {
			s.handleKeepAlive(pk.KeepAliveID)
			return nil
		}),
	v777.PlayC2SChunkBatchReceived: decodePlay(func() *v777.PlayC2SChunkBatchReceivedPacket { return new(v777.PlayC2SChunkBatchReceivedPacket) },
		func(s *Session, pk *v777.PlayC2SChunkBatchReceivedPacket, _ *world.Tx, _ Controllable) error {
			s.handleChunkBatchReceived(pk.DesiredChunksPerTick)
			return nil
		}),
	v777.PlayC2SPingRequest: decodePlay(func() *v777.PlayC2SPingRequestPacket { return new(v777.PlayC2SPingRequestPacket) },
		func(s *Session, pk *v777.PlayC2SPingRequestPacket, _ *world.Tx, _ Controllable) error {
			if !s.pingLimit.allow(time.Now(), 10, 20) {
				return nil
			}
			s.writePacket(&v777.PlayS2CPongResponsePacket{Time: pk.Time})
			return nil
		}),
	v777.PlayC2SClientInformation: decodePlay(func() *v777.PlayC2SClientInformationPacket { return new(v777.PlayC2SClientInformationPacket) },
		(*Session).handleClientInformation),

	// Movement & state.
	v777.PlayC2SAcceptTeleportation: decodePlay(func() *v777.PlayC2SAcceptTeleportationPacket { return new(v777.PlayC2SAcceptTeleportationPacket) },
		(*Session).handleAcceptTeleportation),
	v777.PlayC2SMovePlayerPos: decodePlay(func() *v777.PlayC2SMovePlayerPosPacket { return new(v777.PlayC2SMovePlayerPosPacket) },
		(*Session).handleMovePlayerPos),
	v777.PlayC2SMovePlayerPosRot: decodePlay(func() *v777.PlayC2SMovePlayerPosRotPacket { return new(v777.PlayC2SMovePlayerPosRotPacket) },
		(*Session).handleMovePlayerPosRot),
	v777.PlayC2SMovePlayerRot: decodePlay(func() *v777.PlayC2SMovePlayerRotPacket { return new(v777.PlayC2SMovePlayerRotPacket) },
		(*Session).handleMovePlayerRot),
	v777.PlayC2SMovePlayerStatusOnly: decodePlay(func() *v777.PlayC2SMovePlayerStatusOnlyPacket { return new(v777.PlayC2SMovePlayerStatusOnlyPacket) },
		(*Session).handleMovePlayerStatusOnly),
	v777.PlayC2SMoveVehicle: decodePlay(func() *v777.PlayC2SMoveVehiclePacket { return new(v777.PlayC2SMoveVehiclePacket) },
		(*Session).handleMoveVehicle),
	v777.PlayC2SPaddleBoat: decodePlay(func() *v777.PlayC2SPaddleBoatPacket { return new(v777.PlayC2SPaddleBoatPacket) },
		(*Session).handlePaddleBoat),
	v777.PlayC2SPlayerInput: decodePlay(func() *v777.PlayC2SPlayerInputPacket { return new(v777.PlayC2SPlayerInputPacket) },
		(*Session).handlePlayerInput),
	v777.PlayC2SPlayerCommand: decodePlay(func() *v777.PlayC2SPlayerCommandPacket { return new(v777.PlayC2SPlayerCommandPacket) },
		(*Session).handlePlayerCommand),
	v777.PlayC2SPlayerAbilities: decodePlay(func() *v777.PlayC2SPlayerAbilitiesPacket { return new(v777.PlayC2SPlayerAbilitiesPacket) },
		(*Session).handlePlayerAbilities),
	v777.PlayC2SClientCommand: decodePlay(func() *v777.PlayC2SClientCommandPacket { return new(v777.PlayC2SClientCommandPacket) },
		(*Session).handleClientCommand),
	v777.PlayC2SChangeGameMode: decodePlay(func() *v777.PlayC2SChangeGameModePacket { return new(v777.PlayC2SChangeGameModePacket) },
		(*Session).handleChangeGameMode),
	v777.PlayC2SPlayerLoaded: decodePlay(func() *v777.PlayC2SPlayerLoadedPacket { return new(v777.PlayC2SPlayerLoadedPacket) },
		(*Session).handlePlayerLoaded),

	// World & entity actions.
	v777.PlayC2SPlayerAction: decodePlay(func() *v777.PlayC2SPlayerActionPacket { return new(v777.PlayC2SPlayerActionPacket) },
		(*Session).handlePlayerAction),
	v777.PlayC2SUseItemOn: decodePlay(func() *v777.PlayC2SUseItemOnPacket { return new(v777.PlayC2SUseItemOnPacket) },
		(*Session).handleUseItemOn),
	v777.PlayC2SUseItem: decodePlay(func() *v777.PlayC2SUseItemPacket { return new(v777.PlayC2SUseItemPacket) },
		(*Session).handleUseItem),
	v777.PlayC2SPunch: decodePlay(func() *v777.PlayC2SPunchPacket { return new(v777.PlayC2SPunchPacket) },
		(*Session).handlePunch),
	v777.PlayC2SAttack: decodePlay(func() *v777.PlayC2SAttackPacket { return new(v777.PlayC2SAttackPacket) },
		(*Session).handleAttack),
	v777.PlayC2SInteract: decodePlay(func() *v777.PlayC2SInteractPacket { return new(v777.PlayC2SInteractPacket) },
		(*Session).handleInteract),
	v777.PlayC2SPickItemFromBlock: decodePlay(func() *v777.PlayC2SPickItemFromBlockPacket { return new(v777.PlayC2SPickItemFromBlockPacket) },
		(*Session).handlePickItemFromBlock),
	v777.PlayC2SPickItemFromEntity: decodePlay(func() *v777.PlayC2SPickItemFromEntityPacket { return new(v777.PlayC2SPickItemFromEntityPacket) },
		(*Session).handlePickItemFromEntity),
	v777.PlayC2SSignUpdate: decodePlay(func() *v777.PlayC2SSignUpdatePacket { return new(v777.PlayC2SSignUpdatePacket) },
		(*Session).handleSignUpdate),
	v777.PlayC2SEditBook: decodePlay(func() *v777.PlayC2SEditBookPacket { return new(v777.PlayC2SEditBookPacket) },
		(*Session).handleEditBook),

	// Inventory & menus.
	v777.PlayC2SBundleItemSelected: decodePlay(func() *v777.PlayC2SBundleItemSelectedPacket { return new(v777.PlayC2SBundleItemSelectedPacket) },
		(*Session).handleBundleItemSelected),
	v777.PlayC2SSetCarriedItem: decodePlay(func() *v777.PlayC2SSetCarriedItemPacket { return new(v777.PlayC2SSetCarriedItemPacket) },
		(*Session).handleSetCarriedItem),
	v777.PlayC2SContainerClick: decodePlay(func() *v777.PlayC2SContainerClickPacket { return new(v777.PlayC2SContainerClickPacket) },
		(*Session).handleContainerClick),
	v777.PlayC2SContainerClose: decodePlay(func() *v777.PlayC2SContainerClosePacket { return new(v777.PlayC2SContainerClosePacket) },
		(*Session).handleContainerClose),
	v777.PlayC2SContainerButtonClick: decodePlay(func() *v777.PlayC2SContainerButtonClickPacket { return new(v777.PlayC2SContainerButtonClickPacket) },
		(*Session).handleContainerButtonClick),
	v777.PlayC2SContainerSlotStateChanged: decodePlay(func() *v777.PlayC2SContainerSlotStateChangedPacket {
		return new(v777.PlayC2SContainerSlotStateChangedPacket)
	},
		(*Session).handleContainerSlotStateChanged),
	v777.PlayC2SSetCreativeModeSlot: decodePlay(func() *v777.PlayC2SSetCreativeModeSlotPacket { return new(v777.PlayC2SSetCreativeModeSlotPacket) },
		(*Session).handleSetCreativeModeSlot),
	v777.PlayC2SSelectTrade: decodePlay(func() *v777.PlayC2SSelectTradePacket { return new(v777.PlayC2SSelectTradePacket) },
		(*Session).handleSelectTrade),
	v777.PlayC2SPlaceRecipe: decodePlay(func() *v777.PlayC2SPlaceRecipePacket { return new(v777.PlayC2SPlaceRecipePacket) },
		(*Session).handlePlaceRecipe),
	v777.PlayC2SRecipeBookChangeSettings: decodePlay(func() *v777.PlayC2SRecipeBookChangeSettingsPacket {
		return new(v777.PlayC2SRecipeBookChangeSettingsPacket)
	},
		func(*Session, *v777.PlayC2SRecipeBookChangeSettingsPacket, *world.Tx, Controllable) error { return nil }),
	v777.PlayC2SRecipeBookSeenRecipe: decodePlay(func() *v777.PlayC2SRecipeBookSeenRecipePacket { return new(v777.PlayC2SRecipeBookSeenRecipePacket) },
		func(*Session, *v777.PlayC2SRecipeBookSeenRecipePacket, *world.Tx, Controllable) error { return nil }),
	v777.PlayC2SRenameItem: decodePlay(func() *v777.PlayC2SRenameItemPacket { return new(v777.PlayC2SRenameItemPacket) },
		(*Session).handleRenameItem),
	v777.PlayC2SSetBeacon: decodePlay(func() *v777.PlayC2SSetBeaconPacket { return new(v777.PlayC2SSetBeaconPacket) },
		(*Session).handleSetBeacon),

	// Chat & commands.
	v777.PlayC2SChat: decodePlay(func() *v777.PlayC2SChatPacket { return new(v777.PlayC2SChatPacket) },
		(*Session).handleChat),
	v777.PlayC2SChatCommand: decodePlay(func() *v777.PlayC2SChatCommandPacket { return new(v777.PlayC2SChatCommandPacket) },
		(*Session).handleChatCommand),
	v777.PlayC2SChatCommandSigned: decodePlay(func() *v777.PlayC2SChatCommandSignedPacket { return new(v777.PlayC2SChatCommandSignedPacket) },
		(*Session).handleChatCommandSigned),
	v777.PlayC2SCommandSuggestion: decodePlay(func() *v777.PlayC2SCommandSuggestionPacket { return new(v777.PlayC2SCommandSuggestionPacket) },
		func(s *Session, pk *v777.PlayC2SCommandSuggestionPacket, tx *world.Tx, c Controllable) error {
			s.handleCommandSuggestion(pk, tx, c)
			return nil
		}),
}

func (s *Session) handleRawPacket(id int32, body []byte, tx *world.Tx, c Controllable) error {
	wc := s.codec()
	canonicalID := wc.CanonicalC2SID(codec.StatePlay, id)
	if canonicalID == v777.PlayC2SCustomClickAction {
		return nil
	}
	if canonicalID == v777.PlayC2SSetCreativeModeSlot && (c == nil || c.Dead() || !c.GameMode().CreativeInventory()) {
		return nil
	}
	pk, err := wc.DecodePacket(codec.StatePlay, id, body)
	if err != nil {
		return err
	}
	if pk != nil {
		return s.dispatchPlayPacket(pk, tx, c)
	}
	// Fallback when wire codec has not populated DecodePacket (v777 baseline).
	if wc == nil || wc.Number == 777 {
		handler, ok := playHandlers[id]
		if !ok {
			return nil
		}
		return handler(s, java.NewReader(body), tx, c)
	}
	return nil
}

func (s *Session) dispatchPlayPacket(pk v777.Packet, tx *world.Tx, c Controllable) error {
	switch p := pk.(type) {
	case *v777.PlayC2SKeepAlivePacket:
		s.handleKeepAlive(p.KeepAliveID)
		return nil
	case *v777.PlayC2SChunkBatchReceivedPacket:
		s.handleChunkBatchReceived(p.DesiredChunksPerTick)
		return nil
	case *v777.PlayC2SPingRequestPacket:
		if !s.pingLimit.allow(time.Now(), 10, 20) {
			return nil
		}
		s.writePacket(&v777.PlayS2CPongResponsePacket{Time: p.Time})
		return nil
	case *v777.PlayC2SClientInformationPacket:
		return s.handleClientInformation(p, tx, c)
	case *v777.PlayC2SAcceptTeleportationPacket:
		return s.handleAcceptTeleportation(p, tx, c)
	case *v777.PlayC2SMovePlayerPosPacket:
		return s.handleMovePlayerPos(p, tx, c)
	case *v777.PlayC2SMovePlayerPosRotPacket:
		return s.handleMovePlayerPosRot(p, tx, c)
	case *v777.PlayC2SMovePlayerRotPacket:
		return s.handleMovePlayerRot(p, tx, c)
	case *v777.PlayC2SMovePlayerStatusOnlyPacket:
		return s.handleMovePlayerStatusOnly(p, tx, c)
	case *v777.PlayC2SMoveVehiclePacket:
		return s.handleMoveVehicle(p, tx, c)
	case *v777.PlayC2SPaddleBoatPacket:
		return s.handlePaddleBoat(p, tx, c)
	case *v777.PlayC2SPlayerInputPacket:
		return s.handlePlayerInput(p, tx, c)
	case *v777.PlayC2SPlayerCommandPacket:
		return s.handlePlayerCommand(p, tx, c)
	case *v777.PlayC2SPlayerAbilitiesPacket:
		return s.handlePlayerAbilities(p, tx, c)
	case *v777.PlayC2SClientCommandPacket:
		return s.handleClientCommand(p, tx, c)
	case *v777.PlayC2SChangeGameModePacket:
		return s.handleChangeGameMode(p, tx, c)
	case *v777.PlayC2SPlayerLoadedPacket:
		return s.handlePlayerLoaded(p, tx, c)
	default:
		return s.dispatchPlayWorldAndMenuPacket(pk, tx, c)
	}
}

func (s *Session) dispatchPlayWorldAndMenuPacket(pk v777.Packet, tx *world.Tx, c Controllable) error {
	switch p := pk.(type) {
	case *v777.PlayC2SPlayerActionPacket:
		return s.handlePlayerAction(p, tx, c)
	case *v777.PlayC2SUseItemOnPacket:
		return s.handleUseItemOn(p, tx, c)
	case *v777.PlayC2SUseItemPacket:
		return s.handleUseItem(p, tx, c)
	case *v777.PlayC2SPunchPacket:
		return s.handlePunch(p, tx, c)
	case *v777.PlayC2SAttackPacket:
		return s.handleAttack(p, tx, c)
	case *v777.PlayC2SInteractPacket:
		return s.handleInteract(p, tx, c)
	case *v777.PlayC2SPickItemFromBlockPacket:
		return s.handlePickItemFromBlock(p, tx, c)
	case *v777.PlayC2SPickItemFromEntityPacket:
		return s.handlePickItemFromEntity(p, tx, c)
	case *v777.PlayC2SSignUpdatePacket:
		return s.handleSignUpdate(p, tx, c)
	case *v777.PlayC2SEditBookPacket:
		return s.handleEditBook(p, tx, c)
	case *v777.PlayC2SBundleItemSelectedPacket:
		return s.handleBundleItemSelected(p, tx, c)
	case *v777.PlayC2SSetCarriedItemPacket:
		return s.handleSetCarriedItem(p, tx, c)
	case *v777.PlayC2SContainerClickPacket:
		return s.handleContainerClick(p, tx, c)
	case *v777.PlayC2SContainerClosePacket:
		return s.handleContainerClose(p, tx, c)
	case *v777.PlayC2SContainerButtonClickPacket:
		return s.handleContainerButtonClick(p, tx, c)
	case *v777.PlayC2SContainerSlotStateChangedPacket:
		return s.handleContainerSlotStateChanged(p, tx, c)
	case *v777.PlayC2SSetCreativeModeSlotPacket:
		return s.handleSetCreativeModeSlot(p, tx, c)
	case *v777.PlayC2SSelectTradePacket:
		return s.handleSelectTrade(p, tx, c)
	case *v777.PlayC2SPlaceRecipePacket:
		return s.handlePlaceRecipe(p, tx, c)
	case *v777.PlayC2SRecipeBookChangeSettingsPacket, *v777.PlayC2SRecipeBookSeenRecipePacket:
		return nil
	case *v777.PlayC2SRenameItemPacket:
		return s.handleRenameItem(p, tx, c)
	case *v777.PlayC2SSetBeaconPacket:
		return s.handleSetBeacon(p, tx, c)
	case *v777.PlayC2SChatPacket:
		return s.handleChat(p, tx, c)
	case *v777.PlayC2SChatCommandPacket:
		return s.handleChatCommand(p, tx, c)
	case *v777.PlayC2SChatCommandSignedPacket:
		return s.handleChatCommandSigned(p, tx, c)
	case *v777.PlayC2SCommandSuggestionPacket:
		s.handleCommandSuggestion(p, tx, c)
		return nil
	default:
		return nil
	}
}

func (s *Session) tickGameplay(tx *world.Tx, c Controllable) error {
	if c != nil {
		s.cachedGameMode.Store(GameTypeFromMode(c.GameMode()))
		s.updateSwimmingState(tx, c)
	}
	if s.commandsDirty.CompareAndSwap(true, false) {
		s.sendCommands(tx, c)
	}
	return nil
}

func (s *Session) updateSwimmingState(tx *world.Tx, c Controllable) {
	if c == nil {
		return
	}
	if !c.Sprinting() {
		if c.Swimming() {
			c.StopSwimming()
		}
		return
	}
	if c.Flying() || c.Gliding() || isRidingEntity(c) {
		if c.Swimming() {
			c.StopSwimming()
		}
		return
	}
	if isSubmergedInWater(tx, c) && !c.Swimming() {
		c.StartSwimming()
	}
}

func isRidingEntity(c Controllable) bool {
	r, ok := c.(interface{ Riding() *world.EntityHandle })
	return ok && r.Riding() != nil
}

func isSubmergedInWater(tx *world.Tx, c Controllable) bool {
	if tx == nil || c == nil {
		return false
	}
	reg := tx.World().BlockRegistry()
	feetPos := cube.PosFromVec3(c.Position())
	if rid, ok := tx.LiquidRID(feetPos); !ok {
		return false
	} else if kind, _, _ := reg.LiquidInfo(rid); kind != 1 {
		return false
	}
	eyePos := cube.PosFromVec3(entity.EyePosition(c))
	if rid, ok := tx.LiquidRID(eyePos); !ok {
		return false
	} else if kind, _, _ := reg.LiquidInfo(rid); kind != 1 {
		return false
	}
	return true
}

func (s *Session) handleClientInformation(pk *v777.PlayC2SClientInformationPacket, tx *world.Tx, c Controllable) error {
	if !s.clientInfoLimit.allow(time.Now(), 4, 8) {
		return nil
	}
	if tag, err := language.Parse(pk.Language); err == nil && tag != language.Und {
		s.locale = tag
	}
	if pk.ViewDistance > 0 {
		vd := max(2, int32(pk.ViewDistance))
		if s.maxChunkRadius > 0 && vd > s.maxChunkRadius {
			vd = s.maxChunkRadius
		}
		s.viewDistance.Store(vd)
		if prev := s.chunkRadius.Swap(vd); vd != prev {
			if tx != nil && s.chunkLoader != nil {
				s.chunkLoader.ChangeRadius(tx, int(vd))
			}
			s.chunksEvictDirty.Store(true)
			s.writePacket(&v777.PlayS2CSetChunkCacheRadiusPacket{Radius: vd})
		}
	}
	if pk.MainHand == 0 || pk.MainHand == 1 {
		s.mainHand.Store(pk.MainHand)
	}
	s.skinParts.Store(uint32(pk.ModelCustomisation))
	s.skinPartsSet.Store(true)
	if c != nil {
		s.ViewEntityState(c)
	}
	return nil
}
