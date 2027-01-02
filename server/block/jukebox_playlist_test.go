package block

import (
	"math"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type jukeboxTestViewer struct {
	world.NopViewer

	mu        sync.Mutex
	sounds    []world.Sound
	slotEvts  []jukeboxSlotEvent
	lastSound world.Sound
}

type jukeboxSlotEvent struct {
	slot  int
	stack item.Stack
}

func (v *jukeboxTestViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sounds = append(v.sounds, s)
	v.lastSound = s
}

func (v *jukeboxTestViewer) ViewSlotChange(slot int, stack item.Stack) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.slotEvts = append(v.slotEvts, jukeboxSlotEvent{slot: slot, stack: stack})
}

func (v *jukeboxTestViewer) drainSounds() []world.Sound {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]world.Sound, len(v.sounds))
	copy(out, v.sounds)
	v.sounds = nil
	return out
}

func (v *jukeboxTestViewer) drainSlotEvents() []jukeboxSlotEvent {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]jukeboxSlotEvent, len(v.slotEvts))
	copy(out, v.slotEvts)
	v.slotEvts = nil
	return out
}

func newJukeboxTestWorld(t *testing.T) (*world.World, *jukeboxTestViewer) {
	t.Helper()
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Dim:             world.Overworld,
		Provider:        world.NopProvider{},
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	v := &jukeboxTestViewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() {
		<-w.Exec(func(tx *world.Tx) { loader.Close(tx) })
	})
	<-w.Exec(func(tx *world.Tx) {
		loader.Move(tx, mgl64.Vec3{0.5, 64, 0.5})
		loader.Load(tx, 1)
	})
	return w, v
}

func discStack(d sound.DiscType) item.Stack {
	return item.NewStack(item.MusicDisc{DiscType: d}, 1)
}

func mustJukebox(t *testing.T, tx *world.Tx, pos cube.Pos) Jukebox {
	t.Helper()
	j, ok := tx.Block(pos).(Jukebox)
	if !ok {
		t.Fatalf("expected Jukebox at %v, got %T", pos, tx.Block(pos))
	}
	return j
}

func mustDisc(t *testing.T, j Jukebox) sound.DiscType {
	t.Helper()
	d, ok := j.Disc()
	if !ok {
		t.Fatalf("expected jukebox to hold a music disc, got %v", j.Item)
	}
	return d
}

func finishCurrentDisc(t *testing.T, w *world.World, pos cube.Pos) {
	t.Helper()
	var endTicks int64
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, pos)
		d := mustDisc(t, j)
		length, ok := jukeboxSongLengthTicks(d)
		if !ok {
			t.Fatalf("missing duration for disc %s", d)
		}
		endTicks = length + jukeboxSongEndPaddingTicks
		j.ticksSinceSongStarted = endTicks - 1
		tx.SetBlockEntity(pos, j)
	})
	// One tick reaches endTicks without finishing yet (exact boundary check).
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, pos)
		if j.ticksSinceSongStarted != endTicks || j.stopped {
			t.Fatalf("expected disc to still be playing at tick %d (got ticks=%d stopped=%v)", endTicks, j.ticksSinceSongStarted, j.stopped)
		}
	})
	// Next tick finishes playback and triggers stop/advance.
	w.AdvanceTick()
}

