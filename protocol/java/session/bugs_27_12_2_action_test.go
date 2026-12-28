package session

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFireworkMetadataAttachedAndUnattached(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })

	s := newTestSession(t)
	fw := item.Firework{Duration: 500 * time.Millisecond}

	<-w.Exec(func(tx *world.Tx) {
		owner := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
		s.ent = owner.H()

		attached := tx.AddEntity(entity.NewFireworkAttached(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}, fw, owner))
		entries := s.buildEntityMetadata(attached)

		if e, ok := findMetaEntry(entries, 8); !ok || e.Serializer != v777.SerItemStack {
			t.Fatalf("attached index 8 = (%+v, %v), want SerItemStack", e, ok)
		}
		if e, ok := findMetaEntry(entries, 9); !ok || e.Serializer != v777.SerOptionalUnsignedInt {
			t.Fatalf("attached index 9 = (%+v, %v), want SerOptionalUnsignedInt", e, ok)
		} else if opt, ok := e.Value.(java.Optional[int32]); !ok || !opt.Set || opt.Val != selfEntityID {
			t.Fatalf("attached index 9 value = %#v, want Some(%d)", e.Value, selfEntityID)
		}
		if e, ok := findMetaEntry(entries, 10); !ok || e.Serializer != v777.SerBoolean || e.Value != false {
			t.Fatalf("attached index 10 = (%+v, %v), want SerBoolean false", e, ok)
		}

		unattached := tx.AddEntity(entity.NewFirework(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}}, fw))
		entries = s.buildEntityMetadata(unattached)

		if e, ok := findMetaEntry(entries, 9); !ok || e.Serializer != v777.SerOptionalUnsignedInt {
			t.Fatalf("unattached index 9 = (%+v, %v), want SerOptionalUnsignedInt", e, ok)
		} else if opt, ok := e.Value.(java.Optional[int32]); !ok || opt.Set {
			t.Fatalf("unattached index 9 value = %#v, want None", e.Value)
		}
	})
}

type elytraActionControllable struct {
	stubControllable
	gliding      bool
	sneaking     bool
	startGliding int
	stopGliding  int
}

func (c *elytraActionControllable) Gliding() bool                            { return c.gliding }
func (c *elytraActionControllable) Sneaking() bool                           { return c.sneaking }
func (c *elytraActionControllable) StartSneaking()                           { c.sneaking = true }
func (c *elytraActionControllable) StopSneaking()                            { c.sneaking = false }
func (c *elytraActionControllable) StartGliding()                            { c.startGliding++; c.gliding = true }
func (c *elytraActionControllable) StopGliding()                             { c.stopGliding++; c.gliding = false }
func (c *elytraActionControllable) SteerVehicle(float64, float64, bool) bool { return false }

func TestElytraStartCommandDoesNotToggleOff(t *testing.T) {
	s := newTestSession(t)
	c := &elytraActionControllable{}

	_ = s.handlePlayerCommand(&v777.PlayC2SPlayerCommandPacket{Action: v777.CmdStartFallFlying}, nil, c)
	if c.startGliding != 1 || c.stopGliding != 0 || !c.gliding {
		t.Fatalf("first CmdStartFallFlying: start=%d stop=%d gliding=%v, want 1/0/true", c.startGliding, c.stopGliding, c.gliding)
	}

	_ = s.handlePlayerCommand(&v777.PlayC2SPlayerCommandPacket{Action: v777.CmdStartFallFlying}, nil, c)
	if c.startGliding != 2 || c.stopGliding != 0 || !c.gliding {
		t.Fatalf("second CmdStartFallFlying: start=%d stop=%d gliding=%v, want 2/0/true", c.startGliding, c.stopGliding, c.gliding)
	}
}

