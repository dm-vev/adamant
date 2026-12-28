package block

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const (
	StateClosed = iota
	StateOpening
	StateOpened
	StateClosing
)

// ShulkerBox is a dye-able block that stores items. Unlike other blocks, it keeps its contents when broken.
type ShulkerBox struct {
	transparent
	sourceWaterDisplacer
	// Type is the type of shulker box of the block.
	Type ShulkerBoxType
	// Facing is the direction that the shulker box is facing.
	Facing cube.Face
	// CustomName is the custom name of the shulker box. This name is displayed when the shulker box is opened, and may
	// include colour codes.
	CustomName string

	inventory *inventory.Inventory
	viewerMu  *sync.RWMutex
	viewers   map[ContainerViewer]struct{}
	// progress is the openness of the shulker box opening or closing. It is a float between 0 and 1.
	progress *atomic.Int32
	// animationStatus is the current openness state of the shulker box (whether its opened, closing, etc.).
	animationStatus *atomic.Int32
}

// NewShulkerBox creates a new initialised shulker box. The inventory is properly initialised.
func NewShulkerBox() ShulkerBox {
	s := ShulkerBox{
		viewerMu:        new(sync.RWMutex),
		viewers:         make(map[ContainerViewer]struct{}, 1),
		progress:        new(atomic.Int32),
		animationStatus: new(atomic.Int32),
	}

	s.inventory = inventory.New(27, func(slot int, _, after item.Stack) {
		s.viewerMu.RLock()
		defer s.viewerMu.RUnlock()
		for viewer := range s.viewers {
			// A shulker box inventory can't store shulker boxes, this is mostly handled by the client.
			if _, ok := after.Item().(ShulkerBox); !ok {
				viewer.ViewSlotChange(slot, after)
			}
		}
	})
	s.inventory.SlotValidatorFunc(func(st item.Stack, _ int) bool {
		_, isShulker := st.Item().(ShulkerBox)
		return !isShulker
	})

	return s
}

func (ShulkerBox) ContainerSize() int { return 27 }

// Model ...
func (s ShulkerBox) Model() world.BlockModel {
	var progress int32
	if s.progress != nil {
		progress = s.progress.Load()
	}
	return model.Shulker{Facing: s.Facing, Progress: progress}
}

// WithName returns the shulker box after applying a specific name to the block.
func (s ShulkerBox) WithName(a ...any) world.Item {
	s.CustomName = strings.TrimSuffix(fmt.Sprintln(a...), "\n")
	return s
}

// AddViewer adds a viewer to the shulker box, so that it is updated whenever the inventory of the shulker box is changed.
func (s ShulkerBox) AddViewer(v ContainerViewer, tx *world.Tx, pos cube.Pos) {
	if s.viewerMu == nil {
		return
	}
	s.viewerMu.Lock()
	shouldOpen := len(s.viewers) == 0
	s.viewers[v] = struct{}{}
	s.viewerMu.Unlock()
	if shouldOpen {
		s.open(tx, pos)
	}
}

// RemoveViewer removes a viewer from the shulker box, so that slot updates in the inventory are no longer sent to it.
func (s ShulkerBox) RemoveViewer(v ContainerViewer, tx *world.Tx, pos cube.Pos) {
	if s.viewerMu == nil {
		return
	}
	s.viewerMu.Lock()
	if len(s.viewers) == 0 {
		s.viewerMu.Unlock()
		return
	}
	delete(s.viewers, v)
	shouldClose := len(s.viewers) == 0
	s.viewerMu.Unlock()
	if shouldClose {
		s.close(tx, pos)
	}
}

// Inventory returns the inventory of the shulker box.
func (s ShulkerBox) Inventory(*world.Tx, cube.Pos) *inventory.Inventory {
	return s.inventory
}

