package block

import (
	"fmt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

const jukeboxSongEndPaddingTicks = 20

// Jukebox is a block used to play music discs.
type Jukebox struct {
	solid
	bass

	// Item is the music disc played by the jukebox.
	Item item.Stack

	ticksSinceSongStarted int64
	startTick             int64
	hasStartTick          bool
	playlistPos           int
	hasPlaylistPos        bool
	stopped               bool
}

var _ world.TickerBlock = Jukebox{}

// InsertItem ...
func (j Jukebox) InsertItem(h Hopper, pos cube.Pos, tx *world.Tx) bool {
	if !j.Item.Empty() {
		return false
	}

	for sourceSlot, sourceStack := range h.inventory.Slots() {
		if sourceStack.Empty() {
			continue
		}

		if m, ok := sourceStack.Item().(item.MusicDisc); ok {
			j.Item = sourceStack.Grow(1 - sourceStack.Count())
			j.ticksSinceSongStarted = 0
			j.startTick = 0
			j.hasStartTick = false
			j.stopped = false
			tx.SetBlock(pos, j, nil)
			notifyComparatorUpdate(pos, tx)
			_ = h.inventory.SetItem(sourceSlot, sourceStack.Grow(-1))
			tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscPlay{DiscType: m.DiscType})
			updateJukeboxDancers(tx, pos, true)
			return true
		}
	}

	return false
}
func updateJukeboxDancers(tx *world.Tx, pos cube.Pos, playing bool) {
	centre := pos.Vec3Centre()
	box := cube.Box(-32, -32, -32, 32, 32, 32).Translate(centre)
	for e := range tx.EntitiesWithin(box) {
		dancer, ok := e.(interface {
			SetJukeboxPlaying(cube.Pos, bool)
		})
		if ok && e.Position().Sub(centre).Len() <= 32 {
			dancer.SetJukeboxPlaying(pos, playing)
		}
	}
}

// isPlaying reports whether the jukebox currently has an unfinished disc playing.
func (j Jukebox) isPlaying() bool {
	d, hasDisc := j.Disc()
	if !hasDisc || j.stopped {
		return false
	}
	lengthTicks, ok := jukeboxSongLengthTicks(d)
	if !ok {
		return false
	}
	return j.ticksSinceSongStarted < lengthTicks+jukeboxSongEndPaddingTicks
}

// ExtractItem ...
func (j Jukebox) ExtractItem(h Hopper, pos cube.Pos, tx *world.Tx) bool {
	if j.Item.Empty() || j.isPlaying() {
		return false
	}
	_, err := h.inventory.AddItemInSlotOrder(j.Item.Grow(1 - j.Item.Count()))
	if err != nil {
		return false
	}
	j.Item = j.Item.Grow(-1)
	if j.Item.Empty() {
		j.ticksSinceSongStarted = 0
		j.startTick = 0
		j.hasStartTick = false
		j.stopped = false
		tx.SetBlock(pos, j, nil)
		notifyComparatorUpdate(pos, tx)
		tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		updateJukeboxDancers(tx, pos, false)
	} else {
		tx.SetBlockEntity(pos, j)
	}
	return true
}

// Tick advances playback of the current disc and drives Deep Freeze playlist
// mode when a single chest, trapped chest, or copper chest is directly above.
func (j Jukebox) Tick(currentTick int64, pos cube.Pos, tx *world.Tx) {
	d, hasDisc := j.Disc()
	if !hasDisc {
		j.tryToAdvancePlaylist(pos, tx, false)
		return
	}
	if j.stopped {
		if j.playlistModeActive(pos, tx) {
			j.tryToAdvancePlaylist(pos, tx, true)
		}
		return
	}
	lengthTicks, ok := jukeboxSongLengthTicks(d)
	if !ok {
		return
	}
	endTicks := lengthTicks + jukeboxSongEndPaddingTicks
	if j.ticksSinceSongStarted >= endTicks {
		tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		updateJukeboxDancers(tx, pos, false)
		if j.playlistModeActive(pos, tx) {
			j.tryToAdvancePlaylist(pos, tx, true)
			return
		}
		j.stopped = true
		j.startTick = 0
		j.hasStartTick = false
		tx.SetBlockEntity(pos, j)
		return
	}
	if !j.hasStartTick {
		j.startTick = currentTick - j.ticksSinceSongStarted - 1
		j.hasStartTick = true
		elapsed := currentTick - j.startTick
		j.ticksSinceSongStarted = elapsed
		tx.SetBlockEntity(pos, j)
		return
	}
	elapsed := currentTick - j.startTick
	if elapsed >= endTicks || elapsed-j.ticksSinceSongStarted >= 20 {
		j.ticksSinceSongStarted = elapsed
		tx.SetBlockEntity(pos, j)
	}
}

