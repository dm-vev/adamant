package codec

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

var loginC2SFactories = map[int32]func() v777.Packet{
	v777.LoginC2SHello:        func() v777.Packet { return &v777.LoginHelloC2SPacket{} },
	v777.LoginC2SKey:          func() v777.Packet { return &v777.LoginKeyPacket{} },
	v777.LoginC2SCustomAnswer: func() v777.Packet { return &v777.LoginCustomQueryAnswerPacket{} },
	v777.LoginC2SAcknowledged: func() v777.Packet { return &v777.LoginAcknowledgedPacket{} },
	v777.LoginC2SCookieResp:   func() v777.Packet { return &v777.LoginCookieResponsePacket{} },
}

var configC2SFactories = map[int32]func() v777.Packet{
	v777.ConfigC2SClientInformation:   func() v777.Packet { return &v777.ConfigClientInformationPacket{} },
	v777.ConfigC2SCookieResponse:      func() v777.Packet { return &v777.ConfigCookieResponsePacket{} },
	v777.ConfigC2SCustomPayload:       func() v777.Packet { return &v777.ConfigCustomPayloadC2SPacket{} },
	v777.ConfigC2SFinishConfiguration: func() v777.Packet { return &v777.ConfigFinishAckPacket{} },
	v777.ConfigC2SKeepAlive:           func() v777.Packet { return &v777.ConfigKeepAliveC2SPacket{} },
	v777.ConfigC2SPong:                func() v777.Packet { return &v777.ConfigPongPacket{} },
	v777.ConfigC2SResourcePack:        func() v777.Packet { return &v777.ConfigResourcePackPacket{} },
	v777.ConfigC2SSelectKnownPacks:    func() v777.Packet { return &v777.ConfigSelectKnownPacksC2SPacket{} },
	v777.ConfigC2SCustomClickAction:   func() v777.Packet { return &v777.ConfigCustomClickActionPacket{} },
	v777.ConfigC2SAcceptCodeOfConduct: func() v777.Packet { return &v777.ConfigAcceptCodeOfConductPacket{} },
}