// Activate ...
func (s ShulkerBox) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, _ *item.UseContext) bool {
	if opener, ok := u.(ContainerOpener); ok {
		if d, ok := tx.Block(pos.Side(s.Facing)).(LightDiffuser); ok && d.LightDiffusionLevel() <= 2 {
			opener.OpenBlockContainer(pos, tx)
		}
		return true
	}

	return false
}

// UseOnBlock ...
func (s ShulkerBox) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) (used bool) {
	pos, _, used = firstReplaceable(tx, pos, face, s)
	if !used {
		return
	}
	fresh := NewShulkerBox()
	fresh.Type, fresh.CustomName, fresh.Facing = s.Type, s.CustomName, face
	if s.inventory != nil {
		for slot, it := range s.inventory.Slots() {
			if it.Empty() {
				continue
			}
			_ = fresh.inventory.SetItem(slot, it)
		}
	}
	place(tx, pos, fresh, user, ctx)
	return placed(ctx)
}

// open opens the shulker box, displaying the animation and playing a sound.
func (s ShulkerBox) open(tx *world.Tx, pos cube.Pos) {
	if s.animationStatus == nil || s.progress == nil {
		return
	}
	viewers := tx.Viewers(pos.Vec3())
	for _, v := range viewers {
		v.ViewBlockAction(pos, OpenAction{})
	}
	tx.ReleaseViewers(viewers)
	s.animationStatus.Store(StateOpening)
	tx.PlaySound(pos.Vec3Centre(), sound.ShulkerBoxOpen{})
	tx.ScheduleBlockUpdate(pos, s, 0)
}

// close closes the shulker box, displaying the animation and playing a sound.
func (s ShulkerBox) close(tx *world.Tx, pos cube.Pos) {
	if s.animationStatus == nil || s.progress == nil {
		return
	}
	viewers := tx.Viewers(pos.Vec3())
	for _, v := range viewers {
		v.ViewBlockAction(pos, CloseAction{})
	}
	tx.ReleaseViewers(viewers)
	s.animationStatus.Store(StateClosing)
	tx.ScheduleBlockUpdate(pos, s, 0)
}

// ScheduledTick ...
func (s ShulkerBox) ScheduledTick(pos cube.Pos, tx *world.Tx, _ *rand.Rand) {
	if s.animationStatus == nil || s.progress == nil {
		return
	}
	switch s.animationStatus.Load() {
	case StateClosed:
		s.progress.Store(0)
	case StateOpening:
		s.progress.Add(1)
		s.pushEntities(pos, tx)
		if s.progress.Load() >= 10 {
			s.progress.Store(10)
			s.animationStatus.Store(StateOpened)
		}
		tx.ScheduleBlockUpdate(pos, s, 0)
	case StateOpened:
		s.progress.Store(10)
	case StateClosing:
		s.progress.Add(-1)
		if s.progress.Load() <= 0 {
			tx.PlaySound(pos.Vec3Centre(), sound.ShulkerBoxClose{})
			s.progress.Store(0)
			s.animationStatus.Store(StateClosed)
		}
		tx.ScheduleBlockUpdate(pos, s, 0)
	}
}

// BreakInfo ...
func (s ShulkerBox) BreakInfo() BreakInfo {
	return newBreakInfo(2, alwaysHarvestable, pickaxeEffective, func(item.Tool, []item.Enchantment) []item.Stack {
		return []item.Stack{s.itemStackForDrop()}
	}).withBreakHandler(func(pos cube.Pos, tx *world.Tx, _ item.User) {
		if s.inventory != nil {
			s.inventory.Clear()
		}
		if s.viewerMu != nil {
			s.viewerMu.Lock()
			hasViewers := len(s.viewers) != 0
			clear(s.viewers)
			s.viewerMu.Unlock()
			if hasViewers && tx != nil {
				viewers := tx.Viewers(pos.Vec3())
				for _, v := range viewers {
					v.ViewBlockAction(pos, CloseAction{})
				}
				tx.ReleaseViewers(viewers)
			}
		}
	})
}