func TestElytraShiftRisingEdgeStopsGliding(t *testing.T) {
	s := newTestSession(t)
	c := &elytraActionControllable{gliding: true}

	// Shift rising edge stops gliding.
	_ = s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: v777.InputShift}, nil, c)
	if c.stopGliding != 1 || c.gliding {
		t.Fatalf("shift rising edge: stop=%d gliding=%v, want 1/false", c.stopGliding, c.gliding)
	}

	// Holding shift does not call StopGliding again even if gliding became true again.
	c.gliding = true
	_ = s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: v777.InputShift}, nil, c)
	if c.stopGliding != 1 || !c.gliding {
		t.Fatalf("shift held: stop=%d gliding=%v, want 1/true", c.stopGliding, c.gliding)
	}

	// Releasing and pressing shift again stops gliding.
	_ = s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: 0}, nil, c)
	_ = s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: v777.InputShift}, nil, c)
	if c.stopGliding != 2 || c.gliding {
		t.Fatalf("second shift rising edge: stop=%d gliding=%v, want 2/false", c.stopGliding, c.gliding)
	}
}

type creativeWeaponControllable struct {
	stubControllable
	s                   *Session
	held                item.Stack
	destroyed           []cube.Pos
	aborted             int
	breakingDuringBreak bool
	breakPosDuringBreak cube.Pos
}

func (c *creativeWeaponControllable) GameMode() world.GameMode { return world.GameModeCreative }
func (c *creativeWeaponControllable) CanReach(mgl64.Vec3) bool { return true }
func (c *creativeWeaponControllable) HeldItems() (item.Stack, item.Stack) {
	return c.held, item.Stack{}
}
func (c *creativeWeaponControllable) DestroyBlock(pos cube.Pos) {
	c.breakPosDuringBreak, c.breakingDuringBreak = c.s.breakingAt()
	c.destroyed = append(c.destroyed, pos)
}
func (c *creativeWeaponControllable) AbortBreaking() { c.aborted++ }
func (c *creativeWeaponControllable) FinishBreaking() {
	c.breakPosDuringBreak, c.breakingDuringBreak = c.s.breakingAt()
}

func TestCreativeMaceAndTridentAbortBreaking(t *testing.T) {
	cases := []struct {
		name string
		held item.Stack
	}{
		{name: "sword", held: item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)},
		{name: "mace", held: item.NewStack(item.Mace{}, 1)},
		{name: "trident", held: item.NewStack(item.Trident{}, 1)},
	}
	pos := cube.Pos{4, 64, -2}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSession(t)
			c := &creativeWeaponControllable{s: s, held: tc.held}
			_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
				Action:    v777.ActionStartDestroyBlock,
				Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
				Direction: 1,
				Sequence:  1,
			}, nil, c)
			if c.aborted != 1 || len(c.destroyed) != 0 {
				t.Fatalf("aborted=%d destroyed=%v, want aborted=1 destroyed=[]", c.aborted, c.destroyed)
			}
			if c.s.isBreaking() {
				t.Fatal("s.breaking left true after abort")
			}
		})
	}
}

func TestCreativeBreakAndFinishKeepBreakingStateDuringCall(t *testing.T) {
	pos := cube.Pos{7, 64, 9}
	s := newTestSession(t)
	c := &creativeWeaponControllable{s: s, held: item.NewStack(item.Stick{}, 1)}

	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		Direction: 1,
		Sequence:  2,
	}, nil, c)
	if !c.breakingDuringBreak || c.breakPosDuringBreak != pos {
		t.Fatalf("during DestroyBlock: breaking=%v pos=%v, want true %v", c.breakingDuringBreak, c.breakPosDuringBreak, pos)
	}
	if s.isBreaking() {
		t.Fatal("s.breaking left true after DestroyBlock")
	}

	c.breakingDuringBreak = false
	c.breakPosDuringBreak = cube.Pos{}
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStopDestroyBlock,
		Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		Direction: 1,
		Sequence:  3,
	}, nil, c)
	if !c.breakingDuringBreak || c.breakPosDuringBreak != pos {
		t.Fatalf("during FinishBreaking: breaking=%v pos=%v, want true %v", c.breakingDuringBreak, c.breakPosDuringBreak, pos)
	}
	if s.isBreaking() {
		t.Fatal("s.breaking left true after FinishBreaking")
	}
}