var playC2SFactories = map[int32]func() v777.Packet{
	v777.PlayC2SAcceptTeleportation:       func() v777.Packet { return &v777.PlayC2SAcceptTeleportationPacket{} },
	v777.PlayC2SAttack:                    func() v777.Packet { return &v777.PlayC2SAttackPacket{} },
	v777.PlayC2SBlockEntityTagQuery:       func() v777.Packet { return &v777.PlayC2SBlockEntityTagQueryPacket{} },
	v777.PlayC2SBundleItemSelected:        func() v777.Packet { return &v777.PlayC2SBundleItemSelectedPacket{} },
	v777.PlayC2SChangeDifficulty:          func() v777.Packet { return &v777.PlayC2SChangeDifficultyPacket{} },
	v777.PlayC2SChangeGameMode:            func() v777.Packet { return &v777.PlayC2SChangeGameModePacket{} },
	v777.PlayC2SChatAck:                   func() v777.Packet { return &v777.PlayC2SChatAckPacket{} },
	v777.PlayC2SChatCommand:               func() v777.Packet { return &v777.PlayC2SChatCommandPacket{} },
	v777.PlayC2SChatCommandSigned:         func() v777.Packet { return &v777.PlayC2SChatCommandSignedPacket{} },
	v777.PlayC2SChat:                      func() v777.Packet { return &v777.PlayC2SChatPacket{} },
	v777.PlayC2SChatSessionUpdate:         func() v777.Packet { return &v777.PlayC2SChatSessionUpdatePacket{} },
	v777.PlayC2SChunkBatchReceived:        func() v777.Packet { return &v777.PlayC2SChunkBatchReceivedPacket{} },
	v777.PlayC2SClientCommand:             func() v777.Packet { return &v777.PlayC2SClientCommandPacket{} },
	v777.PlayC2SClientTickEnd:             func() v777.Packet { return &v777.PlayC2SClientTickEndPacket{} },
	v777.PlayC2SClientInformation:         func() v777.Packet { return &v777.PlayC2SClientInformationPacket{} },
	v777.PlayC2SCommandSuggestion:         func() v777.Packet { return &v777.PlayC2SCommandSuggestionPacket{} },
	v777.PlayC2SConfigurationAcknowledged: func() v777.Packet { return &v777.PlayC2SConfigurationAcknowledgedPacket{} },
	v777.PlayC2SContainerButtonClick:      func() v777.Packet { return &v777.PlayC2SContainerButtonClickPacket{} },
	v777.PlayC2SContainerClick:            func() v777.Packet { return &v777.PlayC2SContainerClickPacket{} },
	v777.PlayC2SContainerClose:            func() v777.Packet { return &v777.PlayC2SContainerClosePacket{} },
	v777.PlayC2SContainerSlotStateChanged: func() v777.Packet { return &v777.PlayC2SContainerSlotStateChangedPacket{} },
	v777.PlayC2SCookieResponse:            func() v777.Packet { return &v777.PlayC2SCookieResponsePacket{} },
	v777.PlayC2SCustomPayload:             func() v777.Packet { return &v777.PlayC2SCustomPayloadPacket{} },
	v777.PlayC2SEditBook:                  func() v777.Packet { return &v777.PlayC2SEditBookPacket{} },
	v777.PlayC2SEntityTagQuery:            func() v777.Packet { return &v777.PlayC2SEntityTagQueryPacket{} },
	v777.PlayC2SInteract:                  func() v777.Packet { return &v777.PlayC2SInteractPacket{} },
	v777.PlayC2SKeepAlive:                 func() v777.Packet { return &v777.PlayC2SKeepAlivePacket{} },
	v777.PlayC2SLockDifficulty:            func() v777.Packet { return &v777.PlayC2SLockDifficultyPacket{} },
	v777.PlayC2SMovePlayerPos:             func() v777.Packet { return &v777.PlayC2SMovePlayerPosPacket{} },
	v777.PlayC2SMovePlayerPosRot:          func() v777.Packet { return &v777.PlayC2SMovePlayerPosRotPacket{} },
	v777.PlayC2SMovePlayerRot:             func() v777.Packet { return &v777.PlayC2SMovePlayerRotPacket{} },
	v777.PlayC2SMovePlayerStatusOnly:      func() v777.Packet { return &v777.PlayC2SMovePlayerStatusOnlyPacket{} },
	v777.PlayC2SMoveVehicle:               func() v777.Packet { return &v777.PlayC2SMoveVehiclePacket{} },
	v777.PlayC2SPaddleBoat:                func() v777.Packet { return &v777.PlayC2SPaddleBoatPacket{} },
	v777.PlayC2SPickItemFromBlock:         func() v777.Packet { return &v777.PlayC2SPickItemFromBlockPacket{} },
	v777.PlayC2SPickItemFromEntity:        func() v777.Packet { return &v777.PlayC2SPickItemFromEntityPacket{} },
	v777.PlayC2SPingRequest:               func() v777.Packet { return &v777.PlayC2SPingRequestPacket{} },
	v777.PlayC2SPlaceRecipe:               func() v777.Packet { return &v777.PlayC2SPlaceRecipePacket{} },
	v777.PlayC2SPlayerAbilities:           func() v777.Packet { return &v777.PlayC2SPlayerAbilitiesPacket{} },
	v777.PlayC2SPlayerAction:              func() v777.Packet { return &v777.PlayC2SPlayerActionPacket{} },
	v777.PlayC2SPlayerCommand:             func() v777.Packet { return &v777.PlayC2SPlayerCommandPacket{} },
	v777.PlayC2SPlayerInput:               func() v777.Packet { return &v777.PlayC2SPlayerInputPacket{} },
	v777.PlayC2SPlayerLoaded:              func() v777.Packet { return &v777.PlayC2SPlayerLoadedPacket{} },
	v777.PlayC2SPong:                      func() v777.Packet { return &v777.PlayC2SPongPacket{} },
	v777.PlayC2SPunch:                     func() v777.Packet { return &v777.PlayC2SPunchPacket{} },
	v777.PlayC2SRecipeBookChangeSettings:  func() v777.Packet { return &v777.PlayC2SRecipeBookChangeSettingsPacket{} },
	v777.PlayC2SRecipeBookSeenRecipe:      func() v777.Packet { return &v777.PlayC2SRecipeBookSeenRecipePacket{} },
	v777.PlayC2SRenameItem:                func() v777.Packet { return &v777.PlayC2SRenameItemPacket{} },
	v777.PlayC2SResourcePack:              func() v777.Packet { return &v777.PlayC2SResourcePackPacket{} },
	v777.PlayC2SSeenAdvancements:          func() v777.Packet { return &v777.PlayC2SSeenAdvancementsPacket{} },
	v777.PlayC2SSelectTrade:               func() v777.Packet { return &v777.PlayC2SSelectTradePacket{} },
	v777.PlayC2SSetBeacon:                 func() v777.Packet { return &v777.PlayC2SSetBeaconPacket{} },
	v777.PlayC2SSetCarriedItem:            func() v777.Packet { return &v777.PlayC2SSetCarriedItemPacket{} },
	v777.PlayC2SSetCreativeModeSlot:       func() v777.Packet { return &v777.PlayC2SSetCreativeModeSlotPacket{} },
	v777.PlayC2SSignUpdate:                func() v777.Packet { return &v777.PlayC2SSignUpdatePacket{} },
	v777.PlayC2STeleportToEntity:          func() v777.Packet { return &v777.PlayC2STeleportToEntityPacket{} },
	v777.PlayC2SUseItemOn:                 func() v777.Packet { return &v777.PlayC2SUseItemOnPacket{} },
	v777.PlayC2SUseItem:                   func() v777.Packet { return &v777.PlayC2SUseItemPacket{} },
	v777.PlayC2SCustomClickAction:         func() v777.Packet { return &v777.PlayC2SCustomClickActionPacket{} },
}

func decode777(state State, wireID int32, body []byte) (v777.Packet, error) {
	return decodeProto(777, state, wireID, body)
}

