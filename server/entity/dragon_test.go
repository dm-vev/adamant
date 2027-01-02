package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestDragonPatternOrientationOrder(t *testing.T) {
	// A pattern with several matches uses the first one. Pin the order and
	// handedness independently of cube.Faces and the cross product.
	down, up := cube.Pos{0, -1, 0}, cube.Pos{0, 1, 0}
	north, south := cube.Pos{0, 0, -1}, cube.Pos{0, 0, 1}
	west, east := cube.Pos{-1, 0, 0}, cube.Pos{1, 0, 0}
	type axes struct{ right, up, forward cube.Pos }
	want := [...]axes{
		{east, north, down}, {south, east, down}, {west, south, down}, {north, west, down},
		{west, north, up}, {north, east, up}, {east, south, up}, {south, west, up},
		{west, down, north}, {east, up, north}, {down, east, north}, {up, west, north},
		{north, down, east}, {south, up, east}, {up, north, east}, {down, south, east},
		{east, down, south}, {west, up, south}, {up, east, south}, {down, west, south},
		{south, down, west}, {north, up, west}, {down, north, west}, {up, south, west},
	}
	n := 0
	matched := forEachGolemPatternOrientation(func(right, up, forward cube.Pos) bool {
		got := axes{right, up, forward}
		if n >= len(want) || got != want[n] {
			t.Fatalf("unexpected orientation %d: %+v", n, got)
		}
		n++
		return false
	})
	if matched || n != len(want) {
		t.Errorf("visited %d orientations, matched = %t, want 24 and false", n, matched)
	}
}

func TestDragonRotatedExitPortal(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		// Build the pattern facing east with its up axis pointing south.
		origin := cube.Pos{8, 70, 8}
		for _, off := range endPortalBedrockOffsets {
			tx.SetBlock(origin.Add(cube.Pos{off[2], -off[0], -off[1]}), block.Bedrock{}, nil)
		}
		p, ok := findEndPortalPattern(tx, origin, make(map[cube.Pos]bool))
		if !ok || p.block(1, 2, 3) != (cube.Pos{11, 69, 6}) {
			t.Errorf("rotated portal match = %+v, found = %v", p, ok)
		}
	})
}

func TestEnderDragonPartBoxes(t *testing.T) {
	t.Parallel()
	data := world.EntityData{Pos: mgl64.Vec3{10, 20, 30}, Data: enderDragonBehaviourConfig{Phase: dragonHovering}.New()}
	dragon := &enderDragon{Ent: &Ent{data: &data}}
	parts := dragon.PartBoxes()
	want := [8]string{"head", "neck", "body", "tail1", "tail2", "tail3", "wing1", "wing2"}
	for i, part := range parts {
		if part.Name != want[i] {
			t.Fatalf("part %d = %q, want %q", i, part.Name, want[i])
		}
		min, max := part.Box.Min(), part.Box.Max()
		center := min.Add(max).Mul(.5)
		if got, ok := dragon.PartAt(center); !ok || got != part.Name {
			t.Fatalf("PartAt(%v) = %q, %v; want %q, true", center, got, ok, part.Name)
		}
	}
}

func TestDragonNearestPlayerRange(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := mgl64.Vec3{0, 80, 0}
		d := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: pos})).(*enderDragon)
		// Measure range from the search origin passed to dragonNearestPlayer.
		origin := pos.Add(mgl64.Vec3{50, 0, 0})
		for _, tc := range []struct {
			kind            world.EntityType
			distance, limit float64
			want            bool
		}{
			{pushPlayerStubType{}, 20, 20, true},
			{pushPlayerStubType{}, 20.01, 20, false},
			{dragonInvisiblePlayerType{}, 2, 20, true},
			{dragonInvisiblePlayerType{}, 2.01, 20, false},
			{dragonInvisiblePlayerType{}, 2, 1, true},
			{dragonInvisiblePlayerType{}, 48, 20, false},
			{dragonInvisiblePlayerType{}, 48, 0, true},
		} {
			opts := world.EntitySpawnOpts{Position: origin.Add(mgl64.Vec3{tc.distance, 0, 0})}
			p := tx.AddEntity(opts.New(tc.kind, pushStubConfig{state: &pushStubState{mode: world.GameModeSurvival}}))
			got := dragonNearestPlayer(tx, d.Ent, origin, tc.limit, false, nil)
			if (got == p) != tc.want {
				t.Errorf("%T at %g, range %g: selected = %v, want %v", p, tc.distance, tc.limit, got == p, tc.want)
			}
			tx.RemoveEntity(p)
		}
	})
}

type dragonStateViewer struct {
	world.NopViewer
	phases  []int32
	healths []float64
}

func (v *dragonStateViewer) ViewEntityState(e world.Entity) {
	if d, ok := e.(*enderDragon); ok {
		v.phases = append(v.phases, d.DragonPhaseID())
		v.healths = append(v.healths, d.Health())
	}
}