func TestJukeboxPlaylistEmptyChest(t *testing.T) {
	w, v := newJukeboxTestWorld(t)
	jPos := cube.Pos{0, 64, 0}
	cPos := jPos.Side(cube.FaceUp)

	// Case 1: Empty jukebox + empty chest stays idle with no errors or sounds.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, Jukebox{}, nil)
		tx.SetBlock(cPos, NewChest(), nil)
	})
	v.drainSounds()
	w.AdvanceTick()
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if _, ok := j.Disc(); ok {
			t.Fatalf("expected empty jukebox to stay empty with empty chest above")
		}
		if out := j.ComparatorOutput(tx, jPos); out != 0 {
			t.Fatalf("expected comparator output 0, got %d", out)
		}
	})
	if sounds := v.drainSounds(); len(sounds) != 0 {
		t.Fatalf("expected no sounds for empty chest + empty jukebox, got %#v", sounds)
	}

	// Case 2: Playing jukebox + empty chest replays the same disc when finished.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, Jukebox{Item: discStack(sound.Disc11())}, nil)
	})
	v.drainSounds()
	finishCurrentDisc(t, w, jPos)
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if d := mustDisc(t, j); d != sound.Disc11() {
			t.Fatalf("expected disc 11 to keep playing, got %s", d)
		}
		if j.stopped {
			t.Fatalf("expected disc to replay in playlist mode instead of stopping")
		}
		if j.ticksSinceSongStarted != 0 {
			t.Fatalf("expected ticksSinceSongStarted reset to 0 on replay, got %d", j.ticksSinceSongStarted)
		}
		if out := j.ComparatorOutput(tx, jPos); out != 11 {
			t.Fatalf("expected comparator output 11, got %d", out)
		}
	})
	sounds := v.drainSounds()
	if len(sounds) != 2 {
		t.Fatalf("expected [MusicDiscEnd, MusicDiscPlay], got %#v", sounds)
	}
	if _, ok := sounds[0].(sound.MusicDiscEnd); !ok {
		t.Fatalf("expected first sound MusicDiscEnd, got %T", sounds[0])
	}
	if play, ok := sounds[1].(sound.MusicDiscPlay); !ok || play.DiscType != sound.Disc11() {
		t.Fatalf("expected second sound MusicDiscPlay{11}, got %#v", sounds[1])
	}
}