func decode775(state State, wireID int32, body []byte) (v777.Packet, error) {
	return decodeProto(775, state, wireID, body)
}

func decode776(state State, wireID int32, body []byte) (v777.Packet, error) {
	return decodeProto(776, state, wireID, body)
}

const maxC2SNetworkNBTElements = 4096

func decodeProto(proto int32, state State, wireID int32, body []byte) (v777.Packet, error) {
	r := java.NewReader(body)
	r.SetMaxNBTElements(maxC2SNetworkNBTElements)
	switch state {
	case StateLogin:
		return decodeFromTable(proto, "login", wireID, loginC2SFactories, r)
	case StateConfig:
		return decodeFromTable(proto, "config", wireID, configC2SFactories, r)
	case StatePlay:
		return decodePlayC2S(proto, wireID, r)
	default:
		return nil, fmt.Errorf("codec: unknown protocol state %d", state)
	}
}

func decodeFromTable(proto int32, stateName string, wireID int32, table map[int32]func() v777.Packet, r *java.Reader) (v777.Packet, error) {
	factory, ok := table[wireID]
	if !ok {
		return nil, fmt.Errorf("codec: unknown v%d %s C2S packet 0x%02X", proto, stateName, wireID)
	}
	return decodeAndCheck(proto, factory(), r)
}

func decodePlayC2S(proto, wireID int32, r *java.Reader) (v777.Packet, error) {
	if wireID < 0 || wireID > v777.PlayC2SCustomClickAction {
		return nil, fmt.Errorf("codec: unknown v%d play C2S packet 0x%02X", proto, wireID)
	}
	if proto != 777 {
		if handled, pk, err := decodeLegacyPlaySpecial(proto, wireID, r); handled {
			return pk, err
		}
		canonicalID := canonicalPlayC2SID775776(wireID)
		if handled, pk, err := decodeLegacyPlayTranslated(proto, canonicalID, r); handled {
			return pk, err
		}
		wireID = canonicalID
	} else if wireID == v777.PlayC2SSpectatorAction {
		_ = v777.ReadOptionalVarInt(r)
		return nil, finishReader(proto, r)
	}
	factory := playC2SFactories[wireID]
	if factory == nil {
		return nil, nil
	}
	return decodeAndCheck(proto, factory(), r)
}

func decodeLegacyPlaySpecial(proto, wireID int32, r *java.Reader) (bool, v777.Packet, error) {
	switch wireID {
	case 0x3E:
		if proto == 775 {
			_ = r.VarInt()
		} else {
			_ = v777.ReadOptionalVarInt(r)
		}
		return true, nil, finishReader(proto, r)
	case 0x3F:
		hand := r.VarInt()
		if err := finishReader(proto, r); err != nil {
			return true, nil, err
		}
		switch hand {
		case v777.HandMain:
			return true, &v777.PlayC2SPunchPacket{}, nil
		case v777.HandOff:
			return true, nil, nil
		default:
			return true, nil, fmt.Errorf("codec: v%d invalid swing hand %d", proto, hand)
		}
	default:
		return false, nil, nil
	}
}

func decodeLegacyPlayTranslated(proto, canonicalID int32, r *java.Reader) (bool, v777.Packet, error) {
	switch canonicalID {
	case v777.PlayC2SAcceptTeleportation:
		id := r.VarInt()
		return true, &v777.PlayC2SAcceptTeleportationPacket{IDField: id}, finishReader(proto, r)
	case v777.PlayC2SPlayerAction:
		pk := &v777.PlayC2SPlayerActionPacket{}
		pk.Decode(r)
		if err := finishReader(proto, r); err != nil {
			return true, nil, err
		}
		if pk.Action < 0 || pk.Action > 7 {
			return true, nil, fmt.Errorf("codec: v%d invalid player action %d", proto, pk.Action)
		}
		if pk.Action > 0 {
			pk.Action++
		}
		return true, pk, nil
	case v777.PlayC2SSetCreativeModeSlot:
		pk := &v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: r.Int16(),
			Item:    v777.DecodeItemStackWith(r, true, mapComponent775776),
		}
		return true, pk, finishReader(proto, r)
	case v777.PlayC2SSignUpdate:
		pk := &v777.PlayC2SSignUpdatePacket{Pos: r.Position()}
		isFront := r.Bool()
		for i := range pk.Lines {
			pk.Lines[i] = r.StringMax(384)
		}
		pk.Slot = v777.SignSlotBack
		if isFront {
			pk.Slot = v777.SignSlotFront
		}
		return true, pk, finishReader(proto, r)
	default:
		return false, nil, nil
	}
}

func decodeAndCheck(proto int32, pk v777.Packet, r *java.Reader) (v777.Packet, error) {
	pk.Decode(r)
	if err := finishReader(proto, r); err != nil {
		return nil, fmt.Errorf("decode v%d %T: %w", proto, pk, err)
	}
	return pk, nil
}

func finishReader(proto int32, r *java.Reader) error {
	if err := r.Err(); err != nil {
		return err
	}
	if r.Len() != 0 {
		return fmt.Errorf("v%d %d trailing unread bytes", proto, r.Len())
	}
	return nil
}