func TestDragonPhaseIDAndStateBroadcast(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &dragonStateViewer{}
	var loader *world.Loader
	<-w.Exec(func(tx *world.Tx) {
		loader = world.NewLoader(2, w, viewer)
		loader.Move(tx, mgl64.Vec3{0.5, 80, 0.5})
		loader.Load(tx, 9)
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Bedrock{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 80, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		if got := dragon.DragonPhaseID(); got != int32(dragonHoldingPattern) {
			t.Fatalf("initial DragonPhaseID = %d, want %d", got, dragonHoldingPattern)
		}

		// Phase transition broadcasts new phase ID.
		dragon.SetPhase(dragonLanding)
		if got := dragon.DragonPhaseID(); got != int32(dragonLanding) {
			t.Fatalf("DragonPhaseID after SetPhase = %d, want %d", got, dragonLanding)
		}
		if len(viewer.phases) != 1 || viewer.phases[0] != int32(dragonLanding) {
			t.Fatalf("ViewEntityState phases after SetPhase = %v, want [%d]", viewer.phases, dragonLanding)
		}

		// Lethal hit on flying dragon clamps health to 1, enters dragonDying, and broadcasts.
		viewer.phases, viewer.healths = nil, nil
		if !dragon.behaviour().reallyHurt(dragon, 500) {
			t.Fatal("reallyHurt returned false")
		}
		if dragon.Health() != 1 || dragon.DragonPhaseID() != int32(dragonDying) {
			t.Fatalf("after lethal hit: health=%v phase=%d, want health=1 phase=%d", dragon.Health(), dragon.DragonPhaseID(), dragonDying)
		}
		if len(viewer.phases) != 1 || viewer.phases[0] != int32(dragonDying) || viewer.healths[0] != 1 {
			t.Fatalf("ViewEntityState after reallyHurt: phases=%v healths=%v, want [%d] [1]", viewer.phases, viewer.healths, dragonDying)
		}

		// tickDying near podium sets health to 0 and broadcasts.
		viewer.phases, viewer.healths = nil, nil
		dragon.data.Pos = mgl64.Vec3{0.5, 64, 0.5}
		dragon.behaviour().tickDying(dragon.Ent, tx)
		if dragon.Health() != 0 {
			t.Fatalf("health after tickDying at podium = %v, want 0", dragon.Health())
		}
		if len(viewer.healths) != 1 || viewer.healths[0] != 0 {
			t.Fatalf("ViewEntityState after tickDying: healths=%v, want [0]", viewer.healths)
		}

		// tickDeath at deathTime == 1 broadcasts entity state.
		viewer.phases, viewer.healths = nil, nil
		dragon.behaviour().tickDeath(dragon.Ent, tx)
		if len(viewer.phases) != 1 || viewer.healths[0] != 0 {
			t.Fatalf("ViewEntityState at deathTime==1: phases=%v healths=%v, want 1 broadcast with health 0", viewer.phases, viewer.healths)
		}
	})
}

func TestDragonFightBossBarUpdates(t *testing.T) {
	w := world.Config{Synchronous: true, Dim: world.End, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		f := tx.DragonFight().(*dragonFight)
		d := f.createDragon(tx)
		viewer := tx.AddEntity(world.EntitySpawnOpts{Position: d.Position()}.New(fakeBossBarType{}, fakeBossBarConfig{})).(*fakeBossBarViewer)
		f.updatePlayers(tx)
		id := f.bar.ID()
		check := func(name string, health float64, sent int) {
			t.Helper()
			f.UpdateDragon(tx, d)
			if f.bar.ID() != id || f.bar.Text().Legacy() != name || f.bar.HealthPercentage() != health || viewer.sent != sent {
				t.Fatalf("got %q at %g after %d sends, want %q at %g after %d sends with the original ID",
					f.bar.Text().Legacy(), f.bar.HealthPercentage(), viewer.sent, name, health, sent)
			}
		}
		check("Ender Dragon", 1, 1)
		d.SetNameTag("§5Dragon")
		check("§5Dragon", 1, 2)
		check("§5Dragon", 1, 2)
		d.behaviour().health.AddHealth(-100)
		check("§5Dragon", .5, 3)
		d.SetNameTag("§aDragon")
		check("§aDragon", .5, 4)
		d.SetNameTag("")
		check("§aDragon", .5, 4)
	})
}

func TestDragonKilledKeepsEndPortalBlocksIntact(t *testing.T) {
	t.Parallel()
	const seed = int64(5023)
	w := world.Config{Dim: world.End, Seed: seed, Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	var portalOrigin cube.Pos
	countPortals := func(tx *world.Tx) int {
		n := 0
		for z := -4; z <= 4; z++ {
			for x := -4; x <= 4; x++ {
				if _, ok := tx.Block(portalOrigin.Add(cube.Pos{x, 0, z})).(block.EndPortal); ok {
					n++
				}
			}
		}
		return n
	}
	<-w.Exec(func(tx *world.Tx) {
		for x := -5; x <= 5; x++ {
			for z := -5; z <= 5; z++ {
				tx.SetBlock(cube.Pos{x, 60, z}, block.EndStone{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonDying},
		)).(*enderDragon)
		fight := tx.DragonFight().(*dragonFight)
		fight.data.DragonSpawned = true
		fight.data.DragonUniqueID = endFightEntityID(dragon.H())
		fight.SetDragonKilled(tx, dragon)
		portalOrigin = *fight.data.ExitPortal
		if got := countPortals(tx); got != 20 {
			t.Fatalf("portal blocks right after SetDragonKilled = %d, want 20", got)
		}
		for z := -4; z <= 4; z++ {
			for x := -4; x <= 4; x++ {
				p := portalOrigin.Add(cube.Pos{x, 0, z})
				if _, ok := tx.Block(p).(block.EndPortal); ok {
					tx.ScheduleBlockUpdate(p, tx.Block(p), 1)
				}
			}
		}
	})
	for range 5 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if got := countPortals(tx); got != 20 {
			t.Fatalf("portal blocks after neighbour updates = %d, want 20", got)
		}
	})
}

