package mcdb

import (
	"errors"
	"fmt"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/google/uuid"
)

// playerData holds the fields that indicate where player data is stored for a player with a specific UUID.
type playerData struct {
	UUID         string `nbt:"MsaId"`
	ServerID     string `nbt:"ServerId"`
	SelfSignedID string `nbt:"SelfSignedId"`
}

// LoadPlayerSpawnPosition loads the players spawn position stored in the level.dat from their UUID.
func (db *DB) LoadPlayerSpawnPosition(id uuid.UUID) (pos cube.Pos, exists bool, err error) {
	serverData, _, exists, err := db.loadPlayerData(id)
	if !exists || err != nil {
		return cube.Pos{}, exists, err
	}
	x, xOK := serverData["SpawnX"].(int32)
	y, yOK := serverData["SpawnY"].(int32)
	z, zOK := serverData["SpawnZ"].(int32)
	if !xOK || !yOK || !zOK {
		return cube.Pos{}, true, fmt.Errorf("error reading spawn fields from server data for player %v", id)
	}
	return cube.Pos{int(x), int(y), int(z)}, true, nil
}

// loadPlayerData loads the data stored in a LevelDB database for a specific UUID.
func (db *DB) loadPlayerData(id uuid.UUID) (serverData map[string]interface{}, key string, exists bool, err error) {
	data, err := db.ldb.Get([]byte("player_"+id.String()), nil)
	if errors.Is(err, leveldb.ErrNotFound) {
		return nil, "", false, nil
	} else if err != nil {
		return nil, "", true, fmt.Errorf("error reading player data for uuid %v: %w", id, err)
	}

	var d playerData
	if err := nbt.UnmarshalEncoding(data, &d, nbt.LittleEndian); err != nil {
		return nil, "", true, fmt.Errorf("error decoding player data for uuid %v: %w", id, err)
	}
	if d.UUID != id.String() || d.ServerID == "" {
		return nil, d.ServerID, true, fmt.Errorf("invalid player data for uuid %v: %v", id, d)
	}
	serverDB, err := db.ldb.Get([]byte(d.ServerID), nil)
	if err != nil {
		return nil, d.ServerID, true, fmt.Errorf("error reading server data for player %v (%v): %w", id, d.ServerID, err)
	}

	if err := nbt.UnmarshalEncoding(serverDB, &serverData, nbt.LittleEndian); err != nil {
		return nil, d.ServerID, true, fmt.Errorf("error decoding server data for player %v", id)
	}
	return serverData, d.ServerID, true, nil
}

// SavePlayerSpawnPosition saves the player spawn position passed to the levelDB database.
func (db *DB) SavePlayerSpawnPosition(id uuid.UUID, pos cube.Pos) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()

	playerKey := []byte("player_" + id.String())
	_, err := db.ldb.Get(playerKey, nil)
	d := make(map[string]interface{})
	k := "player_server_" + id.String()
	b := new(leveldb.Batch)

	if errors.Is(err, leveldb.ErrNotFound) {
		data, err := nbt.MarshalEncoding(playerData{UUID: id.String(), ServerID: k}, nbt.LittleEndian)
		if err != nil {
			return fmt.Errorf("marshal player data (uuid=%v): %w", id, err)
		}
		b.Put(playerKey, data)
	} else if err != nil {
		return fmt.Errorf("error reading player data for uuid %v: %w", id, err)
	} else if d, k, _, err = db.loadPlayerData(id); err != nil {
		if !errors.Is(err, leveldb.ErrNotFound) {
			return err
		}
		// Dangling player_<uuid> pointing at a missing server compound: recreate it.
		if k == "" {
			k = "player_server_" + id.String()
		}
		d = make(map[string]interface{})
	}
	if d == nil {
		d = make(map[string]interface{})
	}
	d["SpawnX"], d["SpawnY"], d["SpawnZ"] = int32(pos.X()), int32(pos.Y()), int32(pos.Z())

	data, err := nbt.MarshalEncoding(d, nbt.LittleEndian)
	if err != nil {
		return fmt.Errorf("marshal server data for player %v: %w", id, err)
	}
	b.Put([]byte(k), data)
	if err = db.writeDirect(b); err != nil {
		return fmt.Errorf("write server data for player %v: %w", id, err)
	}
	return nil
}