// CreativeDrops ports ShulkerBoxBlock.playerWillDestroy: a shulker box a
// creative player breaks drops with its contents, unless it is empty.
func (s ShulkerBox) CreativeDrops() []item.Stack {
	if s.inventory == nil || s.inventory.Empty() {
		return nil
	}
	return []item.Stack{s.itemStackForDrop()}
}

// itemStackForDrop returns an item stack representing the shulker box when it is
// dropped. The inventory contents are copied so that the resulting stack does not
// share the same inventory instance as the block in the world.
func (s ShulkerBox) itemStackForDrop() item.Stack {
	drop := NewShulkerBox()
	drop.Type, drop.Facing, drop.CustomName = s.Type, s.Facing, s.CustomName

	if s.inventory != nil {
		for slot, it := range s.inventory.Slots() {
			if it.Empty() {
				continue
			}
			_ = drop.inventory.SetItem(slot, it)
		}
	}

	return item.NewStack(drop, 1)
}

// pushEntities pushes all entities touching the shulker box lid during opening.
func (s ShulkerBox) pushEntities(pos cube.Pos, tx *world.Tx) {
	shulkerBBoxes := s.Model().BBox(pos, tx)
	if len(shulkerBBoxes) == 0 {
		return
	}
	searchBox := shulkerBBoxes[0].Translate(pos.Vec3()).Grow(0.35)
	for e := range tx.EntitiesWithin(searchBox) {
		s.push(pos, tx, e)
	}
}

// push pushes entities when the shulker box lid is opening.
func (s ShulkerBox) push(pos cube.Pos, tx *world.Tx, e world.Entity) {
	if s.animationStatus.Load() != StateOpening {
		return
	}
	mover, ok := e.(interface {
		Displace(deltaPos mgl64.Vec3)
	})
	if !ok {
		return
	}
	shulkerBBoxes := s.Model().BBox(pos, tx)
	if len(shulkerBBoxes) == 0 {
		return
	}
	shulkerBBox := shulkerBBoxes[0].Translate(pos.Vec3())
	entityBBox := e.H().Type().BBox(e).Translate(e.Position())
	if !shulkerBBox.IntersectsWith(entityBBox) {
		return
	}

	// Move the entity out along the lid's facing axis by the penetration depth
	// between the shulker lid box and the entity box.
	delta := shulkerPushDelta(s.Facing, shulkerBBox, entityBBox)
	if delta != (mgl64.Vec3{}) {
		mover.Displace(delta)
	}
}

func shulkerPushDelta(facing cube.Face, shulkerBBox, entityBBox cube.BBox) (delta mgl64.Vec3) {
	switch facing {
	case cube.FaceDown:
		delta[1] = shulkerBBox.Min().Y() - entityBBox.Max().Y()
	case cube.FaceUp:
		delta[1] = shulkerBBox.Max().Y() - entityBBox.Min().Y()
	case cube.FaceEast:
		delta[0] = shulkerBBox.Max().X() - entityBBox.Min().X()
	case cube.FaceWest:
		delta[0] = shulkerBBox.Min().X() - entityBBox.Max().X()
	case cube.FaceSouth:
		delta[2] = shulkerBBox.Max().Z() - entityBBox.Min().Z()
	case cube.FaceNorth:
		delta[2] = shulkerBBox.Min().Z() - entityBBox.Max().Z()
	}
	return delta
}

// MaxCount always returns 1.
func (s ShulkerBox) MaxCount() int {
	return 1
}

// EncodeBlock ...
func (s ShulkerBox) EncodeBlock() (name string, properties map[string]any) {
	return "minecraft:" + s.Type.String(), nil
}