func TestDragonFlightAndTailConstants(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.ph.holdTarget = dragonTarget{pos: mgl64.Vec3{0, 100, 10}, set: true}
		b.fly(dragon.Ent, tx, dragon.Rotation())
		wantVelY := (float64(b.flySpeed()) * 0.1) * float64(float32(0.91))
		if math.Abs(dragon.data.Vel[1]-wantVelY) > 1e-6 {
			t.Fatalf("fly vertical vel = %v, want %v (0.1f climb factor)", dragon.data.Vel[1], wantVelY)
		}
		b.flightHead = 20
		for i := range b.flight {
			b.flight[i] = dragonFlightSample{y: 80, yaw: 0}
		}
		b.flight[(b.flightHead-4)&63].y = 81
		b.flight[(b.flightHead-6)&63].y = 82
		b.flight[(b.flightHead-8)&63].y = 83
		b.placeParts(dragon, false)
		for i, wantDY := range [3]float64{1, 2, 3} {
			gotDY := b.parts[dragonPartTail1+i][1] - (dragon.Position()[1] + 1.5)
			if math.Abs(gotDY-wantDY) > 1e-6 {
				t.Fatalf("tail%d deltaY = %v, want %v (sample delay %d)", i+1, gotDY, wantDY, 4+i*2)
			}
		}
	})
}

func TestDragonNodeCapAndTrunc(t *testing.T) {
	t.Parallel()
	w := world.Config{Dim: world.End, Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		angle1 := float32(2) * (float32(-math.Pi) + float32(math.Pi/12)*1)
		wantX := int(math.Trunc(float64(float32(60) * vanilla.Cos(float64(angle1)))))
		wantZ := int(math.Trunc(float64(float32(60) * vanilla.Sin(float64(angle1)))))
		tx.SetBlock(cube.Pos{wantX, 150, wantZ}, block.EndStone{}, nil)
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 100, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.ensureDragonNodes(tx)
		if b.nodes[1][0] != wantX || b.nodes[1][2] != wantZ {
			t.Fatalf("node[1] xz = (%d,%d), want truncated (%d,%d)", b.nodes[1][0], b.nodes[1][2], wantX, wantZ)
		}
		if b.nodes[1][1] != 128 {
			t.Fatalf("node[1] y = %d, want capped 128", b.nodes[1][1])
		}
	})
}

func TestDragonPhaseSpeedTargetsAndRadii(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Bedrock{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonStrafePlayer},
		)).(*enderDragon)
		b := dragon.behaviour()
		if got := b.flySpeed(); got != 1 {
			t.Fatalf("strafe flySpeed = %v, want 1", got)
		}
		b.setPhase(tx, dragon.Ent, dragonLanding)
		b.tickLanding(dragon.Ent, tx)
		if want := (mgl64.Vec3{0, 64, 0}); b.ph.landingTarget.pos != want {
			t.Fatalf("landingTarget = %v, want %v", b.ph.landingTarget.pos, want)
		}
		b.setPhase(tx, dragon.Ent, dragonDying)
		b.tickDying(dragon.Ent, tx)
		if want := (mgl64.Vec3{0, 64, 0}); b.ph.dyingTarget.pos != want {
			t.Fatalf("dyingTarget = %v, want %v", b.ph.dyingTarget.pos, want)
		}

		// Landing approach radius is 128: player at (135,64,0) is ignored.
		tooFar := addDragonTestPlayer(tx, mgl64.Vec3{135, 64, 0})
		b.setPhase(tx, dragon.Ent, dragonLandingApproach)
		b.tickLandingApproach(dragon.Ent, tx)
		fallbackNode := b.closestNodeTo(tx, 40, 64, 0)
		if b.ph.approachPath.n < 2 || b.ph.approachPath.nodes[b.ph.approachPath.n-2] != b.nodes[fallbackNode] {
			t.Fatalf("landing approach used player beyond 128 blocks: path=%v want node %v", b.ph.approachPath.nodes[:b.ph.approachPath.n], b.nodes[fallbackNode])
		}
		_ = tooFar.CloseIn(tx)

		// Holding pattern player radius is 64 (player at 70 must be ignored),
		// while landing approach (128) still targets the opposite side (-40, 105, 0).
		farPlayer := addDragonTestPlayer(tx, mgl64.Vec3{70, 64, 0})
		b.setPhase(tx, dragon.Ent, dragonHoldingPattern)
		b.ph.holdPath = dragonPath{valid: true}
		for range 32 {
			b.holdingPatternTarget(dragon.Ent, tx)
			if b.phase == dragonStrafePlayer {
				t.Fatal("holding pattern strafed player beyond 64 blocks")
			}
		}
		b.setPhase(tx, dragon.Ent, dragonLandingApproach)
		b.tickLandingApproach(dragon.Ent, tx)
		wantFarNode := b.closestNodeTo(tx, -40, 105, 0)
		wantFar := b.nodes[wantFarNode]
		if b.ph.approachPath.n < 2 || b.ph.approachPath.nodes[b.ph.approachPath.n-2] != wantFar {
			t.Fatalf("landing approach ignored player within 128 blocks: path=%v want node %v", b.ph.approachPath.nodes[:b.ph.approachPath.n], wantFar)
		}
		_ = farPlayer.CloseIn(tx)
	})
}

