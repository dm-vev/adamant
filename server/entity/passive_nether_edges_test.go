package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/go-gl/mathgl/mgl64"
)

func TestS34NetherBabyFlags(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, SpawnFinalized: true}
		for _, baby := range []bool{false, true} {
			age := 0
			if baby {
				age = -1
			}
			for _, h := range []*world.EntityHandle{
				opts.New(piglinType{}, piglinConfig{baby: baby}),
				opts.New(zombifiedPiglinType{}, zombifiedPiglinConfig{baby: baby}),
				opts.New(hoglinType, hoglinConfig{age: age}),
				opts.New(zoglinType, zoglinConfig{age: age}),
				opts.New(entityStriderType, striderConfig{Age: age}),
			} {
				e := tx.AddEntity(h)
				if mobBaby(e) != baby || mobIsBaby(e) != baby {
					t.Errorf("AI or loot identified %T incorrectly, want baby=%t", e, baby)
				}
			}
		}
	})
}

func TestS34StriderShearing(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		s := tx.AddEntity(opts.New(entityStriderType, striderConfig{Saddled: true})).(*strider)
		rider := tx.AddEntity(NewZombifiedPiglin(opts))
		if !s.Mount(tx, rider) || s.ShearEquipment(tx, rider) || !s.Saddled() {
			t.Fatal("a ridden strider must keep its saddle")
		}
		s.Dismount(tx, rider)
		if !s.ShearEquipment(tx, rider) || s.Saddled() || s.ShearEquipment(tx, rider) {
			t.Fatal("an unoccupied strider should be unsaddled exactly once")
		}
		drops := 0
		for e := range tx.Entities() {
			if stack, ok := pickableItemAnyDelay(e); ok {
				drops++
				if !stack.Equal(item.NewStack(item.Saddle{}, 1)) || e.Position() != opts.Position.Add(mgl64.Vec3{0, 1.6, 0}) {
					t.Errorf("unexpected strider drop %v at %v", stack, e.Position())
				}
			}
		}
		if drops != 1 {
			t.Errorf("got %d drops, want one saddle", drops)
		}
	})
}

func TestS34SnowballHitAttribution(t *testing.T) {
	checkS34GolemSnowball(t, entitySnowballType)
}

// Embed only the public type contract so the replacement has no private
// snowball configuration method, even when the wrapped type provides one.
type s34CustomSnowball struct{ world.EntityType }

func TestS34CustomRegistrySnowball(t *testing.T) {
	// newGolemSnowball looks up the type in DefaultRegistry. Keep this test
	// serial and restore the registry after the synchronous test world closes.
	original := DefaultRegistry
	defer func() { DefaultRegistry = original }()
	custom := s34CustomSnowball{entitySnowballType}
	types := original.Types()
	for i, typ := range types {
		if typ.EncodeEntity() == "minecraft:snowball" {
			types[i] = custom
		}
	}
	DefaultRegistry = original.Config().New(types)
	checkS34GolemSnowball(t, custom)
}

func checkS34GolemSnowball(t *testing.T, wantType world.EntityType) {
	t.Helper()
	passiveTestWorld(t, func(tx *world.Tx) {
		at := func(x float64) world.EntitySpawnOpts {
			return world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}}
		}
		golem := tx.AddEntity(NewSnowGolem(at(.5)))
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64.75, .5}, Velocity: mgl64.Vec3{3, 0, 0}}
		ball := tx.AddEntity(newGolemSnowball(opts, golem)).(*Ent)
		b := ball.Behaviour().(*ProjectileBehaviour)
		conf := b.conf
		if ball.H().Type() != wantType || ball.Position() != opts.Position || ball.Velocity() != opts.Velocity || conf.Owner != golem.H() {
			t.Errorf("throw lost its registered type %T, position, velocity or owner", wantType)
		}
		if conf.Gravity != .03 || conf.Drag != .01 || conf.Particle != (particle.SnowballPoof{}) || conf.ParticleCount != 6 {
			t.Error("throw lost the snowball's flight or particle settings")
		}
		plain := tx.AddEntity(NewSnowball(at(12), nil)).(*Ent).Behaviour().(*ProjectileBehaviour).conf
		if plain.Hit != nil || plain.Owner != nil || conf.Hit == nil || conf.targetDamage == nil {
			t.Error("the extra callback must be local to the golem's throw and preserve normal damage")
			return
		}

		// Exercise the callback separately from normal projectile damage.
		target := tx.AddEntity(NewBlaze(at(7))).(*blaze)
		cow := tx.AddEntity(NewCow(at(10))).(*Cow)
		for _, e := range []Living{target, cow} {
			hit, ok := trace.EntityIntercept(e, mgl64.Vec3{5, 64.5, .5}, mgl64.Vec3{11, 64.5, .5})
			if !ok {
				t.Errorf("missed %T", e)
				continue
			}
			want := 0.0
			if e == target {
				want = 3
			}
			before := e.Health()
			conf.Hit(ball, tx, hit)
			if conf.targetDamage(e) != want || before-e.Health() != want {
				t.Errorf("normal and callback damage to %T must each be %v", e, want)
			}
		}
		src, ok := target.state().ai.lastDamage.(ProjectileDamageSource)
		if !ok || src.Projectile != ball || src.Owner != golem {
			t.Error("blaze damage was not attributed to the golem and its snowball")
		}

		// A real impact runs the callback after the base hit. The blaze's
		// cooldown absorbs the second equal hit in the same tick.
		impact := tx.AddEntity(NewBlaze(at(4))).(*blaze)
		before, calls := impact.Health(), 0
		b.conf.Hit = func(e *Ent, tx *world.Tx, result trace.Result) {
			calls++
			if hit, ok := result.(trace.EntityResult); !ok || hit.Entity() != impact || before-impact.Health() != 3 {
				t.Error("expected a normal 3-point blaze hit before the callback")
			}
			conf.Hit(e, tx, result)
		}
		ball.Tick(tx, tx.CurrentTick())
		if calls != 1 || before-impact.Health() != 3 {
			t.Errorf("got %d callbacks and %v total damage, want 1 and 3", calls, before-impact.Health())
		}
	})
}

