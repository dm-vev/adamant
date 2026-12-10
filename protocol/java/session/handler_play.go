package session

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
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
	v777.PlayC2SSetCarriedItem: decodePlay(func() *v777.PlayC2SSetCarriedItemPacket { return new(v777.PlayC2SSetCarriedItemPacket) },
		(*Session).handleSetCarriedItem),
	v777.PlayC2SContainerClick: decodePlay(func() *v777.PlayC2SContainerClickPacket { return new(v777.PlayC2SContainerClickPacket) },
		(*Session).handleContainerClick),
	v777.PlayC2SContainerClose: decodePlay(func() *v777.PlayC2SContainerClosePacket { return new(v777.PlayC2SContainerClosePacket) },
		(*Session).handleContainerClose),
	v777.PlayC2SContainerButtonClick: decodePlay(func() *v777.PlayC2SContainerButtonClickPacket { return new(v777.PlayC2SContainerButtonClickPacket) },
		(*Session).handleContainerButtonClick),
	v777.PlayC2SContainerSlotStateChanged: decodePlay(func() *v777.PlayC2SContainerSlotStateChangedPacket { return new(v777.PlayC2SContainerSlotStateChangedPacket) },
		(*Session).handleContainerSlotStateChanged),
	v777.PlayC2SSetCreativeModeSlot: decodePlay(func() *v777.PlayC2SSetCreativeModeSlotPacket { return new(v777.PlayC2SSetCreativeModeSlotPacket) },
		(*Session).handleSetCreativeModeSlot),
	v777.PlayC2SSelectTrade: decodePlay(func() *v777.PlayC2SSelectTradePacket { return new(v777.PlayC2SSelectTradePacket) },
		(*Session).handleSelectTrade),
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
	handler, ok := playHandlers[id]
	if !ok {
		return nil
	}
	return handler(s, java.NewReader(body), tx, c)
}

func (s *Session) tickGameplay(tx *world.Tx, c Controllable) error {
	if s.commandsDirty.CompareAndSwap(true, false) {
		s.sendCommands(tx, c)
	}
	if s.breaking && c != nil {
		c.ContinueBreaking(s.breakingFace)
	}
	return nil
}

func (s *Session) handleClientInformation(pk *v777.PlayC2SClientInformationPacket, _ *world.Tx, c Controllable) error {
	if tag, err := language.Parse(pk.Language); err == nil && tag != language.Und {
		s.locale = tag
	}
	if pk.ViewDistance > 0 {
		vd := int32(pk.ViewDistance)
		if s.maxChunkRadius > 0 && vd > s.maxChunkRadius {
			vd = s.maxChunkRadius
		}
		s.viewDistance.Store(vd)
		s.chunkRadius.Store(vd)
	}
	s.mainHand.Store(pk.MainHand)
	s.skinParts.Store(uint32(pk.ModelCustomisation))
	if c != nil {
		s.ViewEntityState(c)
	}
	return nil
}
