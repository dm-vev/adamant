package block_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type endPortalSoundViewer struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *endPortalSoundViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

func (v *endPortalSoundViewer) ViewSoundShared(_ mgl64.Vec3, s world.Sound, _ *world.Broadcast) {
	v.sounds = append(v.sounds, s)
}

func TestEndPortalCanonicalAndRuntimeStates(t *testing.T) {
	t.Parallel()
	for _, dir := range cube.Directions() {
		for _, eye := range []bool{false, true} {
			f := block.EndPortalFrame{Facing: dir, Eye: eye}
			rid := world.BlockRuntimeID(f)
			byRID, ok := world.BlockByRuntimeID(rid)
			if !ok {
				t.Fatalf("BlockByRuntimeID(%d) missing for %+v", rid, f)
			}
			gotFrame, ok := byRID.(block.EndPortalFrame)
			if !ok || gotFrame != f {
				t.Fatalf("BlockByRuntimeID(%d) = %#v, want %#v", rid, byRID, f)
			}
			name, props := f.EncodeBlock()
			byName, ok := world.BlockByName(name, props)
			if !ok {
				t.Fatalf("BlockByName(%q, %#v) missing", name, props)
			}
			if got := byName.(block.EndPortalFrame); got != f {
				t.Fatalf("BlockByName(%q, %#v) = %#v, want %#v", name, props, got, f)
			}
			state, err := world.CanonicalStateOf(f)
			if err != nil {
				t.Fatalf("CanonicalStateOf(%+v) error: %v", f, err)
			}
			if state.Name != "minecraft:end_portal_frame" {
				t.Fatalf("CanonicalStateOf(%+v).Name = %q, want minecraft:end_portal_frame", f, state.Name)
			}
			if gotEye, ok := state.Properties["eye"].(bool); !ok || gotEye != eye {
				t.Fatalf("CanonicalStateOf(%+v).Properties[eye] = %#v, want %t", f, state.Properties["eye"], eye)
			}
			if gotFacing, ok := state.Properties["facing"].(string); !ok || gotFacing != dir.String() {
				t.Fatalf("CanonicalStateOf(%+v).Properties[facing] = %#v, want %q", f, state.Properties["facing"], dir.String())
			}
			resolved, err := world.ResolveState(world.DefaultBlockRegistry, state)
			if err != nil {
				t.Fatalf("ResolveState(%+v) error: %v", state, err)
			}
			back, err := world.CanonicalState(world.DefaultBlockRegistry, resolved)
			if err != nil {
				t.Fatalf("CanonicalState(%+v) error: %v", resolved, err)
			}
			if back.Name != state.Name || back.Properties["eye"] != eye || back.Properties["facing"] != dir.String() {
				t.Fatalf("canonical round-trip mismatch for %+v: got %+v", f, back)
			}
		}
	}

	ep := block.EndPortal{}
	epRID := world.BlockRuntimeID(ep)
	if byRID, ok := world.BlockByRuntimeID(epRID); !ok || byRID != ep {
		t.Fatalf("EndPortal BlockByRuntimeID(%d) = %#v, ok=%t", epRID, byRID, ok)
	}
	epState, err := world.CanonicalStateOf(ep)
	if err != nil {
		t.Fatalf("CanonicalStateOf(EndPortal{}) error: %v", err)
	}
	if epState.Name != "minecraft:end_portal" {
		t.Fatalf("CanonicalStateOf(EndPortal{}).Name = %q, want minecraft:end_portal", epState.Name)
	}
}

type endPortalPlacement struct {
	pos cube.Pos
	yaw float64
}

func manualEndPortalPlacements(center cube.Pos) []endPortalPlacement {
	// Standing inside the 3x3 ring looking outward: North (180), East (-90), South (0), West (90).
	offsets := []endPortalPlacement{
		{cube.Pos{-1, 0, -2}, 180}, {cube.Pos{0, 0, -2}, 180}, {cube.Pos{1, 0, -2}, 180},
		{cube.Pos{2, 0, -1}, -90}, {cube.Pos{2, 0, 0}, -90}, {cube.Pos{2, 0, 1}, -90},
		{cube.Pos{1, 0, 2}, 0}, {cube.Pos{0, 0, 2}, 0}, {cube.Pos{-1, 0, 2}, 0},
		{cube.Pos{-2, 0, 1}, 90}, {cube.Pos{-2, 0, 0}, 90}, {cube.Pos{-2, 0, -1}, 90},
	}
	out := make([]endPortalPlacement, len(offsets))
	for i, o := range offsets {
		out[i] = endPortalPlacement{pos: center.Add(o.pos), yaw: o.yaw}
	}
	return out
}

