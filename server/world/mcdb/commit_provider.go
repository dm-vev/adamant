package mcdb

import (
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
)

// Settings returns the settings of the DB.
func (c *Commit) Settings() *world.Settings { return c.db.Settings() }

// SaveSettings sets the settings the commit saves: the DB takes them once
// it committed, and level.dat is written with them by WriteSettings.
func (c *Commit) SaveSettings(s *world.Settings) {
	s = s.Snapshot()
	c.mu.Lock()
	if !c.ended.Load() {
		c.settings = s
	}
	c.mu.Unlock()
}

// SaveTick records the current tick of a dimension the commit saves, in the
// record of the checkpoint.
func (c *Commit) SaveTick(dim world.Dimension, tick int64) {
	c.mu.Lock()
	if !c.ended.Load() && c.ticks != nil {
		c.ticks[dim] = tick
	}
	c.mu.Unlock()
}

// LoadColumn reads a column as the commit leaves it.
func (c *Commit) LoadColumn(pos world.ChunkPos, dim world.Dimension) (*chunk.Column, error) {
	col, err := c.db.column(c, dbKey{pos: pos, dim: dim})
	if err != nil {
		return nil, fmt.Errorf("load column %v (%v): %w", pos, dim, err)
	}
	return col, nil
}

// StoreColumn stores a column in the commit.
func (c *Commit) StoreColumn(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if err := c.db.storeColumn(c, dbKey{pos: pos, dim: dim}, col, true); err != nil {
		return fmt.Errorf("store column %v (%v): %w", pos, dim, err)
	}
	return nil
}

// StoreColumnActors stores the entities, block entities, scheduled ticks and
// inhabited time of a column in the commit, leaving its blocks as the DB
// holds them, or as the commit does if it stored them.
func (c *Commit) StoreColumnActors(pos world.ChunkPos, dim world.Dimension, col *chunk.Column) error {
	if err := c.db.storeColumn(c, dbKey{pos: pos, dim: dim}, col, false); err != nil {
		return fmt.Errorf("store the actors of column %v (%v): %w", pos, dim, err)
	}
	return nil
}

// LoadPlayerSpawnPosition reads the spawn point of a player from the DB:
// spawn points are written at once, outside commits.
func (c *Commit) LoadPlayerSpawnPosition(id uuid.UUID) (cube.Pos, bool, error) {
	return c.db.LoadPlayerSpawnPosition(id)
}

// SavePlayerSpawnPosition saves the spawn point of a player to the DB at
// once, as the DB does.
func (c *Commit) SavePlayerSpawnPosition(id uuid.UUID, pos cube.Pos) error {
	return c.db.SavePlayerSpawnPosition(id, pos)
}

// LoadWorldData reads namespaced world data as the commit leaves it.
func (c *Commit) LoadWorldData(namespace string) ([]byte, error) {
	return c.get(worldDataKey(namespace))
}

// SaveWorldData stores namespaced world data in the commit.
func (c *Commit) SaveWorldData(namespace string, data []byte) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	return c.put(worldDataKey(namespace), slices.Clone(data))
}

// SaveCheckpointPlayer records a checkpoint-captured online player snapshot in
// the commit without marking it for direct LevelDB restoration on failure. If
// the commit fails, the player stays online to be captured again with the
// failed chunks in the next checkpoint.
func (c *Commit) SaveCheckpointPlayer(id uuid.UUID, record []byte) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	return c.put(playerKey(id), slices.Clone(record))
}

// LoadMap reads a map as the commit leaves it.
func (c *Commit) LoadMap(id int64) (world.MapData, error) {
	return c.db.loadMap(&commitWrite{c: c}, id)
}

// StoreMap stores a map in the commit.
func (c *Commit) StoreMap(data world.MapData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	if err := c.db.storeMap(w, data); err != nil {
		return err
	}
	return w.err
}

// AllocateMapID reserves a map ID in the DB at once, as the DB does.
func (c *Commit) AllocateMapID() (int64, error) { return c.db.AllocateMapID() }

// JavaMapID returns the Java ID of a map, reserving one in the DB at once,
// as the DB does.
func (c *Commit) CanonicalMapID(nativeID int64) (int32, error) { return c.db.CanonicalMapID(nativeID) }

// NativeMapID returns the native ID of a map from the DB.
func (c *Commit) NativeMapID(canonicalID int32) (int64, error) { return c.db.NativeMapID(canonicalID) }

// LoadDragonFightData reads the dragon fight of the DB.
func (c *Commit) LoadDragonFightData() (world.DragonFightData, bool, error) {
	return c.db.LoadDragonFightData()
}

// SaveDragonFightData stores the dragon fight in the commit.
func (c *Commit) SaveDragonFightData(d world.DragonFightData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	root, err := c.db.encodeDragonFight(w, d)
	if err != nil {
		return err
	}
	if w.err != nil {
		return w.err
	}
	c.mu.Lock()
	if c.ended.Load() {
		c.mu.Unlock()
		return errCommitEnded
	}
	c.fight = root
	c.mu.Unlock()
	return nil
}

// LoadPositionTrackingData reads the position tracking data as the commit
// leaves it.
func (c *Commit) LoadPositionTrackingData() (world.PositionTrackingData, error) {
	return c.db.loadPositionTracking(&commitWrite{c: c})
}

// SavePositionTrackingData stores the position tracking data in the commit.
func (c *Commit) SavePositionTrackingData(data world.PositionTrackingData) error {
	if c.ended.Load() {
		return errCommitEnded
	}
	w := &commitWrite{c: c}
	if err := c.db.savePositionTracking(w, data); err != nil {
		return err
	}
	return w.err
}