func TestDragonSittingScanningNoYFilterAndTurnRate(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonSittingScanning},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.placeParts(dragon, false)
		// Player is 15 blocks vertically above (outside old <=10 Y-filter, within 20).
		addDragonTestPlayer(tx, mgl64.Vec3{5, 95, 0})
		b.tickSittingScanning(dragon.Ent, tx)
		head := b.parts[dragonPartHead]
		xd, zd := 5-head[0], 0-head[2]
		delta := mgl64.Clamp(wrapDegrees64(180-vanilla.Atan2(xd, zd)*180/float64(float32(math.Pi))), -100, 100)
		dist := float32(math.Sqrt(xd*xd+zd*zd)) + 1
		wantYawA := float32(delta) * (1.0 / min(dist, 40) / dist)
		if math.Abs(float64(b.yRotA-wantYawA)) > 1e-6 {
			t.Fatalf("scanning yRotA = %v, want %v (1.0f turn factor)", b.yRotA, wantYawA)
		}
		for range 26 {
			b.tickSittingScanning(dragon.Ent, tx)
		}
		if b.phase != dragonSittingAttacking {
			t.Fatalf("scanning ignored player 15 blocks above: phase=%d, want %d", b.phase, dragonSittingAttacking)
		}
	})
}

type dragonTestPlayerType struct{}

func (dragonTestPlayerType) EncodeEntity() string { return "minecraft:player" }
func (dragonTestPlayerType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (dragonTestPlayerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (dragonTestPlayerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (dragonTestPlayerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &dragonTestPlayer{Ent: &Ent{tx: tx, handle: h, data: data}}
}

type dragonTestPlayer struct{ *Ent }

func (p *dragonTestPlayer) GameMode() world.GameMode                         { return world.GameModeSurvival }
func (p *dragonTestPlayer) Name() string                                     { return "tester" }
func (p *dragonTestPlayer) UUID() [16]byte                                   { return [16]byte{} }
func (p *dragonTestPlayer) Health() float64                                  { return 20 }
func (p *dragonTestPlayer) MaxHealth() float64                               { return 20 }
func (p *dragonTestPlayer) SetMaxHealth(float64)                             {}
func (p *dragonTestPlayer) Dead() bool                                       { return false }
func (p *dragonTestPlayer) Hurt(float64, world.DamageSource) (float64, bool) { return 0, false }
func (p *dragonTestPlayer) Heal(float64, world.HealingSource) float64        { return 0 }
func (p *dragonTestPlayer) KnockBack(mgl64.Vec3, float64, float64)           {}
func (p *dragonTestPlayer) AddEffect(effect.Effect)                          {}
func (p *dragonTestPlayer) RemoveEffect(effect.Type)                         {}
func (p *dragonTestPlayer) Effects() []effect.Effect                         { return nil }
func (p *dragonTestPlayer) Speed() float64                                   { return 0.1 }
func (p *dragonTestPlayer) SetSpeed(float64)                                 {}
func (p *dragonTestPlayer) EyeHeight() float64                               { return 1.62 }

type dragonTestPlayerConfig struct{}

func (dragonTestPlayerConfig) Apply(*world.EntityData) {}

func addDragonTestPlayer(tx *world.Tx, pos mgl64.Vec3) *dragonTestPlayer {
	return tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(dragonTestPlayerType{}, dragonTestPlayerConfig{})).(*dragonTestPlayer)
}

type dragonTestPlayerBehaviour struct{}

func (dragonTestPlayerBehaviour) Tick(*Ent, *world.Tx) *Movement { return nil }

type dragonTestPlayerTickConfig struct{}

func (dragonTestPlayerTickConfig) Apply(data *world.EntityData) {
	data.Data = dragonTestPlayerBehaviour{}
}

func addTickableDragonTestPlayer(tx *world.Tx, pos mgl64.Vec3) *dragonTestPlayer {
	return tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(dragonTestPlayerType{}, dragonTestPlayerTickConfig{})).(*dragonTestPlayer)
}

func TestDragonHoldingPatternFindsPodiumPlayerWhenCirclingOuterRing(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{60, 110, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		egg := mgl64.Vec3{0, 64, 0}
		player := addDragonTestPlayer(tx, egg)
		if dist := player.Position().Sub(dragon.Position()).Len(); dist <= 64 {
			t.Fatalf("expected dragon to be > 64 blocks from player, got %v", dist)
		}
		got := dragonNearestPlayer(tx, dragon.Ent, egg, 64, false, nil)
		if got == nil || got.H() != player.H() {
			t.Fatalf("dragonNearestPlayer(egg, 64) = %v, want podium player %v", got, player)
		}
	})
}

