package world

import (
	"context"
	"fmt"

	"github.com/dm-vev/adamant/server/block/cube"
)

// CreateMap allocates and persists a Java-grid-aligned map outside a transaction.
func (w *World) CreateMap(pos cube.Pos, scale uint8) (MapData, error) {
	var data MapData
	var createErr error
	task := w.Do(func(tx *Tx) { data, createErr = tx.Maps().Create(pos, scale) })
	if err := task.Wait(context.Background()); err != nil {
		return MapData{}, err
	}
	return data, createErr
}

// Create allocates and persists a map from within an existing world transaction.
func (h MapTransaction) Create(pos cube.Pos, scale uint8) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	if w == nil || w.conf.Provider == nil {
		return MapData{}, ErrMapDataUnavailable
	}
	if scale > 4 {
		return MapData{}, fmt.Errorf("%w: scale %d exceeds Java maximum 4", ErrInvalidMapData, scale)
	}
	dimensionID, ok := DimensionID(w.Dimension())
	if !ok {
		return MapData{}, fmt.Errorf("map dimension %v has no registered id", w.Dimension())
	}
	factor := 1 << scale
	size := 128 * factor
	centerX := floorDiv(pos[0]+64, size)*size + size/2 - 64
	centerZ := floorDiv(pos[2]+64, size)*size + size/2 - 64
	data := MapData{Dimension: int32(dimensionID), CenterX: int32(centerX), CenterZ: int32(centerZ), Scale: scale, Tracking: true, Colors: make([]byte, mapPixelCount)}
	// Java creates a blank saved map; exploration and biome-preview rendering fill pixels later.
	return w.storeNewMap(data)
}

// storeNewMap assigns both identities before publishing an independent map.
func (w *World) storeNewMap(data MapData) (MapData, error) {
	if w == nil || w.conf.Provider == nil {
		return MapData{}, ErrMapDataUnavailable
	}
	p, ok := w.conf.Provider.(MapDataProvider)
	if !ok {
		return MapData{}, ErrMapDataUnavailable
	}
	id, err := p.AllocateMapID()
	if err != nil {
		return MapData{}, err
	}
	data.ID = id
	data.CanonicalID, err = p.CanonicalMapID(id)
	if err != nil {
		return MapData{}, err
	}
	data.HasCanonicalID = true
	if err := w.StoreMapData(data); err != nil {
		return MapData{}, err
	}
	return data, nil
}

// ScaleMap creates a newly rendered map at the next coarser scale.
func (w *World) ScaleMap(id int64) (MapData, error) {
	if w == nil {
		return MapData{}, ErrMapDataUnavailable
	}
	var data MapData
	var scaleErr error
	task := w.Do(func(tx *Tx) { data, scaleErr = tx.Maps().Scale(id) })
	if err := task.Wait(context.Background()); err != nil {
		return MapData{}, err
	}
	return data, scaleErr
}

// LockMap stores a locked, independent copy.
func (w *World) LockMap(id int64) (MapData, error) {
	if w == nil {
		return MapData{}, ErrMapDataUnavailable
	}
	var data MapData
	var lockErr error
	task := w.Do(func(tx *Tx) { data, lockErr = tx.Maps().Lock(id) })
	if err := task.Wait(context.Background()); err != nil {
		return MapData{}, err
	}
	return data, lockErr
}

// CloneMap creates a persisted independent copy with the explored pixels/decorations.
func (w *World) CloneMap(id int64) (MapData, error) {
	data, err := w.MapData(id)
	if err != nil {
		return MapData{}, err
	}
	data.ParentID = data.ID
	return w.storeNewMap(data)
}

// PrepareScale validates that map id can be scaled and returns the unallocated
// child map data without allocating an ID or persisting it.
func (h MapTransaction) PrepareScale(id int64) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	return prepareScaleMap(tx.World(), id)
}

