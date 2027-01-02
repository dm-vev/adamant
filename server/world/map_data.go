package world

import (
	"errors"
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
)

// MapData is semantic map state shared by the renderer and a world provider.
// Colors contains 128x128 Java packed map-color indices; NativeColors retains
// Bedrock's exact RGBA byte array for lossless storage and packet delivery.
type MapData struct {
	ID                                                 int64
	CanonicalID                                        int32
	HasCanonicalID                                     bool
	ParentID                                           int64
	Dimension                                          int32
	CenterX, CenterZ                                   int32
	Scale                                              uint8
	Locked, Tracking, UnlimitedTracking, FullyExplored bool
	Colors                                             []byte
	ColorsChanged, ForceFullTexture                    bool
	PixelPatch                                         *MapPixelPatch
	NativeColors                                       []byte
	NativeNBT                                          map[string]any
	Decorations                                        []MapDecoration
	TrackedObjects                                     []MapTrackedObject
}

// MapDecoration is a map icon. X/Z are signed map-pixel offsets from the map
// center. Type numbers the icon as the world format saves it, Bedrock's
// numbering. The block location and key type keep the tracked key data of
// Bedrock's world format.
type MapDecoration struct {
	Type, Rotation         byte
	X, Z                   int8
	Label                  string
	BlockX, BlockY, BlockZ int32
	KeyType                int32
	NativeNBT              map[string]any
}

// MapTrackedObject is an entity or item frame whose icon a map tracks, which
// a player's view of the map holds and the world format does not save.
type MapTrackedObject struct {
	Entity *EntityHandle
	Block  *cube.Pos
}

// MapPixelPatch contains a rectangular Java packed-color update.
type MapPixelPatch struct {
	X, Y, Width, Height int
	Colors              []byte
}

// MapFrameInfo describes the map stack displayed by a loaded item frame.
type MapFrameInfo struct {
	NativeID       int64
	HasNativeID    bool
	CanonicalID    int32
	HasCanonicalID bool
}

type mapFrameProvider interface {
	MapFrameData() (MapFrameInfo, bool)
}

// ForEachFrame visits map-bearing block entities in currently loaded chunks.
func (h MapTransaction) ForEachFrame(fn func(cube.Pos, MapFrameInfo)) {
	tx := h.tx
	if fn == nil {
		return
	}
	for chunkPos, column := range tx.w.chunks {
		if !column.Ready() {
			continue
		}
		if r := tx.region; r != nil && (!column.settled || !r.owns(tx.w, chunkPos)) {
			// A region only visits the frames of its own columns.
			continue
		}
		for pos, block := range column.BlockEntities {
			frame, ok := block.(mapFrameProvider)
			if !ok {
				continue
			}
			data, ok := frame.MapFrameData()
			if ok {
				fn(pos, data)
			}
		}
	}
}

// MapDataProvider is the optional world-provider capability for persistent maps.
// Implementations preserve signed IDs and return storage errors unchanged.
// AllocateMapID reserves an ID by itself, not from the maps stored: a map
// is stored at the next save of the world after StoreMapData (Staging).
type MapDataProvider interface {
	LoadMap(id int64) (MapData, error)
	StoreMap(MapData) error
	AllocateMapID() (int64, error)
	CanonicalMapID(nativeID int64) (int32, error)
	NativeMapID(canonicalID int32) (int64, error)
}

var ErrMapDataUnavailable = errors.New("world provider does not support map data")
var ErrInvalidMapData = errors.New("invalid map data")

const mapPixelCount = 128 * 128