func (j Jukebox) playlistModeActive(pos cube.Pos, tx *world.Tx) bool {
	_, ok := playlistContainerAbove(pos, tx)
	return ok
}

// playlistContainerAbove returns the inventory of a valid Deep Freeze playlist
// container directly above pos (single chest, trapped chest, or copper chest;
// double chests are excluded to match Java 26.4 JukeboxBlockEntity).
func playlistContainerAbove(pos cube.Pos, tx *world.Tx) (*inventory.Inventory, bool) {
	abovePos := pos.Side(cube.FaceUp)
	above := tx.Block(abovePos)
	cb, ok := above.(chestBlock)
	if !ok {
		return nil, false
	}
	data := cb.chestData()
	if data.paired || data.inventory == nil || data.lootTable != "" {
		return nil, false
	}
	if data.inventory.Size() == 0 {
		return nil, false
	}
	return data.inventory, true
}

// findNextPlaylistSlot searches inv starting after currentPos and wrapping
// around once to find the next slot containing a music disc.
func findNextPlaylistSlot(inv *inventory.Inventory, currentPos int) (int, bool) {
	size := inv.Size()
	if size <= 0 {
		return -1, false
	}
	if currentPos < -1 || currentPos >= size {
		currentPos = -1
	}
	for offset := 1; offset <= size; offset++ {
		slot := (currentPos + offset) % size
		s, err := inv.Item(slot)
		if err != nil || s.Empty() {
			continue
		}
		if _, ok := s.Item().(item.MusicDisc); ok {
			return slot, true
		}
	}
	return -1, false
}

func (j Jukebox) tryToAdvancePlaylist(pos cube.Pos, tx *world.Tx, loop bool) {
	inv, ok := playlistContainerAbove(pos, tx)
	if !ok {
		return
	}
	currentPos := -1
	if j.hasPlaylistPos {
		currentPos = j.playlistPos
	}
	nextSlot, found := findNextPlaylistSlot(inv, currentPos)
	if !found {
		if j.hasPlaylistPos {
			j.playlistPos = 0
			j.hasPlaylistPos = false
			if !loop {
				tx.SetBlockEntity(pos, j)
			}
		}
		if loop {
			if d, hasDisc := j.Disc(); hasDisc {
				j.ticksSinceSongStarted = 0
				j.startTick = 0
				j.hasStartTick = false
				j.stopped = false
				tx.SetBlockEntity(pos, j)
				tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscPlay{DiscType: d})
				updateJukeboxDancers(tx, pos, true)
			}
		}
		return
	}
	j.advancePlaylist(pos, tx, inv, nextSlot)
}

func (j Jukebox) advancePlaylist(pos cube.Pos, tx *world.Tx, inv *inventory.Inventory, slot int) {
	nextStack, err := inv.Item(slot)
	if err != nil || nextStack.Empty() {
		return
	}
	m, ok := nextStack.Item().(item.MusicDisc)
	if !ok {
		return
	}
	previous := j.Item
	if nextStack.Count() > 1 {
		rem := nextStack.Grow(-1)
		maxCount := max(1, rem.MaxCount())
		excess := 0
		if rem.Count() > maxCount {
			excess = rem.Count() - maxCount
			rem = rem.Grow(maxCount - rem.Count())
		}
		if err := inv.SetItem(slot, rem); err != nil {
			return
		}
		if excess > 0 {
			one := rem.Grow(1 - rem.Count())
			for range excess {
				if _, err := inv.AddItemInSlotOrder(one); err != nil {
					dropItem(tx, one, pos.Vec3Centre().Add(mgl64.Vec3{0, 1.7, 0}))
				}
			}
		}
		if !previous.Empty() {
			if _, err := inv.AddItemInSlotOrder(previous); err != nil {
				dropItem(tx, previous, pos.Vec3Centre().Add(mgl64.Vec3{0, 1.7, 0}))
			}
		}
		notifyComparatorUpdate(pos.Side(cube.FaceUp), tx)
	} else {
		if err := inv.SetItem(slot, previous); err != nil {
			return
		}
		if previous.Empty() {
			notifyComparatorUpdate(pos.Side(cube.FaceUp), tx)
		}
	}
	j.Item = nextStack.Grow(1 - nextStack.Count())
	j.playlistPos = slot
	j.hasPlaylistPos = true
	j.ticksSinceSongStarted = 0
	j.startTick = 0
	j.hasStartTick = false
	j.stopped = false
	tx.SetBlock(pos, j, nil)
	notifyComparatorUpdate(pos, tx)
	tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscPlay{DiscType: m.DiscType})
	updateJukeboxDancers(tx, pos, true)
}

