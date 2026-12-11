package c2259

// reviewed says, for each packet whose layout 2259 changed, how the step
// carries it, so that a field the generator copies by name, gives its zero
// value or drops is one somebody looked at.
var reviewed = map[uint32]string{
	5:   "Disconnect: selector changes from bool to varuint32 on the wire; fields identical (hand_convert.go)",
	7:   "ResourcePackStack: IncludeEditorPacks maps to/from EditorPackTypes (fixups.go)",
	9:   "Text: Queue is new, false going up; dropped going down (hand_convert.go)",
	11:  "StartGame: ServerJoinInformation adds optional ManagedChatJoinInfo, absent going up; dropped going down",
	12:  "AddPlayer: PassengerOfBlockData adds BlockType and PackUUID, zero going up; dropped going down",
	13:  "AddActor: PassengerOfBlockData adds BlockType and PackUUID, zero going up; dropped going down",
	52:  "CraftingData: ItemDescriptorCount uses wire tag 'tags' without Version, MaterialReducer masks 16 bits (hand_convert.go)",
	63:  "PlayerList: Skin.Trusted changes from bool to proto.Optional[bool] (hand_convert.go)",
	76:  "AvailableCommands: Command permission enum renamed commandPermissionLevel with identical values",
	78:  "CommandBlockUpdate: LastOutputIsRawMessage is new, false going up; dropped going down",
	79:  "CommandOutput: CommandOutputMessage adds optional RawMessage, absent going up; dropped going down",
	85:  "Transfer: UIOptions is new, absent going up; dropped going down",
	86:  "PlaySound: StartDelaySeconds and AttachOptions are new, absent going up; dropped going down",
	90:  "StructureBlockUpdate: KeepStructureVoid is new, false going up; dropped going down",
	93:  "PlayerSkin: Skin.Trusted changes from bool to proto.Optional[bool] and new persona tint wire names (hand_convert.go)",
	143: "NetworkSettings: SCTPRecoveryProfile is new, 0 (default) going up; dropped going down",
	144: "PlayerAuthInput: StackRequestAction renames CraftReserved to CraftDiscPress with same ID 18 (hand_convert.go)",
	147: "ItemStackRequest: StackRequestAction renames CraftReserved to CraftDiscPress with same ID 18 (hand_convert.go)",
	164: "ClientBoundDebugRenderer: renderer enum renamed clientBoundDebugRendererType with identical values",
	190: "EditorNetwork: Payload NBT replaced by RawVariantName and RawVariantData strings, zeroed across versions",
	198: "CameraPresets: AimAssist.TargetMode narrows from ?int32 to ?uint8 (fixups.go)",
	322: "ClientMovementPredictionSync: ActorFlags bitset grows from 131 to 133 bits",
	324: "PlayerVideoCapture: writes two copies on the wire in 2259; Go fields identical",
	330: "ClientBoundDataStore: DataStoreUpdate/Change/Removal move to VariableName + DataStoreValue (fixups.go)",
	332: "ServerBoundDataStore: DataStoreUpdate moves to VariableName + DataStoreValue (fixups.go)",
	345: "ClientBoundAttributeLayerSync: AttributeData string-named ops, Int32RGBA colour, and string type (fixups.go)",
	348: "ClientboundUpdateSoundData: SoundDataUpdate writes Type as varuint32 then uint8; Go fields identical",
	357: "SetPassengerOfBlock: PassengerOfBlockData adds BlockType and PackUUID, zero going up; dropped going down",
	359: "ClientboundPlayAudioContent: PlaybackType maps between string and uint8 enum (fixups.go)",
}

// noForm lists what the step leaves out because the other protocol has no
// form of it.
var noForm = map[uint32]string{
	166: "AddVolumeEntity: removed in 2259, none going up",
	167: "RemoveVolumeEntity: removed in 2259, none going up",
	361: "Chat: added in 2259, none going down",
	362: "ServerboundRequestOnlineMusicPlayback: added in 2259, none going down",
	363: "ClientboundOnlineMusicPlaybackResponse: added in 2259, none going down",
	364: "PlayerToggleArmorVisibilityRequest: added in 2259, none going down",
	365: "ClientboundMusicPlaybackFailure: added in 2259, none going down",
	366: "VirtualContainerOpen: added in 2259, none going down",
	367: "VirtualContainerClose: added in 2259, none going down",
}