// StoreMapData persists a complete map state, expanding Java packed colors to
// Bedrock RGBA only when no exact native buffer is available. The map is
// staged until the next save of the world (Staging); MapData reads it back
// meanwhile.
func (w *World) StoreMapData(data MapData) error {
	if w == nil || w.conf.Provider == nil {
		return ErrMapDataUnavailable
	}
	if _, ok := w.conf.Provider.(MapDataProvider); !ok {
		return ErrMapDataUnavailable
	}
	if data.Scale > 4 {
		return fmt.Errorf("%w: map scale %d", ErrInvalidMapData, data.Scale)
	}
	if len(data.Colors) != mapPixelCount && len(data.NativeColors) != mapPixelCount*4 {
		return fmt.Errorf("%w: map %d has %d Java pixels", ErrInvalidMapData, data.ID, len(data.Colors))
	}
	data.completePixels()
	// Staging copies the slices, but their nested values must already be
	// independent of the caller when the map is handed over.
	data.Decorations = slices.Clone(data.Decorations)
	data.TrackedObjects = slices.Clone(data.TrackedObjects)
	data.cloneReferences()
	// The map waits for the next save of the world (Staging), which writes
	// it with the containers and players holding it as they are then.
	w.providerUse.staging.stageMap(data)
	return nil
}

// MapData loads a map by native signed ID and returns independently owned buffers.
func (w *World) MapData(id int64) (MapData, error) {
	if w == nil || w.conf.Provider == nil {
		return MapData{}, ErrMapDataUnavailable
	}
	p, ok := w.conf.Provider.(MapDataProvider)
	if !ok {
		return MapData{}, ErrMapDataUnavailable
	}
	data, staged := w.providerUse.staging.mapData(id)
	if !staged {
		var err error
		if data, err = p.LoadMap(id); err != nil {
			return MapData{}, err
		}
	}
	if !staged || !data.HasCanonicalID {
		canonicalID, err := p.CanonicalMapID(id)
		if err != nil {
			return MapData{}, err
		}
		data.CanonicalID, data.HasCanonicalID = canonicalID, true
	}
	if data.ID != id || (len(data.Colors) != mapPixelCount && len(data.NativeColors) != mapPixelCount*4) {
		return MapData{}, fmt.Errorf("%w: map %d has invalid ID or pixel buffers", ErrInvalidMapData, id)
	}
	if data.Scale > 4 {
		return MapData{}, fmt.Errorf("%w: map scale %d", ErrInvalidMapData, data.Scale)
	}
	// Staging.mapData already returns private slices. A provider may
	// return borrowed buffers, so copy only the ones we will use.
	if !staged {
		if len(data.Colors) == mapPixelCount {
			data.Colors = slices.Clone(data.Colors)
		}
		if len(data.NativeColors) == mapPixelCount*4 {
			data.NativeColors = slices.Clone(data.NativeColors)
		}
		data.Decorations = slices.Clone(data.Decorations)
		data.TrackedObjects = slices.Clone(data.TrackedObjects)
	}
	data.completePixels()
	data.cloneReferences()
	return data, nil
}

// cloneReferences detaches the mutable fields that a slice copy leaves
// shared. The decoration and tracked object slices must already be owned.
func (data *MapData) cloneReferences() {
	data.NativeNBT = CloneNativeEntityNBT(data.NativeNBT)
	for i, d := range data.Decorations {
		data.Decorations[i].NativeNBT = CloneNativeEntityNBT(d.NativeNBT)
	}
	if data.PixelPatch != nil {
		patch := *data.PixelPatch
		patch.Colors = slices.Clone(patch.Colors)
		data.PixelPatch = &patch
	}
	for i, object := range data.TrackedObjects {
		if object.Block != nil {
			pos := *object.Block
			data.TrackedObjects[i].Block = &pos
		}
	}
}

// MapIDByCanonicalID resolves Java's item map_id to its persistent Bedrock map ID.
func (w *World) MapIDByCanonicalID(canonicalID int32) (int64, error) {
	if w == nil || w.conf.Provider == nil {
		return 0, ErrMapDataUnavailable
	}
	p, ok := w.conf.Provider.(MapDataProvider)
	if !ok {
		return 0, ErrMapDataUnavailable
	}
	return p.NativeMapID(canonicalID)
}

// MapDataByCanonicalID resolves and loads a map referenced by Java's int32 map_id.
func (w *World) MapDataByCanonicalID(canonicalID int32) (MapData, error) {
	id, err := w.MapIDByCanonicalID(canonicalID)
	if err != nil {
		return MapData{}, err
	}
	return w.MapData(id)
}