// jukeboxSongLengthTicks returns the duration in ticks (at 20 TPS) from Java
// 26.4 data/minecraft/jukebox_song/*.json before the 20-tick end padding.
func jukeboxSongLengthTicks(d sound.DiscType) (int64, bool) {
	switch d.Uint8() {
	case sound.Disc11().Uint8():
		return 71 * 20, true
	case sound.Disc13().Uint8(), sound.Disc5().Uint8():
		return 178 * 20, true
	case sound.DiscBlocks().Uint8():
		return 345 * 20, true
	case sound.DiscBounce().Uint8():
		return 234 * 20, true
	case sound.DiscCat().Uint8(), sound.DiscChirp().Uint8():
		return 185 * 20, true
	case sound.DiscCreator().Uint8():
		return 176 * 20, true
	case sound.DiscCreatorMusicBox().Uint8():
		return 73 * 20, true
	case sound.DiscFar().Uint8():
		return 174 * 20, true
	case sound.DiscFlurry().Uint8():
		return 154 * 20, true
	case sound.DiscLavaChicken().Uint8():
		return 134 * 20, true
	case sound.DiscMall().Uint8():
		return 197 * 20, true
	case sound.DiscMellohi().Uint8():
		return 96 * 20, true
	case sound.DiscOtherside().Uint8():
		return 195 * 20, true
	case sound.DiscPigstep().Uint8():
		return 149 * 20, true
	case sound.DiscPrecipice().Uint8():
		return 299 * 20, true
	case sound.DiscRelic().Uint8():
		return 218 * 20, true
	case sound.DiscStal().Uint8():
		return 150 * 20, true
	case sound.DiscStrad().Uint8():
		return 188 * 20, true
	case sound.DiscTears().Uint8():
		return 175 * 20, true
	case sound.DiscWait().Uint8():
		return 238 * 20, true
	case sound.DiscWard().Uint8():
		return 251 * 20, true
	default:
		return 0, false
	}
}

// BreakInfo ...
func (j Jukebox) BreakInfo() BreakInfo {
	return newBreakInfo(2, alwaysHarvestable, axeEffective, oneOf(Jukebox{})).withBlastResistance(6).withBreakHandler(func(pos cube.Pos, tx *world.Tx, u item.User) {
		if _, hasDisc := j.Disc(); hasDisc {
			updateJukeboxDancers(tx, pos, false)
			dropItem(tx, j.Item, pos.Vec3Centre())
			tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		}
	})
}

// jukeboxUser represents an item.User that can use a jukebox.
type jukeboxUser interface {
	item.User
	// SendJukeboxPopup sends a jukebox popup to the item.User.
	SendJukeboxPopup(a ...any)
}

// Activate ...
func (j Jukebox) Activate(pos cube.Pos, _ cube.Face, tx *world.Tx, u item.User, ctx *item.UseContext) bool {
	if _, hasDisc := j.Disc(); hasDisc {
		dropPos := pos.Side(cube.FaceUp).Vec3Middle()
		if j.playlistModeActive(pos, tx) {
			dropPos = pos.Vec3Centre().Add(mgl64.Vec3{0, 1.7, 0})
		}
		dropItem(tx, j.Item, dropPos)

		j.Item = item.Stack{}
		j.ticksSinceSongStarted = 0
		j.startTick = 0
		j.hasStartTick = false
		j.stopped = false
		tx.SetBlock(pos, j, nil)
		notifyComparatorUpdate(pos, tx)
		tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		updateJukeboxDancers(tx, pos, false)
		return true
	} else if u != nil {
		if held, _ := u.HeldItems(); !held.Empty() {
			if m, ok := held.Item().(item.MusicDisc); ok {
				j.Item = held.Grow(1 - held.Count())
				j.ticksSinceSongStarted = 0
				j.startTick = 0
				j.hasStartTick = false
				j.stopped = false

				tx.SetBlock(pos, j, nil)
				notifyComparatorUpdate(pos, tx)
				ctx.SubtractFromCount(1)

				tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscPlay{DiscType: m.DiscType})
				updateJukeboxDancers(tx, pos, true)
				if u, ok := u.(jukeboxUser); ok {
					u.SendJukeboxPopup(fmt.Sprintf("Now playing: %v - %v", m.DiscType.Author(), m.DiscType.DisplayName()))
				}
				return true
			}
		}
	}
	return false
}

