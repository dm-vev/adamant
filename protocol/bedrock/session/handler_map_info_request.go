package session

import (
	"fmt"
	"image/color"
	"sync"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

const (
	mapInfoRequestCooldown = time.Second
	maxTrackedMapInfoSent  = 256
)

// MapInfoRequestHandler returns the persistent map texture and fixed decorations requested by a client.
type MapInfoRequestHandler struct {
	mu   sync.Mutex
	sent map[int64]time.Time
}

func (h *MapInfoRequestHandler) Handle(p proto.Packet, s *Session, tx *world.Tx, c Controllable) error {
	request := p.(*mc.MapInfoRequestPacket)
	now := time.Now()
	h.mu.Lock()
	if last, alreadySent := h.sent[request.MapID]; alreadySent && now.Sub(last) < mapInfoRequestCooldown {
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()
	if !holdsMap(tx, c, request.MapID) && !nearbyMapFrame(s, tx, c, request.MapID) {
		return nil
	}
	h.mu.Lock()
	if last, alreadySent := h.sent[request.MapID]; alreadySent && now.Sub(last) < mapInfoRequestCooldown {
		h.mu.Unlock()
		return nil
	}
	if h.sent == nil {
		h.sent = make(map[int64]time.Time)
	}
	if _, alreadySent := h.sent[request.MapID]; !alreadySent && len(h.sent) >= maxTrackedMapInfoSent {
		for id, ts := range h.sent {
			if now.Sub(ts) >= mapInfoRequestCooldown {
				delete(h.sent, id)
			}
		}
		if len(h.sent) >= maxTrackedMapInfoSent {
			clear(h.sent)
		}
	}
	h.sent[request.MapID] = now
	h.mu.Unlock()

	data, err := c.ExploreMap(request.MapID)
	if err != nil {
		return fmt.Errorf("update map %d: %w", request.MapID, err)
	}
	data.ForceFullTexture = true
	return s.ViewMapData(data)
}

func resolveMapID(tx *world.Tx, nativeID int64, hasNativeID bool, canonicalID int32, hasCanonicalID bool) (int64, bool) {
	if hasNativeID {
		return nativeID, true
	}
	if !hasCanonicalID || tx == nil {
		return 0, false
	}
	id, err := tx.World().MapIDByCanonicalID(canonicalID)
	if err != nil {
		return 0, false
	}
	return id, true
}

func nearbyMapFrame(s *Session, tx *world.Tx, c Controllable, mapID int64) bool {
	if tx == nil {
		return false
	}
	playerPos := c.Position()
	maxDist := float64(max(int(s.chunkRadius.Load()), 4)*16 + 32)
	maxDistSq := maxDist * maxDist
	var found bool
	tx.Maps().ForEachFrame(func(pos cube.Pos, frame world.MapFrameInfo) {
		if found {
			return
		}
		id, ok := resolveMapID(tx, frame.NativeID, frame.HasNativeID, frame.CanonicalID, frame.HasCanonicalID)
		if !ok || id != mapID {
			return
		}
		if pos.Vec3Centre().Sub(playerPos).LenSqr() <= maxDistSq {
			found = true
		}
	})
	return found
}

func holdsMap(tx *world.Tx, c Controllable, mapID int64) bool {
	hasMap := func(stack item.Stack) bool {
		m, ok := stack.Item().(item.FilledMap)
		if !ok {
			return false
		}
		id, ok := resolveMapID(tx, m.NativeID, m.HasNativeID, m.CanonicalID, m.HasCanonicalID)
		return ok && id == mapID
	}
	mainHand, offHand := c.HeldItems()
	if hasMap(mainHand) || hasMap(offHand) {
		return true
	}
	_, ok := c.Inventory().FirstFunc(hasMap)
	return ok
}

// ViewMapData sends a texture update, tracked objects and fixed decorations to a client.
func (s *Session) ViewMapData(data world.MapData) error {
	if data.Dimension < 0 || data.Dimension > 255 {
		return fmt.Errorf("map %d dimension %d cannot be represented by Bedrock", data.ID, data.Dimension)
	}
	includeFull := data.ForceFullTexture || data.ColorsChanged && data.PixelPatch == nil
	includePatch := !includeFull && data.PixelPatch != nil
	var pixels []color.RGBA
	if includeFull {
		pixels = make([]color.RGBA, len(data.Colors))
		if len(data.NativeColors) == len(data.Colors)*4 {
			for i := range pixels {
				pixels[i] = color.RGBA{R: data.NativeColors[i*4], G: data.NativeColors[i*4+1], B: data.NativeColors[i*4+2], A: data.NativeColors[i*4+3]}
			}
		} else {
			for i, packed := range data.Colors {
				pixels[i] = world.MapColourRGBA(packed)
			}
		}
	} else if includePatch {
		pixels = make([]color.RGBA, len(data.PixelPatch.Colors))
		for i, packed := range data.PixelPatch.Colors {
			pixels[i] = world.MapColourRGBA(packed)
		}
	}
	decorations := make([]mc.MapDecoration, len(data.Decorations))
	for i, d := range data.Decorations {
		decorations[i] = mc.MapDecoration{Type: d.Type, Rotation: d.Rotation, X: byte(d.X), Y: byte(d.Z), Label: d.Label, Colour: toColour(color.RGBA{A: 0xff})}
	}
	trackedObjects := make([]mc.MapTrackedObject, 0, len(data.TrackedObjects))
	for _, object := range data.TrackedObjects {
		if object.Entity != nil {
			if id := s.handleRuntimeID(object.Entity); id != 0 {
				trackedObjects = append(trackedObjects, mc.MapTrackedObject{
					Type: mc.MapObjectTypeEntity, EntityUniqueID: proto.Some(s.handleUniqueID(object.Entity)),
				})
			}
		} else if object.Block != nil {
			pos := *object.Block
			trackedObjects = append(trackedObjects, mc.MapTrackedObject{
				Type:          mc.MapObjectTypeBlock,
				BlockPosition: proto.Some([3]int32{int32(pos[0]), int32(pos[1]), int32(pos[2])}),
			})
		}
	}
	pk := &mc.ClientBoundMapItemDataPacket{
		MapID:          data.ID,
		Dimension:      byte(data.Dimension),
		LockedMap:      data.Locked,
		Origin:         mc.BlockPos{int32(data.CenterX), 0, int32(data.CenterZ)},
		TrackedObjects: proto.Some(trackedObjects),
		Scale:          proto.Some(data.Scale),
		Decorations:    proto.Some(decorations),
	}
	if includeFull || includePatch {
		x, y, width, height := 0, 0, 128, 128
		if includePatch {
			x, y = data.PixelPatch.X, data.PixelPatch.Y
			width, height = data.PixelPatch.Width, data.PixelPatch.Height
		}
		pk.Width, pk.Height = proto.Some(int32(width)), proto.Some(int32(height))
		pk.XOffset, pk.YOffset = proto.Some(int32(x)), proto.Some(int32(y))
		pk.Pixels = proto.Some(toColours(pixels))
	}
	s.writePacket(pk)
	return nil
}