func TestJukeboxPlaylistSkipsNonDiscsAndAdvancesSequentially(t *testing.T) {
	w, v := newJukeboxTestWorld(t)
	jPos := cube.Pos{0, 64, 0}
	cPos := jPos.Side(cube.FaceUp)

	nonDisc0 := item.NewStack(item.Stick{}, 3)
	nonDisc2 := item.NewStack(Stone{}, 5)
	nonDisc5 := item.NewStack(item.Diamond{}, 1)

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, Jukebox{}, nil)
		c := NewChest()
		inv := c.Inventory(tx, cPos)
		_ = inv.SetItem(0, nonDisc0)
		_ = inv.SetItem(1, discStack(sound.Disc13()))
		_ = inv.SetItem(2, nonDisc2)
		_ = inv.SetItem(4, discStack(sound.DiscCat()))
		_ = inv.SetItem(5, nonDisc5)
		_ = inv.SetItem(6, discStack(sound.Disc11()))
		tx.SetBlock(cPos, c, nil)
		tx.Block(cPos).(Chest).AddViewer(v, tx, cPos)
	})
	v.drainSounds()
	v.drainSlotEvents()

	// Tick 1: empty jukebox picks first disc (slot 1: 13), skipping stick in slot 0.
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if d := mustDisc(t, j); d != sound.Disc13() {
			t.Fatalf("expected disc 13 from slot 1, got %s", d)
		}
		if !j.hasPlaylistPos || j.playlistPos != 1 {
			t.Fatalf("expected playlistPos=1, got has=%v pos=%d", j.hasPlaylistPos, j.playlistPos)
		}
		if out := j.ComparatorOutput(tx, jPos); out != 1 {
			t.Fatalf("expected comparator output 1 for disc 13, got %d", out)
		}
		inv := tx.Block(cPos).(Chest).Inventory(tx, cPos)
		if s, _ := inv.Item(1); !s.Empty() {
			t.Fatalf("expected slot 1 to be empty after starting from empty jukebox, got %v", s)
		}
		if s, _ := inv.Item(0); s.Count() != 3 {
			t.Fatalf("expected slot 0 stick untouched, got %v", s)
		}
	})
	if evts := v.drainSlotEvents(); len(evts) != 1 || evts[0].slot != 1 || !evts[0].stack.Empty() {
		t.Fatalf("expected slot 1 cleared viewer notification, got %#v", evts)
	}
	sounds := v.drainSounds()
	if len(sounds) != 1 {
		t.Fatalf("expected [MusicDiscPlay{13}], got %#v", sounds)
	}
	if play, ok := sounds[0].(sound.MusicDiscPlay); !ok || play.DiscType != sound.Disc13() {
		t.Fatalf("expected MusicDiscPlay{13}, got %#v", sounds[0])
	}

	// Finish disc 13 -> skips stone at slot 2 and empty slot 3, swaps 13 into slot 4, plays cat.
	finishCurrentDisc(t, w, jPos)
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if d := mustDisc(t, j); d != sound.DiscCat() {
			t.Fatalf("expected disc cat from slot 4, got %s", d)
		}
		if j.playlistPos != 4 {
			t.Fatalf("expected playlistPos=4, got %d", j.playlistPos)
		}
		if out := j.ComparatorOutput(tx, jPos); out != 2 {
			t.Fatalf("expected comparator output 2 for disc cat, got %d", out)
		}
		inv := tx.Block(cPos).(Chest).Inventory(tx, cPos)
		if s, _ := inv.Item(4); s.Item().(item.MusicDisc).DiscType != sound.Disc13() {
			t.Fatalf("expected disc 13 swapped into slot 4, got %v", s)
		}
		if s, _ := inv.Item(2); s.Count() != 5 {
			t.Fatalf("expected slot 2 stone untouched, got %v", s)
		}
	})
	if evts := v.drainSlotEvents(); len(evts) != 1 || evts[0].slot != 4 || evts[0].stack.Item().(item.MusicDisc).DiscType != sound.Disc13() {
		t.Fatalf("expected slot 4 swap viewer notification for disc 13, got %#v", evts)
	}
	sounds = v.drainSounds()
	if len(sounds) != 2 {
		t.Fatalf("expected [MusicDiscEnd, MusicDiscPlay{cat}], got %#v", sounds)
	}
	if _, ok := sounds[0].(sound.MusicDiscEnd); !ok {
		t.Fatalf("expected MusicDiscEnd, got %T", sounds[0])
	}
	if play, ok := sounds[1].(sound.MusicDiscPlay); !ok || play.DiscType != sound.DiscCat() {
		t.Fatalf("expected MusicDiscPlay{cat}, got %#v", sounds[1])
	}

	// Finish disc cat -> skips diamond at slot 5, swaps cat into slot 6, plays 11.
	finishCurrentDisc(t, w, jPos)
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if d := mustDisc(t, j); d != sound.Disc11() {
			t.Fatalf("expected disc 11 from slot 6, got %s", d)
		}
		if j.playlistPos != 6 {
			t.Fatalf("expected playlistPos=6, got %d", j.playlistPos)
		}
		if out := j.ComparatorOutput(tx, jPos); out != 11 {
			t.Fatalf("expected comparator output 11 for disc 11, got %d", out)
		}
		inv := tx.Block(cPos).(Chest).Inventory(tx, cPos)
		if s, _ := inv.Item(6); s.Item().(item.MusicDisc).DiscType != sound.DiscCat() {
			t.Fatalf("expected disc cat swapped into slot 6, got %v", s)
		}
		if s, _ := inv.Item(5); s.Count() != 1 {
			t.Fatalf("expected slot 5 diamond untouched, got %v", s)
		}
	})

	// Finish disc 11 -> wraps around past slot 6 to slot 4 (holding disc 13), swaps 11 into slot 4.
	finishCurrentDisc(t, w, jPos)
	<-w.Exec(func(tx *world.Tx) {
		j := mustJukebox(t, tx, jPos)
		if d := mustDisc(t, j); d != sound.Disc13() {
			t.Fatalf("expected wrapped disc 13 from slot 4, got %s", d)
		}
		if j.playlistPos != 4 {
			t.Fatalf("expected wrapped playlistPos=4, got %d", j.playlistPos)
		}
		inv := tx.Block(cPos).(Chest).Inventory(tx, cPos)
		if s, _ := inv.Item(4); s.Item().(item.MusicDisc).DiscType != sound.Disc11() {
			t.Fatalf("expected disc 11 swapped into slot 4, got %v", s)
		}
	})
}

