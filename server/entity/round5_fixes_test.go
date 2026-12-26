package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round5LinkEvent struct {
	vehicle  *world.EntityHandle
	rider    *world.EntityHandle
	linkType LinkType
	on       bool
}

type round5Viewer struct {
	world.NopViewer
	links   []round5LinkEvent
	actions []world.EntityAction
}

func (v *round5Viewer) ViewEntityLinkType(vehicle, rider *world.EntityHandle, linkType LinkType, on bool) {
	v.links = append(v.links, round5LinkEvent{vehicle: vehicle, rider: rider, linkType: linkType, on: on})
}

func (v *round5Viewer) ViewEntityAction(_ world.Entity, a world.EntityAction) {
	v.actions = append(v.actions, a)
}

func (v *round5Viewer) ViewEntityActionShared(_ world.Entity, a world.EntityAction, _ *world.Broadcast) {
	v.actions = append(v.actions, a)
}

type round5HolderStub struct {
	*Cow
	held item.Stack
}

func (h *round5HolderStub) HeldItems() (item.Stack, item.Stack) { return h.held, item.Stack{} }

type round5SpectatorConf struct{}

func (round5SpectatorConf) Apply(*world.EntityData) {}

type round5SpectatorType struct{}

func (round5SpectatorType) EncodeEntity() string { return "test:spectator" }
func (round5SpectatorType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (round5SpectatorType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &round5SpectatorEntity{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (round5SpectatorType) DecodeNBT(map[string]any, *world.EntityData) {}
func (round5SpectatorType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type round5SpectatorEntity struct{ *Ent }

func (*round5SpectatorEntity) GameMode() world.GameMode { return world.GameModeSpectator }

func TestRound5SulfurCubeTNTDetonationNoDupeNoSplit(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		tnt := item.NewStack(block.TNT{}, 1)
		h := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: tnt,
			Fuse:     1,
		})).H()
		scEnt, _ := h.Entity(tx)
		sc := scEnt.(*SulfurCube)
		sc.b().Tick(sc.Ent, tx)

		if !sc.Dead() || !h.Closed() {
			t.Fatal("expected detonated sulfur cube to be dead and closed")
		}
		if sc.b().fuse != -1 {
			t.Fatalf("fuse after detonation = %d, want -1", sc.b().fuse)
		}
		if !sc.b().bodyItem.Empty() {
			t.Fatalf("bodyItem after detonation = %v, want empty", sc.b().bodyItem)
		}
		for e := range tx.Entities() {
			if e.H().Type().EncodeEntity() == "minecraft:sulfur_cube" {
				t.Fatalf("detonated TNT sulfur cube split into another cube: %v", e.H().UniqueID())
			}
			if ib, ok := e.(*Ent); ok {
				if itemB, ok := ib.Behaviour().(*ItemBehaviour); ok {
					name, _ := itemB.Item().Item().EncodeItem()
					if name == "minecraft:tnt" {
						t.Fatal("detonated TNT sulfur cube duped TNT item")
					}
				}
			}
		}
	})
}

func TestRound5SulfurCubeRejectsPrimedAndDeadAcceptEquip(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		sc := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: item.NewStack(block.TNT{}, 1),
			Fuse:     60,
		})).(*SulfurCube)
		holder := &round5HolderStub{
			Cow:  tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{1, 0, 0})})).(*Cow),
			held: item.NewStack(block.Slime{}, 1),
		}
		ctx := &item.UseContext{}
		if sc.EquipItem(holder.held) {
			t.Fatal("primed sulfur cube accepted EquipItem")
		}
		if sc.AcceptItem(holder, tx, ctx) {
			t.Fatal("primed sulfur cube accepted AcceptItem")
		}
		if ctx.CountSub != 0 {
			t.Fatalf("ctx.CountSub = %d, want 0", ctx.CountSub)
		}

		// Also reject dead cube.
		sc.b().fuse = -1
		sc.b().dead = true
		if sc.EquipItem(holder.held) {
			t.Fatal("dead sulfur cube accepted EquipItem")
		}
		if sc.AcceptItem(holder, tx, ctx) {
			t.Fatal("dead sulfur cube accepted AcceptItem")
		}
	})
}

func TestRound5SulfurCubeClampedMapAndKnockbackNoNaN(t *testing.T) {
	t.Parallel()
	if got := clampedMap(5, 3, 3, -1, 1); got != -1 || math.IsNaN(got) {
		t.Fatalf("clampedMap equal bounds = %v, want -1", got)
	}

	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		sc := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: item.NewStack(block.Slime{}, 1),
		})).(*SulfurCube)
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		sc.b().hitBy = attacker
		sc.b().hitDamage = 2
		sc.KnockBack(pos, 0.4, 0.4)
		vel := sc.Velocity()
		for i := range 3 {
			if math.IsNaN(vel[i]) || math.IsInf(vel[i], 0) {
				t.Fatalf("KnockBack produced non-finite velocity: %v", vel)
			}
		}
	})
}

