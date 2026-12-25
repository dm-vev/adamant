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
	for e := range tx.Entities() {
		dancer, ok := e.(interface {
			SetJukeboxPlaying(cube.Pos, bool)
		})
		if ok && e.Position().Sub(pos.Vec3Centre()).Len() <= 32 {
			dancer.SetJukeboxPlaying(pos, playing)
		}
	}
}

// ExtractItem ...
func (j Jukebox) ExtractItem(h Hopper, pos cube.Pos, tx *world.Tx) bool {
	if j.Item.Empty() {
		return false
	}
	_, err := h.inventory.AddItem(j.Item.Grow(-j.Item.Count() + 1))
	if err != nil {
		return false
	}
	j.Item = item.Stack{}
	j.ticksSinceSongStarted = 0
	j.stopped = false
	tx.SetBlock(pos, j, nil)
	notifyComparatorUpdate(pos, tx)
	tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
	updateJukeboxDancers(tx, pos, false)
	return true
}

// Tick advances playback of the current disc and drives Deep Freeze playlist
// mode when a single chest, trapped chest, or copper chest is directly above.
func (j Jukebox) Tick(_ int64, pos cube.Pos, tx *world.Tx) {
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
	if j.ticksSinceSongStarted >= lengthTicks+jukeboxSongEndPaddingTicks {
		tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		updateJukeboxDancers(tx, pos, false)
		if j.playlistModeActive(pos, tx) {
			j.tryToAdvancePlaylist(pos, tx, true)
			return
		}
		j.stopped = true
		tx.SetBlockEntity(pos, j)
		return
	}
	j.ticksSinceSongStarted++
	tx.SetBlockEntity(pos, j)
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
	if data.paired || data.inventory == nil {
		return nil, false
	}
	c, ok := above.(Container)
	if !ok {
		return nil, false
	}
	inv := c.Inventory(tx, abovePos)
	if inv == nil || inv.Size() == 0 {
		return nil, false
	}
	return inv, true
}

// findNextPlaylistSlot searches inv starting after currentPos and wrapping
// around once to find the next slot containing a music disc.
func findNextPlaylistSlot(inv *inventory.Inventory, currentPos int) (int, bool) {
	size := inv.Size()
	if size <= 0 {
		return -1, false
	}
	if currentPos < -1 {
		currentPos = -1
	} else if currentPos > size {
		currentPos = size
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
	if err := inv.SetItem(slot, previous); err != nil {
		return
	}
	j.Item = nextStack.Grow(1 - nextStack.Count())
	j.playlistPos = slot
	j.hasPlaylistPos = true
	j.ticksSinceSongStarted = 0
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
			dropItem(tx, j.Item, pos.Vec3())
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
		j.stopped = false
		tx.SetBlock(pos, j, nil)
		notifyComparatorUpdate(pos, tx)
		tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
		updateJukeboxDancers(tx, pos, false)
	} else if held, _ := u.HeldItems(); !held.Empty() {
		if m, ok := held.Item().(item.MusicDisc); ok {
			j.Item = held.Grow(1 - held.Count())
			j.ticksSinceSongStarted = 0
			j.stopped = false

			tx.SetBlock(pos, j, nil)
			notifyComparatorUpdate(pos, tx)
			tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscEnd{})
			ctx.SubtractFromCount(1)

			tx.PlaySound(pos.Vec3Centre(), sound.MusicDiscPlay{DiscType: m.DiscType})
			updateJukeboxDancers(tx, pos, true)
			if u, ok := u.(jukeboxUser); ok {
				u.SendJukeboxPopup(fmt.Sprintf("Now playing: %v - %v", m.DiscType.Author(), m.DiscType.DisplayName()))
			}
		}
	}
	return true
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
	if _, ok := s.Item().(item.MusicDisc); ok {
		j.Item = s
	}
	if v, ok := data["ticks_since_song_started"].(int64); ok && v >= 0 {
		j.ticksSinceSongStarted = v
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