func buildManualEndPortal(t *testing.T, tx *world.Tx, center cube.Pos) ([]endPortalPlacement, *endPortalSoundViewer) {
	t.Helper()
	recorder := &endPortalSoundViewer{}
	loader := world.NewLoader(1, tx.World(), recorder)
	loader.Move(tx, center.Vec3Centre())
	loader.Load(tx, 9)

	placements := manualEndPortalPlacements(center)
	for _, fp := range placements {
		floor := fp.pos.Side(cube.FaceDown)
		tx.SetBlock(floor, block.Stone{}, nil)
		user := &chestTestUser{tx: tx, pos: center.Vec3Centre(), rot: cube.Rotation{fp.yaw, 0}}
		ctx := &item.UseContext{}
		if !(block.EndPortalFrame{}).UseOnBlock(floor, cube.FaceUp, mgl64.Vec3{0.5, 1, 0.5}, tx, user, ctx) {
			t.Fatalf("EndPortalFrame.UseOnBlock failed at %v (yaw=%v)", fp.pos, fp.yaw)
		}
		if ctx.CountSub != 1 {
			t.Fatalf("EndPortalFrame.UseOnBlock at %v subtracted %d, want 1", fp.pos, ctx.CountSub)
		}
	}
	for i, fp := range placements {
		ctx := &item.UseContext{}
		if !(item.EnderEye{}).UseOnBlock(fp.pos, cube.FaceUp, mgl64.Vec3{0.5, 0.8125, 0.5}, tx, nil, ctx) {
			t.Fatalf("EnderEye.UseOnBlock failed at frame %d (%v)", i, fp.pos)
		}
		if ctx.CountSub != 1 {
			t.Fatalf("EnderEye.UseOnBlock at frame %d subtracted %d, want 1", i, ctx.CountSub)
		}
	}
	return placements, recorder
}

func assertEndPortalInterior(t *testing.T, tx *world.Tx, center cube.Pos, wantPortal bool) {
	t.Helper()
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			p := center.Add(cube.Pos{dx, 0, dz})
			_, isPortal := tx.Block(p).(block.EndPortal)
			if isPortal != wantPortal {
				t.Fatalf("block at %v = %T, want EndPortal=%t", p, tx.Block(p), wantPortal)
			}
		}
	}
}

func TestManualEndPortalCreationAndIntegrityBreak(t *testing.T) {
	t.Parallel()
	center := cube.Pos{0, 64, 0}

	t.Run("create_via_use_on_block", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			_, recorder := buildManualEndPortal(t, tx, center)
			assertEndPortalInterior(t, tx, center, true)
			eyeSounds := 0
			createdSounds := 0
			for _, s := range recorder.sounds {
				switch s.(type) {
				case sound.EnderEyePlaced:
					eyeSounds++
				case sound.EndPortalCreated:
					createdSounds++
				}
			}
			if eyeSounds != 12 {
				t.Fatalf("got %d EnderEyePlaced sounds, want 12", eyeSounds)
			}
			if createdSounds != 1 {
				t.Fatalf("got %d EndPortalCreated sounds, want 1", createdSounds)
			}
		})
		w.AdvanceTick()
		<-w.Exec(func(tx *world.Tx) {
			assertEndPortalInterior(t, tx, center, true)
		})
	})

	t.Run("break_any_frame_destroys_portal", func(t *testing.T) {
		for frameIdx := range 12 {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
			<-w.Exec(func(tx *world.Tx) {
				placements, _ := buildManualEndPortal(t, tx, center)
				assertEndPortalInterior(t, tx, center, true)
				tx.SetBlock(placements[frameIdx].pos, nil, nil)
			})
			w.AdvanceTick()
			<-w.Exec(func(tx *world.Tx) {
				assertEndPortalInterior(t, tx, center, false)
			})
			_ = w.Close()
		}
	})

	t.Run("break_any_portal_block_destroys_portal", func(t *testing.T) {
		for dx := -1; dx <= 1; dx++ {
			for dz := -1; dz <= 1; dz++ {
				w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
				target := center.Add(cube.Pos{dx, 0, dz})
				<-w.Exec(func(tx *world.Tx) {
					buildManualEndPortal(t, tx, center)
					assertEndPortalInterior(t, tx, center, true)
					tx.SetBlock(target, nil, nil)
				})
				w.AdvanceTick()
				<-w.Exec(func(tx *world.Tx) {
					assertEndPortalInterior(t, tx, center, false)
				})
				_ = w.Close()
			}
		}
	})
}
