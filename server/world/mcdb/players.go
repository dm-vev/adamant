package mcdb

import (
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// keyPlayerPrefix prefixes the records of players the DB holds: the key of
// the record of a player is the prefix and the UUID the server keeps its
// data by, as text (adamant:player:6d1c62f5-1e30-4a4b-9a43-6f4b8bd0a7a1).
// The DB holds a record as it is given: playerdb.WorldProvider stores the
// JSON of playerdb.
const keyPlayerPrefix = "adamant:player:"

func playerKey(id uuid.UUID) []byte { return []byte(keyPlayerPrefix + id.String()) }

// maxEndedCommitRetries bounds retries when an open commit aborts or is
// discarded concurrently with a player read.
const maxEndedCommitRetries = 16

// LoadPlayer returns the record of the player keyed id, as the commit open
// leaves it, if any. If the DB holds none, errors.Is(err,
// leveldb.ErrNotFound) is true.
func (db *DB) LoadPlayer(id uuid.UUID) ([]byte, error) {
	key := playerKey(id)
	var lastErr error
	for range maxEndedCommitRetries {
		var g getter = ldbGetter{db}
		db.cmu.Lock()
		if c := db.open; c != nil {
			g = c
		}
		db.cmu.Unlock()
		record, err := g.get(key)
		if errors.Is(err, errCommitEnded) {
			lastErr = err
			continue
		}
		return record, err
	}
	return nil, lastErr
}

// SavePlayer saves record as the record of the player keyed id: into the
// commit open, if any (DB.BeginCommit), which a checkpoint saves its
// players in, and at once otherwise. A save waits for a commit being
// written. A record saved into a commit that then fails, or is discarded,
// is written again at once.
func (db *DB) SavePlayer(id uuid.UUID, record []byte) error {
	key := playerKey(id)
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if c := db.open; c != nil {
		if err := c.put(key, slices.Clone(record)); err != nil {
			return err
		}
		c.mu.Lock()
		c.players[string(key)] = true
		c.mu.Unlock()
		return nil
	}
	return db.putDirect(key, record)
}

// PlayerRecords calls yield with the key and the record of each player the
// DB holds a record of, until yield returns false.
func (db *DB) PlayerRecords(yield func(id uuid.UUID, record []byte) bool) error {
	type playerEntry struct {
		id     uuid.UUID
		record []byte
	}
	var lastErr error
	for range maxEndedCommitRetries {
		var s store = db.direct()
		db.cmu.Lock()
		if c := db.open; c != nil {
			s = &commitWrite{c: c}
		}
		db.cmu.Unlock()
		var keys [][]byte
		if err := s.keys([]byte(keyPlayerPrefix), func(key []byte) { keys = append(keys, key) }); err != nil {
			if errors.Is(err, errCommitEnded) {
				lastErr = err
				continue
			}
			return err
		}
		entries := make([]playerEntry, 0, len(keys))
		ended := false
		for _, key := range keys {
			id, err := uuid.Parse(strings.TrimPrefix(string(key), keyPlayerPrefix))
			if err != nil {
				continue
			}
			record, err := s.get(key)
			if err != nil {
				if errors.Is(err, errCommitEnded) {
					lastErr = err
					ended = true
					break
				}
				continue
			}
			entries = append(entries, playerEntry{id: id, record: record})
		}
		if ended {
			continue
		}
		for _, entry := range entries {
			if !yield(entry.id, entry.record) {
				break
			}
		}
		return nil
	}
	return lastErr
}