func TestRound5HappyGhastDismountsOnDeathAndDeadRider(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	v := &round5Viewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		loader.Move(tx, pos)
		loader.Load(tx, 9)

		ghast := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(entityHappyGhastType, happyGhastConfig{harness: true, harnessName: "minecraft:white_harness"})).(*HappyGhast)
		rider := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if !ghast.Mount(tx, rider) {
			t.Fatal("failed to mount cow on harnessed happy ghast")
		}
		if rider.Riding() != ghast.H() {
			t.Fatal("rider not linked to happy ghast after Mount")
		}
		// Kill rider; updateRiders should dismount it.
		rider.behaviour().health.AddHealth(-rider.MaxHealth())
		ghast.state().updateRiders(ghast.Ent, tx)
		if rider.Riding() != nil {
			t.Fatal("dead rider was not dismounted by updateRiders")
		}

		// Remount a living rider, then kill ghast; DismountAll should run with LinkRider unlink for slot 0.
		rider2 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if !ghast.Mount(tx, rider2) {
			t.Fatal("failed to mount second cow")
		}
		v.links = nil
		ghast.Hurt(100, VoidDamageSource{})
		if rider2.Riding() != nil {
			t.Fatal("happy ghast death did not dismount rider")
		}
		sawUnlinkRider := false
		for _, ev := range v.links {
			if ev.vehicle == ghast.H() && ev.rider == rider2.H() && !ev.on && ev.linkType == LinkRider {
				sawUnlinkRider = true
			}
		}
		if !sawUnlinkRider {
			t.Fatalf("expected LinkRider unlink for slot 0 on death, got %+v", v.links)
		}
		// Dead ghast rejects Mount and Interact.
		rider3 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		if ghast.Mount(tx, rider3) {
			t.Fatal("dead happy ghast accepted Mount")
		}
	})
}

func TestRound5CopperGolemTickSkipsClosedAfterWeathering(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		tx.SetBlock(cube.Pos{0, 64, 0}, block.Stone{}, nil)
		g := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(entityCopperGolemType, copperGolemBehaviourConfig{
			WeatherState:       3,
			NextWeatheringTick: 0,
		})).(*CopperGolem)
		// Call Tick until RNG rolls statue conversion (p=0.0058 per tick).
		converted := false
		for tick := int64(1); tick <= 5000; tick++ {
			g.Tick(tx, tick)
			if g.H().Closed() {
				converted = true
				break
			}
		}
		if !converted {
			t.Fatal("oxidized copper golem never converted to statue in 5000 ticks")
		}
		if _, ok := tx.Block(cube.PosFromVec3(g.Position())).(block.CopperGolemStatue); !ok {
			t.Fatalf("expected CopperGolemStatue at %v, got %T", cube.PosFromVec3(g.Position()), tx.Block(cube.PosFromVec3(g.Position())))
		}
		if !g.Dead() {
			t.Fatal("converted copper golem must be marked dead")
		}
		// Subsequent Tick on closed/dead golem must be a no-op (no panic).
		g.Tick(tx, 5001)
	})
}

func countRound5Leads(tx *world.Tx) int {
	count := 0
	for e := range tx.Entities() {
		if ent, ok := e.(*Ent); ok {
			if ib, ok := ent.Behaviour().(*ItemBehaviour); ok {
				if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:lead" {
					count += ib.Item().Count()
				}
			}
		}
	}
	return count
}