// Disc returns the currently playing music disc
func (j Jukebox) Disc() (sound.DiscType, bool) {
	if !j.Item.Empty() {
		if m, ok := j.Item.Item().(item.MusicDisc); ok {
			return m.DiscType, true
		}
	}
	return sound.DiscType{}, false
}

// ComparatorOutput returns the redstone signal output for a comparator.
func (j Jukebox) ComparatorOutput(*world.Tx, cube.Pos) uint8 {
	d, ok := j.Disc()
	if !ok {
		return 0
	}
	switch d.Uint8() {
	case sound.Disc13().Uint8():
		return 1
	case sound.DiscCat().Uint8():
		return 2
	case sound.DiscBlocks().Uint8():
		return 3
	case sound.DiscChirp().Uint8():
		return 4
	case sound.DiscFar().Uint8():
		return 5
	case sound.DiscMall().Uint8():
		return 6
	case sound.DiscMellohi().Uint8(), sound.DiscFlurry().Uint8():
		return 7
	case sound.DiscStal().Uint8(), sound.DiscBounce().Uint8():
		return 8
	case sound.DiscStrad().Uint8(), sound.DiscLavaChicken().Uint8():
		return 9
	case sound.DiscWard().Uint8(), sound.DiscTears().Uint8():
		return 10
	case sound.Disc11().Uint8(), sound.DiscCreatorMusicBox().Uint8():
		return 11
	case sound.DiscWait().Uint8(), sound.DiscCreator().Uint8():
		return 12
	case sound.DiscPigstep().Uint8(), sound.DiscPrecipice().Uint8():
		return 13
	case sound.DiscOtherside().Uint8(), sound.DiscRelic().Uint8():
		return 14
	case sound.Disc5().Uint8():
		return 15
	}
	return 0
}

// EncodeNBT ...
func (j Jukebox) EncodeNBT() map[string]any {
	m := map[string]any{"id": "Jukebox"}
	if _, hasDisc := j.Disc(); hasDisc {
		m["RecordItem"] = item.WriteNBT(j.Item)
		if j.ticksSinceSongStarted > 0 {
			m["ticks_since_song_started"] = j.ticksSinceSongStarted
		}
	}
	if j.hasPlaylistPos {
		m["playlist_position"] = int32(j.playlistPos)
	}
	return m
}

// DecodeNBT ...
func (j Jukebox) DecodeNBT(data map[string]any) any {
	s := item.MapNBT(data, "RecordItem")
	if !s.Empty() {
		if _, ok := s.Item().(item.MusicDisc); ok {
			j.Item = s.Grow(1 - s.Count())
		}
	}
	if v, ok := data["ticks_since_song_started"].(int64); ok && v >= 0 {
		const maxJukeboxTicks int64 = 1 << 30
		if v > maxJukeboxTicks {
			v = maxJukeboxTicks
		}
		j.ticksSinceSongStarted = v
	}
	if d, ok := j.Disc(); ok {
		if lengthTicks, hasLen := jukeboxSongLengthTicks(d); hasLen && j.ticksSinceSongStarted >= lengthTicks+jukeboxSongEndPaddingTicks {
			j.ticksSinceSongStarted = lengthTicks + jukeboxSongEndPaddingTicks
			j.stopped = true
		}
	}
	if v, ok := data["playlist_position"].(int32); ok && v >= 0 {
		j.playlistPos = int(v)
		j.hasPlaylistPos = true
	}
	return j
}

// EncodeItem ...
func (Jukebox) EncodeItem() (name string, meta int16) {
	return "minecraft:jukebox", 0
}

// EncodeBlock ...
func (Jukebox) EncodeBlock() (string, map[string]any) {
	return "minecraft:jukebox", nil
}
