package mcdb

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/df-mc/goleveldb/leveldb"
	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

type positionTrackLastID struct {
	ID      string `nbt:"id"`
	Version byte   `nbt:"version"`
}

type positionTrackEntry struct {
	Dimension int32   `nbt:"dim"`
	ID        string  `nbt:"id"`
	Position  []int32 `nbt:"pos"`
	Status    byte    `nbt:"status"`
	Version   byte    `nbt:"version"`
}

// LoadPositionTrackingData loads Bedrock's position tracking database.
func (db *DB) LoadPositionTrackingData() (world.PositionTrackingData, error) {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	return db.loadPositionTracking(db.direct())
}

// loadPositionTracking reads the position tracking database from s. The
// caller holds lmu, or s is a commit.
func (db *DB) loadPositionTracking(s store) (world.PositionTrackingData, error) {
	b, err := s.get([]byte(keyPositionTrackLast))
	if errors.Is(err, leveldb.ErrNotFound) {
		hasEntries := false
		if err := s.keys([]byte(keyPositionTrackEntry), func([]byte) { hasEntries = true }); err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("iterate position tracking entries: %w", err)
		}
		if hasEntries {
			return world.PositionTrackingData{}, errors.New("position tracking entries exist without a last ID")
		}
		return world.PositionTrackingData{}, nil
	} else if err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("read position tracking last ID: %w", err)
	}
	var last positionTrackLastID
	if err := nbt.UnmarshalEncoding(b, &last, nbt.LittleEndian); err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("decode position tracking last ID: %w", err)
	}
	next, err := parsePositionTrackID(last.ID)
	if err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("decode position tracking last ID: %w", err)
	}
	data := world.PositionTrackingData{Next: next}
	var keys [][]byte
	if err := s.keys([]byte(keyPositionTrackEntry), func(key []byte) { keys = append(keys, key) }); err != nil {
		return world.PositionTrackingData{}, fmt.Errorf("iterate position tracking entries: %w", err)
	}
	for _, key := range keys {
		value, err := s.get(key)
		if err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("read position tracking entry %q: %w", key, err)
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(string(key), keyPositionTrackEntry), 16, 31)
		if err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry key %q: %w", key, err)
		}
		handle := int32(n)
		if handle == 0 || handle > next {
			return world.PositionTrackingData{}, fmt.Errorf("position tracking entry handle %d exceeds last ID %d", handle, next)
		}
		var entry positionTrackEntry
		if err := nbt.UnmarshalEncoding(value, &entry, nbt.LittleEndian); err != nil {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: %w", handle, err)
		}
		if len(entry.Position) != 3 {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: position length is %d", handle, len(entry.Position))
		}
		entryHandle, err := parsePositionTrackID(entry.ID)
		if err != nil || entryHandle != handle {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: invalid ID %q", handle, entry.ID)
		}
		if entry.Status > 1 {
			return world.PositionTrackingData{}, fmt.Errorf("decode position tracking entry %d: invalid status %d", handle, entry.Status)
		}
		data.Entries = append(data.Entries, world.PositionTrackingEntry{
			Handle: handle, Position: cube.Pos{int(entry.Position[0]), int(entry.Position[1]), int(entry.Position[2])},
			Dimension: int(entry.Dimension), Active: entry.Status == 0,
		})
	}
	return data, nil
}

// SavePositionTrackingData saves Bedrock's position tracking database.
func (db *DB) SavePositionTrackingData(data world.PositionTrackingData) error {
	db.lmu.Lock()
	defer db.lmu.Unlock()
	s := db.direct()
	if err := db.savePositionTracking(s, data); err != nil {
		return err
	}
	if err := s.flush(); err != nil {
		return fmt.Errorf("write position tracking data: %w", err)
	}
	return nil
}

// savePositionTracking stores the position tracking database in s.
func (db *DB) savePositionTracking(s store, data world.PositionTrackingData) error {
	if err := s.keys([]byte(keyPositionTrackEntry), s.delete); err != nil {
		return fmt.Errorf("iterate position tracking entries: %w", err)
	}

	last, err := nbt.MarshalEncoding(positionTrackLastID{ID: positionTrackID(data.Next), Version: 1}, nbt.LittleEndian)
	if err != nil {
		return fmt.Errorf("encode position tracking last ID: %w", err)
	}
	s.put([]byte(keyPositionTrackLast), last)
	for _, tracked := range data.Entries {
		if tracked.Handle <= 0 {
			continue
		}
		status := byte(1)
		if tracked.Active {
			status = 0
		}
		entry, err := nbt.MarshalEncoding(positionTrackEntry{
			Dimension: int32(tracked.Dimension), ID: positionTrackID(tracked.Handle),
			Position: []int32{int32(tracked.Position[0]), int32(tracked.Position[1]), int32(tracked.Position[2])},
			Status:   status, Version: 1,
		}, nbt.LittleEndian)
		if err != nil {
			return fmt.Errorf("encode position tracking entry %d: %w", tracked.Handle, err)
		}
		s.put(positionTrackKey(tracked.Handle), entry)
	}
	return nil
}

func positionTrackKey(handle int32) []byte {
	return []byte(keyPositionTrackEntry + fmt.Sprintf("%08x", uint32(handle)))
}

func positionTrackID(handle int32) string {
	return fmt.Sprintf("0x%08x", uint32(handle))
}

func parsePositionTrackID(id string) (int32, error) {
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "0x"), 16, 31)
	return int32(n), err
}