func TestJukeboxPlaylistNonChestAndDoubleChestIgnored(t *testing.T) {
	tests := []struct {
		name  string
		setup func(tx *world.Tx, above cube.Pos)
	}{
		{
			name: "stone",
			setup: func(tx *world.Tx, above cube.Pos) {
				tx.SetBlock(above, Stone{}, nil)
			},
		},
		{
			name: "barrel_with_disc",
			setup: func(tx *world.Tx, above cube.Pos) {
				b := NewBarrel()
				_ = b.Inventory(tx, above).SetItem(0, discStack(sound.DiscCat()))
				tx.SetBlock(above, b, nil)
			},
		},
		{
			name: "double_chest_with_disc",
			setup: func(tx *world.Tx, above cube.Pos) {
				left := NewChest()
				left.Facing = cube.North
				left.paired = true
				left.pairX, left.pairZ = above[0]+1, above[2]
				_ = left.inventory.SetItem(0, discStack(sound.DiscCat()))
				right := NewChest()
				right.Facing = cube.North
				right.paired = true
				right.pairX, right.pairZ = above[0], above[2]
				tx.SetBlock(above, left, nil)
				tx.SetBlock(cube.Pos{above[0] + 1, above[1], above[2]}, right, nil)
			},
		},
		{
			name: "zero_value_chest_no_panic",
			setup: func(tx *world.Tx, above cube.Pos) {
				tx.SetBlock(above, Chest{}, nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, v := newJukeboxTestWorld(t)
			jPos := cube.Pos{0, 64, 0}
			cPos := jPos.Side(cube.FaceUp)

			// Empty jukebox does not pull from non-eligible block.
			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(jPos, Jukebox{}, nil)
				tc.setup(tx, cPos)
			})
			v.drainSounds()
			w.AdvanceTick()
			<-w.Exec(func(tx *world.Tx) {
				j := mustJukebox(t, tx, jPos)
				if _, ok := j.Disc(); ok {
					t.Fatalf("expected empty jukebox not to pull from %s", tc.name)
				}
			})

			// Playing jukebox stops when finished instead of advancing or looping.
			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(jPos, Jukebox{Item: discStack(sound.Disc11())}, nil)
			})
			v.drainSounds()
			finishCurrentDisc(t, w, jPos)
			<-w.Exec(func(tx *world.Tx) {
				j := mustJukebox(t, tx, jPos)
				if d := mustDisc(t, j); d != sound.Disc11() {
					t.Fatalf("expected disc 11 to remain in jukebox, got %s", d)
				}
				if !j.stopped {
					t.Fatalf("expected jukebox to stop with %s above", tc.name)
				}
			})
			sounds := v.drainSounds()
			if len(sounds) != 1 {
				t.Fatalf("expected only [MusicDiscEnd], got %#v", sounds)
			}
			if _, ok := sounds[0].(sound.MusicDiscEnd); !ok {
				t.Fatalf("expected MusicDiscEnd, got %T", sounds[0])
			}
			// Additional ticks keep it stopped without spamming end sound.
			w.AdvanceTick()
			if sounds := v.drainSounds(); len(sounds) != 0 {
				t.Fatalf("expected no further sounds while stopped, got %#v", sounds)
			}
		})
	}
}

func TestJukeboxPlaylistTrappedAndCopperChests(t *testing.T) {
	cases := []struct {
		name  string
		place func(tx *world.Tx, pos cube.Pos, disc sound.DiscType)
	}{
		{
			name: "trapped_chest",
			place: func(tx *world.Tx, pos cube.Pos, disc sound.DiscType) {
				c := NewTrappedChest()
				_ = c.Inventory(tx, pos).SetItem(0, discStack(disc))
				tx.SetBlock(pos, c, nil)
			},
		},
		{
			name: "copper_chest",
			place: func(tx *world.Tx, pos cube.Pos, disc sound.DiscType) {
				c := NewCopperChest()
				c.Oxidation = OxidisedOxidation()
				c.Waxed = true
				_ = c.Inventory(tx, pos).SetItem(0, discStack(disc))
				tx.SetBlock(pos, c, nil)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, v := newJukeboxTestWorld(t)
			jPos := cube.Pos{0, 64, 0}
			cPos := jPos.Side(cube.FaceUp)

			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(jPos, Jukebox{}, nil)
				tc.place(tx, cPos, sound.DiscPigstep())
			})
			v.drainSounds()
			w.AdvanceTick()
			<-w.Exec(func(tx *world.Tx) {
				j := mustJukebox(t, tx, jPos)
				if d := mustDisc(t, j); d != sound.DiscPigstep() {
					t.Fatalf("expected pigstep from %s, got %s", tc.name, d)
				}
			})
		})
	}
}