func prepareScaleMap(w *World, id int64) (MapData, error) {
	source, err := w.MapData(id)
	if err != nil {
		return MapData{}, err
	}
	if source.Locked || source.Scale >= 4 {
		return MapData{}, fmt.Errorf("%w: map %d cannot be scaled", ErrInvalidMapData, id)
	}
	scale := source.Scale + 1
	size := 128 << scale
	return MapData{
		ParentID: source.ID, Dimension: source.Dimension, Scale: scale,
		CenterX:  int32(floorDiv(int(source.CenterX)+64, size)*size + size/2 - 64),
		CenterZ:  int32(floorDiv(int(source.CenterZ)+64, size)*size + size/2 - 64),
		Tracking: source.Tracking, UnlimitedTracking: source.UnlimitedTracking,
		Colors: make([]byte, mapPixelCount),
	}, nil
}

// Scale creates a new map at the next coarser scale within a world transaction.
func (h MapTransaction) Scale(id int64) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	child, err := prepareScaleMap(w, id)
	if err != nil {
		return MapData{}, err
	}
	return w.storeNewMap(child)
}

// PrepareLock validates that map id can be locked and returns the unallocated
// locked copy without allocating an ID or persisting it.
func (h MapTransaction) PrepareLock(id int64) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	return prepareLockMap(tx.World(), id)
}

func prepareLockMap(w *World, id int64) (MapData, error) {
	data, err := w.MapData(id)
	if err != nil {
		return MapData{}, err
	}
	if data.Locked {
		return MapData{}, fmt.Errorf("%w: map %d is already locked", ErrInvalidMapData, id)
	}
	data.ParentID = data.ID
	data.Locked = true
	return data, nil
}

// Lock stores a locked, independent copy within a world transaction.
func (h MapTransaction) Lock(id int64) (MapData, error) {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	w := tx.World()
	data, err := prepareLockMap(w, id)
	if err != nil {
		return MapData{}, err
	}
	return w.storeNewMap(data)
}

// AddMapDecoration adds or replaces a fixed icon at the same type and pixel location.
func (w *World) AddMapDecoration(id int64, decoration MapDecoration) error {
	data, err := w.MapData(id)
	if err != nil {
		return err
	}
	return addMapDecoration(w, data, decoration)
}

// AddDecoration adds a fixed icon to an existing map inside a world transaction.
func (h MapTransaction) AddDecoration(id int64, decoration MapDecoration) error {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	data, err := tx.World().MapData(id)
	if err != nil {
		return err
	}
	return addMapDecoration(tx.World(), data, decoration)
}

func addMapDecoration(w *World, data MapData, decoration MapDecoration) error {
	for i := range data.Decorations {
		old := data.Decorations[i]
		if old.Type == decoration.Type && old.X == decoration.X && old.Z == decoration.Z {
			data.Decorations[i] = decoration
			return w.StoreMapData(data)
		}
	}
	data.Decorations = append(data.Decorations, decoration)
	return w.StoreMapData(data)
}

// AddDecorationAt persists a Java map icon and its native key at an absolute target position.
func (h MapTransaction) AddDecorationAt(id int64, typ, rotation byte, keyType int32, target cube.Pos, label string) error {
	tx := h.tx
	tx.lockShared()
	defer tx.unlockShared()
	data, err := tx.World().MapData(id)
	if err != nil {
		return err
	}
	factor := 1 << data.Scale
	pixelX := mapDecorationCoordinate((float64(target[0]) + 0.5 - float64(data.CenterX)) / float64(factor))
	pixelZ := mapDecorationCoordinate((float64(target[2]) + 0.5 - float64(data.CenterZ)) / float64(factor))
	return addMapDecoration(tx.World(), data, MapDecoration{
		Type: typ, Rotation: rotation, X: pixelX, Z: pixelZ, Label: label,
		BlockX: int32(target[0]), BlockY: int32(target[1]), BlockZ: int32(target[2]), KeyType: keyType,
	})
}

func mapDecorationCoordinate(delta float64) int8 {
	if delta <= -63 {
		return -128
	}
	if delta >= 63 {
		return 127
	}
	return int8(delta*2 + 0.5)
}

func floorDiv(a, b int) int {
	q, r := a/b, a%b
	if r != 0 && (r < 0) != (b < 0) {
		q--
	}
	return q
}