func TestDragonFightInitializesCrystalCountImmediately(t *testing.T) {
	t.Parallel()
	w := world.Config{Dim: world.End, Seed: 5023, Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		fight := tx.DragonFight().(*dragonFight)
		spike := fight.spikes[0]
		tx.AddEntity(NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{float64(spike.X) + .5, float64(spike.Height + 1), float64(spike.Z) + .5}}, EndCrystalBehaviourConfig{}))
		if got := fight.AliveCrystals(); got != 0 {
			t.Fatalf("initial AliveCrystals = %d, want 0 before dragon creation", got)
		}
		fight.createDragon(tx)
		if got := fight.AliveCrystals(); got != 1 {
			t.Fatalf("AliveCrystals right after createDragon = %d, want 1", got)
		}
		if fight.crystalScan != 0 {
			t.Fatalf("crystalScan after createDragon = %d, want 0", fight.crystalScan)
		}
		fight.aliveCrystals, fight.crystalScan = 0, 50
		fight.findOrCreateDragon(tx)
		if got := fight.AliveCrystals(); got != 1 {
			t.Fatalf("AliveCrystals right after findOrCreateDragon = %d, want 1", got)
		}
		if fight.crystalScan != 0 {
			t.Fatalf("crystalScan after findOrCreateDragon = %d, want 0", fight.crystalScan)
		}
	})
}

type mutableDragonTestPlayerType struct{}

func (mutableDragonTestPlayerType) EncodeEntity() string { return "minecraft:player" }
func (mutableDragonTestPlayerType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (mutableDragonTestPlayerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (mutableDragonTestPlayerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (mutableDragonTestPlayerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &mutableDragonTestPlayer{dragonTestPlayer: dragonTestPlayer{Ent: &Ent{tx: tx, handle: h, data: data}}}
}

type mutableDragonTestPlayer struct {
	dragonTestPlayer
	mode world.GameMode
	dead bool
}

func (p *mutableDragonTestPlayer) GameMode() world.GameMode { return p.mode }
func (p *mutableDragonTestPlayer) Dead() bool               { return p.dead }

func TestDragonStrafeAbortsWhenTargetInvalid(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*mutableDragonTestPlayer)
	}{
		{name: "creative", mutate: func(p *mutableDragonTestPlayer) { p.mode = world.GameModeCreative }},
		{name: "spectator", mutate: func(p *mutableDragonTestPlayer) { p.mode = world.GameModeSpectator }},
		{name: "dead", mutate: func(p *mutableDragonTestPlayer) { p.dead = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
					entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
				)).(*enderDragon)
				target := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, -20}}.New(
					mutableDragonTestPlayerType{}, dragonTestPlayerConfig{},
				)).(*mutableDragonTestPlayer)
				target.mode = world.GameModeSurvival
				b := dragon.behaviour()
				b.strafePlayer(dragon.Ent, tx, target)
				if b.phase != dragonStrafePlayer {
					t.Fatalf("phase after strafePlayer = %d, want %d", b.phase, dragonStrafePlayer)
				}
				tc.mutate(target)
				b.tickStrafe(dragon.Ent, tx)
				if b.phase != dragonHoldingPattern {
					t.Fatalf("phase after invalid target (%s) = %d, want %d", tc.name, b.phase, dragonHoldingPattern)
				}
			})
		})
	}
}

func TestDragonStrafeFiresVisibleFireballThatSpawnsBreathCloud(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	var dragonHandle, fireballHandle *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		for x := -4; x <= 4; x++ {
			for z := -24; z <= 4; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.EndStone{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 66, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonStrafePlayer},
		)).(*enderDragon)
		dragonHandle = dragon.H()
		target := addTickableDragonTestPlayer(tx, mgl64.Vec3{0, 64, -20})
		b := dragon.behaviour()
		b.placeParts(dragon, false)
		b.ph.strafeAttack = target.H()
		b.ph.strafeCharge = 4
		b.tickStrafe(dragon.Ent, tx)
		if b.phase != dragonHoldingPattern {
			t.Fatalf("phase after firing = %d, want %d", b.phase, dragonHoldingPattern)
		}
		for e := range tx.Entities() {
			if e.H().Type().EncodeEntity() == "minecraft:dragon_fireball" {
				fireballHandle = e.H()
				break
			}
		}
		if fireballHandle == nil {
			t.Fatal("tickStrafe did not spawn minecraft:dragon_fireball")
		}
		fb, _ := fireballHandle.Entity(tx)
		wantBox := cube.Box(-.5, 0, -.5, .5, 1, .5)
		if got := fb.H().Type().BBox(fb); got != wantBox {
			t.Fatalf("dragon_fireball BBox = %v, want %v", got, wantBox)
		}
	})
	var prevZ float64
	foundCloud := false
	for tick := range 100 {
		<-w.Exec(func(tx *world.Tx) {
			if tick <= 1 {
				fb, ok := fireballHandle.Entity(tx)
				if !ok {
					t.Fatalf("fireball vanished on tick %d (hit dragon?)", tick)
				}
				if tick == 0 {
					prevZ = fb.Position()[2]
				} else if fb.Position()[2] >= prevZ {
					t.Fatalf("fireball did not fly toward target: tick0 z=%v tick1 z=%v", prevZ, fb.Position()[2])
				}
				if d, ok := dragonHandle.Entity(tx); ok {
					if dr := d.(*enderDragon); dr.Health() != 200 {
						t.Fatalf("tick %d: dragon health = %v, want 200 (fireball hit owner)", tick, dr.Health())
					}
				}
			}
			for e := range tx.Entities() {
				if e.H().Type().EncodeEntity() == "minecraft:area_effect_cloud" {
					if ent, ok := e.(*Ent); ok {
						if cloud, ok := ent.Behaviour().(*AreaEffectCloudBehaviour); ok && cloud.Particle() == CloudParticleDragonBreath {
							foundCloud = true
							return
						}
					}
				}
			}
		})
		if foundCloud {
			break
		}
		w.AdvanceTick()
	}
	if !foundCloud {
		t.Fatal("dragon fireball impact did not spawn CloudParticleDragonBreath AreaEffectCloud")
	}
}

