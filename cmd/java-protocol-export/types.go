package main

// exportPayload matches the JSON schema emitted by JavaProtocolExporter.java.
type exportPayload struct {
	Version               string                            `json:"version"`
	ProtocolVersion       int                               `json:"protocol_version"`
	WorldVersion          int                               `json:"world_version"`
	DataPackVersion       int                               `json:"data_pack_version"`
	ResourcePackVersion   int                               `json:"resource_pack_version"`
	BlockStateCount       int                               `json:"block_state_count"`
	Packets               map[string]map[string]packetMap   `json:"packets"`
	EntityDataSerializers []string                          `json:"entity_data_serializers"`
	Blocks                []exportedBlock                   `json:"blocks"`
	Registries            map[string][]string               `json:"registries"`
	Synchronized          []exportedSyncRegistry            `json:"synchronized_registries"`
	Tags                  []exportedTagRegistry             `json:"tags"`
}

type packetMap map[string]struct {
	ProtocolID int `json:"protocol_id"`
}

type exportedBlock struct {
	Name           string             `json:"name"`
	ID             int                `json:"id"`
	StartStateID   int                `json:"start_state_id"`
	DefaultStateID int                `json:"default_state_id"`
	StateCount     int                `json:"state_count"`
	Properties     []exportedProperty `json:"properties"`
}

type exportedProperty struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type exportedSyncRegistry struct {
	Name    string              `json:"name"`
	Entries []exportedSyncEntry `json:"entries"`
}

type exportedSyncEntry struct {
	Name          string `json:"name"`
	KnownPackCore bool   `json:"known_pack_core"`
	FallbackNBT   string `json:"fallback_nbt_b64"`
}

type exportedTagRegistry struct {
	Registry string        `json:"registry"`
	Tags     []exportedTag `json:"tags"`
}

type exportedTag struct {
	Name string `json:"name"`
	IDs  []int  `json:"ids"`
}