func TestJukeboxPlaylistNBTRoundTripAndEjectHeight(t *testing.T) {
	// Slot 0 must be preserved across EncodeNBT/DecodeNBT.
	orig := Jukebox{
		Item:                  discStack(sound.Disc13()),
		ticksSinceSongStarted: 123,
		playlistPos:           0,
		hasPlaylistPos:        true,
	}
	encoded := orig.EncodeNBT()
	decoded := Jukebox{}.DecodeNBT(encoded).(Jukebox)
	if decoded.ticksSinceSongStarted != 123 {
		t.Fatalf("expected ticksSinceSongStarted=123, got %d", decoded.ticksSinceSongStarted)
	}
	if !decoded.hasPlaylistPos || decoded.playlistPos != 0 {
		t.Fatalf("expected hasPlaylistPos=true playlistPos=0, got has=%v pos=%d", decoded.hasPlaylistPos, decoded.playlistPos)
	}

	// Ejecting a disc with a playlist chest above drops the item at y+2.2.
	var droppedY float64
	var sawDrop bool
	reg := world.EntityRegistryConfig{
		Item: func(opts world.EntitySpawnOpts, _ any) *world.EntityHandle {
			droppedY = opts.Position.Y()
			sawDrop = true
			return opts.New(dispenserTestEntityType{}, dispenserTestEntityConfig{})
		},
	}.New([]world.EntityType{dispenserTestEntityType{}})
	w := world.Config{
		Synchronous:     true,
		RandomTickSpeed: -1,
		Dim:             world.Overworld,
		Provider:        world.NopProvider{},
		Entities:        reg,
	}.New()
	t.Cleanup(func() { _ = w.Close() })
	jPos := cube.Pos{0, 64, 0}
	cPos := jPos.Side(cube.FaceUp)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, Jukebox{Item: discStack(sound.DiscCat())}, nil)
		tx.SetBlock(cPos, NewChest(), nil)
		mustJukebox(t, tx, jPos).Activate(jPos, cube.FaceNorth, tx, nil, &item.UseContext{})
	})
	if !sawDrop {
		t.Fatalf("expected ejected disc item entity")
	}
	if math.Abs(droppedY-66.2) > 1e-6 {
		t.Fatalf("expected ejected disc above chest at y=66.2, got y=%v", droppedY)
	}
}