type dragonRecordingPlayerType struct{}

func (dragonRecordingPlayerType) EncodeEntity() string { return "minecraft:player" }
func (dragonRecordingPlayerType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (dragonRecordingPlayerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (dragonRecordingPlayerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (dragonRecordingPlayerType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &dragonRecordingPlayer{dragonTestPlayer: dragonTestPlayer{Ent: &Ent{tx: tx, handle: h, data: data}}}
}

type dragonRecordingPlayer struct {
	dragonTestPlayer
	hurtTotal float64
	hurtCalls int
	pushed    bool
}

func (p *dragonRecordingPlayer) Hurt(amount float64, _ world.DamageSource) (float64, bool) {
	p.hurtTotal += amount
	p.hurtCalls++
	return amount, true
}

func (p *dragonRecordingPlayer) SetVelocity(v mgl64.Vec3) {
	if v.LenSqr() > 0 {
		p.pushed = true
	}
	p.Ent.SetVelocity(v)
}

func TestDragonSittingNoMeleeContactDamage(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonSittingScanning},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.placeParts(dragon, false)
		headCenter := b.partBox(dragonPartHead).Min().Add(b.partBox(dragonPartHead).Max()).Mul(.5)
		wingCenter := b.partBox(dragonPartWing1).Min().Add(b.partBox(dragonPartWing1).Max()).Mul(.5)
		headTarget := tx.AddEntity(world.EntitySpawnOpts{Position: headCenter}.New(dragonRecordingPlayerType{}, dragonTestPlayerConfig{})).(*dragonRecordingPlayer)
		wingTarget := tx.AddEntity(world.EntitySpawnOpts{Position: wingCenter}.New(dragonRecordingPlayerType{}, dragonTestPlayerConfig{})).(*dragonRecordingPlayer)

		b.placeParts(dragon, true)
		if headTarget.hurtCalls != 0 || headTarget.pushed {
			t.Fatalf("sitting head hit target: hurtCalls=%d pushed=%v", headTarget.hurtCalls, headTarget.pushed)
		}
		if wingTarget.hurtCalls != 0 || wingTarget.pushed {
			t.Fatalf("sitting wing hit target: hurtCalls=%d pushed=%v", wingTarget.hurtCalls, wingTarget.pushed)
		}

		// Non-sitting dragon applies both head damage and wing knockback/damage.
		b.setPhase(tx, dragon.Ent, dragonHoldingPattern)
		b.hurtTime = 0
		b.placeParts(dragon, true)
		if headTarget.hurtCalls == 0 {
			t.Fatal("flying head did not hurt overlapping target")
		}
		if wingTarget.hurtCalls == 0 || !wingTarget.pushed {
			t.Fatalf("flying wing did not hurt+push target: hurtCalls=%d pushed=%v", wingTarget.hurtCalls, wingTarget.pushed)
		}
	})
}

func TestDragonSittingKillingBlowAndVoidThreshold(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		attacker := addDragonTestPlayer(tx, mgl64.Vec3{0, 80, 5})
		sitting := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonSittingScanning},
		)).(*enderDragon)
		if _, ok := sitting.HurtPart("head", 500, AttackDamageSource{Attacker: attacker}); !ok {
			t.Fatal("lethal hit on sitting dragon returned false")
		}
		if sitting.Health() != 1 || sitting.Phase() != dragonDying {
			t.Fatalf("after killing sitting dragon: health=%v phase=%d, want 1 and %d", sitting.Health(), sitting.Phase(), dragonDying)
		}

		other := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		if dealt, ok := other.HurtPart("head", 0.005, AttackDamageSource{Attacker: attacker}); ok || dealt != 0 {
			t.Fatalf("sub-0.01 non-void damage = (%v, %v), want (0, false)", dealt, ok)
		}
		if _, ok := other.HurtPart("head", 0.005, VoidDamageSource{}); !ok || other.Health() >= 200 {
			t.Fatalf("sub-0.01 void damage ignored: ok=%v health=%v", ok, other.Health())
		}
	})
}