// WithCanonicalState applies Java shulker state without discarding stored
// inventory, custom name, or actor lifecycle state.
func (s ShulkerBox) WithCanonicalState(name string, properties map[string]any) (world.Block, error) {
	name = strings.TrimPrefix(name, "minecraft:")
	colourName := strings.TrimSuffix(name, "_shulker_box")
	if name == "shulker_box" {
		colourName = ""
	} else if colourName == name {
		return nil, fmt.Errorf("java shulker box: incompatible state %q", name)
	}
	if colourName == "" {
		s.Type = NormalShulkerBox()
	} else {
		colourID, ok := actorColourIDs[colourName]
		if !ok {
			return nil, fmt.Errorf("java shulker box: unsupported colour in %q", name)
		}
		s.Type = ShulkerBoxTypes()[int(colourID)+1]
	}
	facing, err := actorString(properties, "facing", "up")
	if err != nil {
		return nil, fmt.Errorf("java shulker box: %w", err)
	}
	switch facing {
	case "down":
		s.Facing = cube.FaceDown
	case "up":
		s.Facing = cube.FaceUp
	case "north":
		s.Facing = cube.FaceNorth
	case "south":
		s.Facing = cube.FaceSouth
	case "west":
		s.Facing = cube.FaceWest
	case "east":
		s.Facing = cube.FaceEast
	default:
		return nil, fmt.Errorf("java shulker box: invalid facing %q", facing)
	}
	if s.inventory == nil {
		typ, facing, customName := s.Type, s.Facing, s.CustomName
		s = NewShulkerBox()
		s.Type, s.Facing, s.CustomName = typ, facing, customName
	}
	return s, nil
}

// EncodeItem ...
func (s ShulkerBox) EncodeItem() (id string, meta int16) {
	return "minecraft:" + s.Type.String(), 0
}

// DecodeNBT ...
func (s ShulkerBox) DecodeNBT(data map[string]any) any {
	typ := s.Type
	//noinspection GoAssignmentToReceiver
	s = NewShulkerBox()
	s.Type = typ
	rawItems := nbtconv.Slice(data, "Items")
	filtered := make([]any, 0, len(rawItems))
	for _, entry := range rawItems {
		m, ok := entry.(map[string]any)
		if !ok || isShulkerBoxItemNBT(m) {
			continue
		}
		filtered = append(filtered, m)
	}
	nbtconv.InvFromNBT(s.inventory, filtered, data)
	for slot := range s.inventory.Size() {
		if st, err := s.inventory.Item(slot); err == nil {
			if _, isShulker := st.Item().(ShulkerBox); isShulker {
				_ = s.inventory.SetItem(slot, item.Stack{})
			}
		}
	}
	// A shulker box without a facing, as /setblock places one, opens upwards.
	s.Facing = cube.FaceUp
	if facing, ok := nbtconv.Integer(data, "facing"); ok && facing >= 0 && facing <= 5 {
		s.Facing = cube.Face(facing)
	}
	s.CustomName = nbtconv.String(data, "CustomName")
	return s
}

func isShulkerBoxItemNBT(m map[string]any) bool {
	if name, _ := m["Name"].(string); strings.HasSuffix(name, "shulker_box") {
		return true
	}
	if blk, ok := m["Block"].(map[string]any); ok {
		if name, _ := blk["name"].(string); strings.HasSuffix(name, "shulker_box") {
			return true
		}
	}
	return false
}

// EncodeNBT ..
func (s ShulkerBox) EncodeNBT() map[string]any {
	if s.inventory == nil {
		typ, facing, customName := s.Type, s.Facing, s.CustomName
		//noinspection GoAssignmentToReceiver
		s = NewShulkerBox()
		s.Type, s.Facing, s.CustomName = typ, facing, customName
	}

	m := map[string]any{
		"Items":    nbtconv.InvToNBT(s.inventory),
		"id":       "ShulkerBox",
		"facing":   uint8(s.Facing),
		"Findable": uint8(0),
	}
	if s.CustomName != "" {
		m["CustomName"] = s.CustomName
	}
	return m
}

// allShulkerBoxes ...e
func allShulkerBoxes() (shulkerboxes []world.Block) {
	for _, t := range ShulkerBoxTypes() {
		shulkerboxes = append(shulkerboxes, ShulkerBox{Type: t})
	}

	return
}