func TestRound5LeashLifecycleFixes(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		// 1. Dead holder detaches & drops lead.
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		cow.AttachLeash(holder, tx)
		holder.behaviour().health.AddHealth(-holder.MaxHealth())
		tickLeash(cow.Ent, tx, nil)
		if cow.HolderLeashID() != 0 {
			t.Fatal("cow stayed leashed to dead holder")
		}
		if got := countRound5Leads(tx); got != 1 {
			t.Fatalf("lead drops after dead holder = %d, want 1", got)
		}

		// 2. Spectator holder detaches & drops lead.
		spec := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}}.New(round5SpectatorType{}, round5SpectatorConf{}))
		cow.AttachLeash(spec, tx)
		tickLeash(cow.Ent, tx, nil)
		if cow.HolderLeashID() != 0 {
			t.Fatal("cow stayed leashed to spectator holder")
		}
		if got := countRound5Leads(tx); got != 2 {
			t.Fatalf("lead drops after spectator holder = %d, want 2", got)
		}

		// 3. Living mob death detaches & drops lead via CloseIn.
		aliveHolder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		cow2 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		cow2.AttachLeash(aliveHolder, tx)
		cow2.Hurt(100, VoidDamageSource{})
		if cow2.HolderLeashID() != 0 {
			t.Fatal("dead cow still has HolderLeashID")
		}
		if got := countRound5Leads(tx); got != 3 {
			t.Fatalf("lead drops after leashed mob died = %d, want 3", got)
		}

		// 4. leashKnot.Attack and Interact release mobs and close knot.
		fencePos := cube.Pos{5, 64, 5}
		tx.SetBlock(fencePos, block.WoodFence{}, nil)
		cow3 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 5.5}})).(*Cow)
		cow3.AttachLeash(aliveHolder, tx)
		if !tieLeashedEntities(fencePos, tx, aliveHolder) {
			t.Fatal("failed to tie cow3")
		}
		knotID := cow3.HolderLeashID()
		knotEnt, ok := tx.EntityByUniqueID(knotID)
		if !ok {
			t.Fatal("missing knot")
		}
		knotEnt.(*leashKnot).Attack(aliveHolder, tx)
		if cow3.HolderLeashID() != 0 || !knotEnt.H().Closed() {
			t.Fatal("leashKnot.Attack did not release mob and close knot")
		}
		if got := countRound5Leads(tx); got != 4 {
			t.Fatalf("lead drops after knot Attack = %d, want 4", got)
		}

		cow4 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 5.5}})).(*Cow)
		cow4.AttachLeash(aliveHolder, tx)
		if !tieLeashedEntities(fencePos, tx, aliveHolder) {
			t.Fatal("failed to tie cow4")
		}
		knotID = cow4.HolderLeashID()
		knotEnt, ok = tx.EntityByUniqueID(knotID)
		if !ok {
			t.Fatal("missing knot 2")
		}
		if !knotEnt.(*leashKnot).Interact(tx, nil, nil) {
			t.Fatal("leashKnot.Interact returned false")
		}
		if cow4.HolderLeashID() != 0 || !knotEnt.H().Closed() {
			t.Fatal("leashKnot.Interact did not release mob and close knot")
		}
		if got := countRound5Leads(tx); got != 5 {
			t.Fatalf("lead drops after knot Interact = %d, want 5", got)
		}
	})
}

func TestRound5AllayPickUpItemPartialNoAction(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	v := &round5Viewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		loader.Move(tx, pos)
		loader.Load(tx, 9)

		a := tx.AddEntity(NewAllay(world.EntitySpawnOpts{Position: pos})).(*allay)
		ab := a.b()
		ab.held = item.NewStack(item.Snowball{}, 1)
		ab.inventory = item.NewStack(item.Snowball{}, 15) // MaxCount is 16 -> only 1 fits.
		m := ab.ai.Mob(a.Ent, a)

		itemEnt := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Snowball{}, 4)))
		v.actions = nil
		ab.pickUpItem(m, itemEnt, item.NewStack(item.Snowball{}, 4))
		for _, act := range v.actions {
			if _, ok := act.(PickedUpAction); ok {
				t.Fatal("broadcast PickedUpAction on partial pickup")
			}
		}
		if ab.inventory.Count() != 16 {
			t.Fatalf("allay inventory count = %d, want 16", ab.inventory.Count())
		}

		// Now full pickup should broadcast PickedUpAction.
		ab.inventory = item.Stack{}
		itemEnt2 := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Snowball{}, 2)))
		v.actions = nil
		ab.pickUpItem(m, itemEnt2, item.NewStack(item.Snowball{}, 2))
		saw := false
		for _, act := range v.actions {
			if _, ok := act.(PickedUpAction); ok {
				saw = true
			}
		}
		if !saw {
			t.Fatal("did not broadcast PickedUpAction on full pickup")
		}
	})
}

func TestRound5ArmadilloHurtClampsNegative(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		a := tx.AddEntity(NewArmadillo(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Armadillo)
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		b := a.behaviour()
		b.rollUp(b.ai.Mob(a.Ent, a))
		before := a.Health()

		dmg, ok := a.Hurt(0.5, AttackDamageSource{Attacker: attacker})
		if ok || dmg != 0 {
			t.Fatalf("scared armadillo Hurt(0.5) = (%v, %v), want (0, false)", dmg, ok)
		}
		if a.Health() != before {
			t.Fatalf("health changed from %v to %v on clamped zero damage", before, a.Health())
		}
		if b.ai.lastHurt < 0 {
			t.Fatalf("negative lastHurt stored: %v", b.ai.lastHurt)
		}
	})
}