func TestDragonHoldingPatternRequiresLineOfSight(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Bedrock{}, nil)
				tx.SetBlock(cube.Pos{x, 75, z}, block.Bedrock{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 80, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		addDragonTestPlayer(tx, mgl64.Vec3{0.5, 64, 0.5})
		b := dragon.behaviour()
		b.ph.holdPath = dragonPath{valid: true}
		for range 32 {
			b.holdingPatternTarget(dragon.Ent, tx)
			if b.phase == dragonStrafePlayer {
				t.Fatal("holding pattern strafed player without line of sight")
			}
		}
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 75, z}, block.Air{}, nil)
			}
		}
		egg := b.podium(tx, true)
		if got := dragonNearestPlayer(tx, dragon.Ent, egg.Vec3(), 64, true, nil); got == nil {
			t.Fatal("dragonNearestPlayer with sight=true missed visible player after removing wall")
		}
	})
}

func TestDragonCrystalDestroyedRangeAndSitting(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		crystal := tx.AddEntity(NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 80, 0}}, EndCrystalBehaviourConfig{}))
		far := addDragonTestPlayer(tx, mgl64.Vec3{70, 80, 0})
		dragon.CrystalDestroyed(tx, crystal, cube.Pos{0, 80, 0}, AttackDamageSource{})
		if dragon.Phase() != dragonHoldingPattern {
			t.Fatalf("crystal destroy targeted player beyond 64 blocks: phase=%d", dragon.Phase())
		}
		_ = far.CloseIn(tx)

		addDragonTestPlayer(tx, mgl64.Vec3{20, 80, 0})
		dragon.SetPhase(dragonSittingScanning)
		dragon.CrystalDestroyed(tx, crystal, cube.Pos{0, 80, 0}, AttackDamageSource{})
		if dragon.Phase() != dragonSittingScanning {
			t.Fatalf("crystal destroy interrupted sitting dragon: phase=%d", dragon.Phase())
		}

		dragon.SetPhase(dragonHoldingPattern)
		dragon.CrystalDestroyed(tx, crystal, cube.Pos{0, 80, 0}, AttackDamageSource{})
		if dragon.Phase() != dragonStrafePlayer {
			t.Fatalf("crystal destroy failed to strafe nearby player: phase=%d", dragon.Phase())
		}
	})
}

func TestDragonTakeoffReadsFirstNode(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		for x := -3; x <= 3; x++ {
			for z := -3; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, block.Bedrock{}, nil)
			}
		}
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonTakeoff},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.tickTakeoff(dragon.Ent, tx)
		if !b.ph.takeoffPath.valid {
			t.Fatal("takeoff path was not valid")
		}
		if b.ph.takeoffPath.next != 1 {
			t.Fatalf("takeoffPath.next = %d, want 1 (navigate consumes nodes[0])", b.ph.takeoffPath.next)
		}
		first := b.ph.takeoffPath.nodes[0]
		if b.ph.takeoffTarget.pos[0] != float64(first[0]) || b.ph.takeoffTarget.pos[2] != float64(first[2]) {
			t.Fatalf("takeoffTarget xz = (%v, %v), want nodes[0] (%d, %d)", b.ph.takeoffTarget.pos[0], b.ph.takeoffTarget.pos[2], first[0], first[2])
		}
	})
}

func TestDragonSittingFlamingSearchesBelowZero(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 5, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonSittingFlaming},
		)).(*enderDragon)
		b := dragon.behaviour()
		b.placeParts(dragon, false)
		head, pos := b.parts[dragonPartHead], dragon.Position()
		look := normalizeVec3(mgl64.Vec3{head[0] - pos[0], 0, head[2] - pos[2]})
		fx, fz := int(math.Floor(head[0]+look[0]*5/2)), int(math.Floor(head[2]+look[2]*5/2))
		for y := -9; y <= 10; y++ {
			tx.SetBlock(cube.Pos{fx, y, fz}, block.Air{}, nil)
		}
		tx.SetBlock(cube.Pos{fx, -10, fz}, block.EndStone{}, nil)
		b.ph.flameTicks = 9
		b.tickSittingFlaming(dragon.Ent, tx)
		if b.ph.flame == nil {
			t.Fatal("tickSittingFlaming did not spawn breath cloud")
		}
		cloud, ok := b.ph.flame.Entity(tx)
		if !ok {
			t.Fatal("breath cloud entity missing")
		}
		if cloud.Position()[1] != -9 {
			t.Fatalf("breath cloud y = %v, want -9 (floor -10 + 1)", cloud.Position()[1])
		}
		aec := cloud.(*Ent).Behaviour().(*AreaEffectCloudBehaviour)
		if aec.conf.RadiusUseGrowth != -0.5 {
			t.Fatalf("breath cloud RadiusUseGrowth = %v, want -0.5", aec.conf.RadiusUseGrowth)
		}
	})
}

type dragonSoundParticleViewer struct {
	world.NopViewer
	sounds    []string
	particles []world.Particle
}