func TestS34FireballDeflection(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		owner := tx.AddEntity(NewGhast(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 64, 0}}))
		player := addDespawnPlayer(tx, 0)
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}, Velocity: mgl64.Vec3{1, 0, 0}}
		ball := tx.AddEntity(NewGhastFireball(opts, owner)).(*Ent)
		b := ball.Behaviour().(*ghastFireballBehaviour)
		b.checkLeftOwner(ball, tx)
		b.Attack(ball, owner, tx)
		if b.Owner() != owner.H() || !b.leftOwner || ball.Velocity() != opts.Velocity {
			t.Fatal("non-player attack changed the fireball")
		}
		b.Attack(ball, player, tx)
		b.checkLeftOwner(ball, tx)
		if b.Owner() != player.H() || b.leftOwner || ball.Velocity() != player.Rotation().Vec3().Normalize().Mul(1.5) {
			t.Fatal("deflection must protect the new owner while the fireball overlaps them")
		}
	})
}

func TestS34SheepBiomeColour(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		pos := cube.Pos{-4, 64, -2}
		// These seeds select each rare bucket, the common colour and pink.
		seeds := [...]int64{18, 37, 124, 14, 0, 93}
		for _, tc := range []struct {
			biome world.Biome
			want  [6]int
		}{
			{biome.Plains{}, [6]int{15, 7, 8, 12, 0, 6}},
			{biome.Desert{}, [6]int{7, 8, 0, 15, 12, 6}},
			{biome.SnowyPlains{}, [6]int{8, 7, 0, 12, 15, 6}},
		} {
			tx.SetBiome(pos, tc.biome)
			id := "minecraft:" + world.CanonicalBiomeName(tc.biome)
			for i, seed := range seeds {
				r := vanilla.NewLegacyRandom(seed)
				template, want := r, r
				if want.NextInt(100) >= 18 {
					want.NextInt(500)
				}
				opts := world.EntitySpawnOpts{Position: pos.Vec3Middle(), SpawnReason: "natural", SpawnRandom: &r}
				s := tx.AddEntity(NewSheep(opts)).(*Sheep)
				colour := templateSheepColour(&template, id)
				if s.WoolColor() != tc.want[i] || colour != tc.want[i] || r.State() != want.State() || template.State() != want.State() {
					t.Errorf("%s seed %d produced natural/template colours %d/%d, want %d and matching random state", id, seed, s.WoolColor(), colour, tc.want[i])
				}
			}
		}
	})
}

func TestS34SpawnEggInheritance(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		spawn := tx.World().EntityRegistry().Config().SpawnEggOffspring
		for _, tamed := range []bool{false, true} {
			n := tx.AddEntity(opts.New(entityNautilusType, nautilusConfig{tamed: tamed}))
			child, ok := spawn(tx, n, nil).Entity(tx)
			if !ok || child.(*nautilus).Age() != -24000 || child.(*nautilus).b().tamed != tamed {
				t.Errorf("incorrect offspring for nautilus with tamed=%t", tamed)
			}
		}
		parent := tx.AddEntity(NewFox(opts)).(*Fox)
		first, other := addDespawnPlayer(tx, 1), addDespawnPlayer(tx, 2)
		parent.b().breeding.loveCause = first.H().UUID()
		for _, user := range []world.Entity{nil, first, other} {
			kit, ok := spawn(tx, parent, user).Entity(tx)
			want := []string{first.H().UUID().String()}
			if user == other {
				want = append(want, other.H().UUID().String())
			}
			if !ok || !mobBaby(kit) || !slices.Equal(kit.(*Fox).b().trusted, want) {
				t.Errorf("fox kit should trust %v exactly once", want)
			}
		}
	})
}

func TestS34CatSpawnVariants(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		for _, tc := range []struct {
			day, choices int
		}{{0, 11}, {4, 10}} {
			tx.World().SetTime(tc.day * 24000)
			r := vanilla.NewLegacyRandom(34)
			want := r
			variant := int(want.NextInt(int32(tc.choices)))
			sound := [...]string{"classic", "royal"}[want.NextInt(2)]
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, SpawnReason: "natural", SpawnRandom: &r}
			cat := tx.AddEntity(NewCat(opts)).(*Cat)
			if cat.Variant() != variant || cat.b().SoundVariant() != sound || r.State() != want.State() {
				t.Errorf("day %d produced cat variant %d/%s, want %d/%s and two draws", tc.day, cat.Variant(), cat.b().SoundVariant(), variant, sound)
			}
		}
	})
}