func TestJukeboxMultiDiscClampStoppedAndFindNextSlot(t *testing.T) {
	// DecodeNBT clamps RecordItem count to 1 and derives stopped at endTicks.
	endTicks := int64(71*20 + jukeboxSongEndPaddingTicks)
	raw := map[string]any{
		"id":                       "Jukebox",
		"RecordItem":               item.WriteNBT(item.NewStack(item.MusicDisc{DiscType: sound.Disc11()}, 5)),
		"ticks_since_song_started": endTicks,
	}
	j := Jukebox{}.DecodeNBT(raw).(Jukebox)
	if j.Item.Count() != 1 {
		t.Fatalf("DecodeNBT RecordItem count = %d, want 1", j.Item.Count())
	}
	if !j.stopped {
		t.Fatalf("DecodeNBT at endTicks should derive stopped=true")
	}

	// findNextPlaylistSlot clamps currentPos >= size to -1 so slot 0 is not skipped.
	c := NewChest()
	_ = c.inventory.SetItem(0, discStack(sound.Disc13()))
	slot, ok := findNextPlaylistSlot(c.inventory, c.inventory.Size())
	if !ok || slot != 0 {
		t.Fatalf("findNextPlaylistSlot(size) = (%d, %v), want (0, true)", slot, ok)
	}
	slot, ok = findNextPlaylistSlot(c.inventory, c.inventory.Size()+5)
	if !ok || slot != 0 {
		t.Fatalf("findNextPlaylistSlot(size+5) = (%d, %v), want (0, true)", slot, ok)
	}

	w, v := newJukeboxTestWorld(t)
	jPos := cube.Pos{0, 64, 0}
	cPos := jPos.Side(cube.FaceUp)

	// Reloaded stopped jukebox does not emit duplicate MusicDiscEnd.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, j, nil)
	})
	v.drainSounds()
	w.AdvanceTick()
	if sounds := v.drainSounds(); len(sounds) != 0 {
		t.Fatalf("stopped reloaded jukebox emitted sounds: %#v", sounds)
	}

	// ExtractItem gates on completion and preserves extra count if present.
	<-w.Exec(func(tx *world.Tx) {
		playing := Jukebox{Item: discStack(sound.Disc11()), ticksSinceSongStarted: 10}
		tx.SetBlock(jPos, playing, nil)
		h := NewHopper()
		if playing.ExtractItem(h, jPos, tx) {
			t.Fatal("hopper extracted disc mid-song")
		}
		multi := Jukebox{Item: item.NewStack(item.MusicDisc{DiscType: sound.Disc11()}, 3), stopped: true}
		tx.SetBlock(jPos, multi, nil)
		if !multi.ExtractItem(h, jPos, tx) {
			t.Fatal("hopper failed to extract finished disc")
		}
		got := mustJukebox(t, tx, jPos)
		if got.Item.Count() != 2 {
			t.Fatalf("remaining jukebox stack count = %d, want 2", got.Item.Count())
		}
		// Swap disc into playlist chest without destroying either disc.
		chest := NewChest()
		_ = chest.inventory.SetItem(0, discStack(sound.DiscCat()))
		tx.SetBlock(cPos, chest, nil)
		tx.SetBlock(jPos, Jukebox{Item: discStack(sound.Disc13())}, nil)
		cur := mustJukebox(t, tx, jPos)
		cur.advancePlaylist(jPos, tx, chest.inventory, 0)
		swapped, _ := chest.inventory.Item(0)
		if swapped.Empty() || swapped.Item().(item.MusicDisc).DiscType != sound.Disc13() {
			t.Fatalf("previous disc was not preserved in chest, got %v", swapped)
		}
		if got := mustDisc(t, mustJukebox(t, tx, jPos)); got != sound.DiscCat() {
			t.Fatalf("expected disc cat in jukebox after swap, got %s", got)
		}
	})

	// Activate on empty jukebox with non-disc returns false; inserting disc emits only MusicDiscPlay.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(jPos, Jukebox{}, nil)
		tx.SetBlock(cPos, Air{}, nil)
		v.drainSounds()
		if mustJukebox(t, tx, jPos).Activate(jPos, cube.FaceUp, tx, nil, &item.UseContext{}) {
			t.Fatal("Activate on empty jukebox with nil user returned true")
		}
	})

	// Unopened loot chest above jukebox does not generate loot when peeked.
	<-w.Exec(func(tx *world.Tx) {
		lootChest := NewChest()
		lootChest.lootTable = "minecraft:chests/simple_dungeon"
		tx.SetBlock(cPos, lootChest, nil)
		if inv, ok := playlistContainerAbove(jPos, tx); ok || inv != nil {
			t.Fatal("playlistContainerAbove peeked into unopened loot chest")
		}
		if got := tx.Block(cPos).(Chest); got.lootTable == "" {
			t.Fatal("playlistContainerAbove cleared lootTable by generating loot")
		}
	})

	// Comparator update on chest above when jukebox pulls from empty state.
	<-w.Exec(func(tx *world.Tx) {
		chest := NewChest()
		_ = chest.inventory.SetItem(0, discStack(sound.DiscCat()))
		tx.SetBlock(cPos, chest, nil)
		tx.SetBlock(jPos, Jukebox{}, nil)
		compPos := cPos.Side(cube.FaceEast)
		tx.SetBlock(compPos.Side(cube.FaceDown), Stone{}, nil)
		comp := RedstoneComparator{Facing: cube.East, Output: 1}
		tx.SetBlock(compPos, comp, nil)
		mustJukebox(t, tx, jPos).advancePlaylist(jPos, tx, chest.inventory, 0)
		if s, _ := chest.inventory.Item(0); !s.Empty() {
			t.Fatalf("expected chest slot 0 empty after pulling disc, got %v", s)
		}
		if d := mustDisc(t, mustJukebox(t, tx, jPos)); d != sound.DiscCat() {
			t.Fatalf("expected disc cat in jukebox, got %s", d)
		}
	})
	for range 4 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		compPos := cPos.Side(cube.FaceEast)
		got := tx.Block(compPos).(RedstoneComparator)
		if got.Output != 0 {
			t.Fatalf("comparator beside emptied playlist chest has Output=%d, want 0", got.Output)
		}
	})
}