func (v *dragonSoundParticleViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	if cs, ok := s.(sound.Custom); ok {
		v.sounds = append(v.sounds, cs.Name)
	}
}

func (v *dragonSoundParticleViewer) ViewParticle(_ mgl64.Vec3, p world.Particle) {
	v.particles = append(v.particles, p)
}

func containsSound(sounds []string, want string) bool {
	for _, s := range sounds {
		if s == want {
			return true
		}
	}
	return false
}

func TestDragonAmbientSoundsDeathTimingAndInWall(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &dragonSoundParticleViewer{}
	<-w.Exec(func(tx *world.Tx) {
		loader := world.NewLoader(2, w, viewer)
		loader.Move(tx, mgl64.Vec3{0.5, 80, 0.5})
		loader.Load(tx, 9)
		dragon := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 80, 0.5}}.New(
			entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHoldingPattern},
		)).(*enderDragon)
		b := dragon.behaviour()
		if b.growlTime != 100 {
			t.Fatalf("initial growlTime = %d, want 100", b.growlTime)
		}
		b.growlTime = 1
		b.oFlapTime = 0.7
		b.flapTime = 0.7
		b.updateAmbientSounds(dragon.Ent, tx)
		if !containsSound(viewer.sounds, "entity.ender_dragon.growl") {
			t.Fatalf("ambient growl did not play: %v", viewer.sounds)
		}
		if b.growlTime < 200 || b.growlTime >= 400 {
			t.Fatalf("reset growlTime = %d, want in [200, 400)", b.growlTime)
		}

		// Sitting flap crosses cos(-0.3) from 0.7 -> 0.8.
		viewer.sounds = nil
		b.setPhase(tx, dragon.Ent, dragonSittingAttacking)
		b.flapTime = 0.7
		b.updateAmbientSounds(dragon.Ent, tx)
		if !containsSound(viewer.sounds, "entity.ender_dragon.flap") {
			t.Fatalf("wing flap did not play: %v", viewer.sounds)
		}
		viewer.sounds = nil
		b.tickPhase(dragon.Ent, tx)
		if !containsSound(viewer.sounds, "entity.ender_dragon.growl") {
			t.Fatalf("sitting attacking roar did not play growl: %v", viewer.sounds)
		}

		// inWall re-target triggers for holding, landing approach, and charge.
		b.inWall = true
		b.setPhase(tx, dragon.Ent, dragonHoldingPattern)
		b.ph.holdTarget = dragonTarget{pos: mgl64.Vec3{0.5, 80, 50.5}, set: true}
		b.tickHoldingPattern(dragon.Ent, tx)
		if b.ph.holdTarget.pos == (mgl64.Vec3{0.5, 80, 50.5}) {
			t.Fatal("tickHoldingPattern did not re-target while inWall")
		}
		b.setPhase(tx, dragon.Ent, dragonLandingApproach)
		b.ph.approachTarget = dragonTarget{pos: mgl64.Vec3{0.5, 80, 50.5}, set: true}
		b.tickLandingApproach(dragon.Ent, tx)
		if b.ph.approachTarget.pos == (mgl64.Vec3{0.5, 80, 50.5}) {
			t.Fatal("tickLandingApproach did not re-target while inWall")
		}
		b.setPhase(tx, dragon.Ent, dragonChargingPlayer)
		b.ph.chargeTarget = dragonTarget{pos: mgl64.Vec3{0.5, 80, 50.5}, set: true}
		b.tickCharge(dragon.Ent, tx)
		if b.ph.chargeSince != 1 {
			t.Fatalf("tickCharge chargeSince = %d, want 1 while inWall", b.ph.chargeSince)
		}

		// tickDying emits HugeExplosion every 10 ticks and ends on inWall.
		b.inWall = false
		b.setPhase(tx, dragon.Ent, dragonDying)
		b.ph.dyingTarget = dragonTarget{pos: mgl64.Vec3{0.5, 80, 50.5}, set: true}
		b.ph.dyingTime = 9
		viewer.particles = nil
		b.tickDying(dragon.Ent, tx)
		if len(viewer.particles) != 1 {
			t.Fatalf("tickDying at dyingTime=10 spawned %d particles, want 1", len(viewer.particles))
		}
		if _, ok := viewer.particles[0].(particle.HugeExplosion); !ok {
			t.Fatalf("tickDying particle = %T, want HugeExplosion", viewer.particles[0])
		}
		b.inWall = true
		b.tickDying(dragon.Ent, tx)
		if dragon.Health() != 0 {
			t.Fatalf("tickDying while inWall left health=%v, want 0", dragon.Health())
		}

		// Death sound plays at deathTime == 2, not 1.
		viewer.sounds = nil
		b.deathTime = 0
		b.tickDeath(dragon.Ent, tx)
		if containsSound(viewer.sounds, "entity.ender_dragon.death") {
			t.Fatalf("death sound played too early at deathTime=1: %v", viewer.sounds)
		}
		b.tickDeath(dragon.Ent, tx)
		if !containsSound(viewer.sounds, "entity.ender_dragon.death") {
			t.Fatalf("death sound did not play at deathTime=2: %v", viewer.sounds)
		}
	})
}
