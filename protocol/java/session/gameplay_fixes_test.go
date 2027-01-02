package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestRecipeBookPacketAndRoundTrip(t *testing.T) {
	pk := craftingRecipeBookPacket(nil)
	if !pk.Replace {
		t.Fatal("expected PlayS2CRecipeBookAddPacket.Replace = true")
	}
	w := java.NewWriter()
	pk.Encode(w)
	if w.Err() != nil {
		t.Fatalf("encode PlayS2CRecipeBookAddPacket: %v", w.Err())
	}
	var dec v777.PlayS2CRecipeBookAddPacket
	r := java.NewReader(w.B)
	dec.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode PlayS2CRecipeBookAddPacket err=%v rem=%d", r.Err(), r.Len())
	}
	if len(dec.Entries) != len(pk.Entries) {
		t.Fatalf("decoded %d recipe entries, want %d", len(dec.Entries), len(pk.Entries))
	}
	data := javadata.Latest()
	var checkSlotDisplay func(sd v777.SlotDisplay)
	checkSlotDisplay = func(sd v777.SlotDisplay) {
		switch sd.TypeID {
		case v777.SlotDisplayTag:
			if !data.HasTag("item", sd.Tag) {
				t.Fatalf("recipe book references unknown item tag %q", sd.Tag)
			}
		case v777.SlotDisplayComposite:
			for _, child := range sd.Contents {
				checkSlotDisplay(child)
			}
		}
	}
	for _, e := range dec.Entries {
		for _, sd := range e.Contents.Display.Ingredients {
			checkSlotDisplay(sd)
		}
		checkSlotDisplay(e.Contents.Display.Result)
		checkSlotDisplay(e.Contents.Display.CraftingStation)
	}
}

type creativeCloneControllable struct {
	round2Controllable
}

func (*creativeCloneControllable) GameMode() world.GameMode { return world.GameModeCreative }
func (c *creativeCloneControllable) BeginMenu(namer menu.Namer) *menu.Tx {
	return menu.Begin(menu.Opts{
		Tx:     c.tx,
		Owner:  c,
		Inv:    menu.Inventories{Main: c.inv, OffHand: c.offHand, Armour: c.armour, UI: c.ui},
		Menu:   c.menu,
		Viewer: c.s,
		Name:   namer,
	})
}

func TestCreativeCloneClickInChest(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.NewChest(), nil)

		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		_ = m.Inventory().SetItem(0, item.NewStack(item.Diamond{}, 3))
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 5
		s.menuMu.Unlock()

		c := &creativeCloneControllable{
			round2Controllable: round2Controllable{
				stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui},
				tx:               tx,
				menu:             m,
			},
		}
		err := s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 5,
			SlotNum:     0,
			ButtonNum:   2,
			ContainerIn: v777.ContainerInputClone,
		}, tx, c)
		if err != nil {
			t.Fatalf("handleContainerClick clone: %v", err)
		}
		cur, _ := s.ui.Item(menu.UICursor)
		if cur.Empty() || cur.Count() != 64 {
			t.Fatalf("cursor after creative clone = %v (count %d), want 64 diamonds", cur, cur.Count())
		}
		if _, ok := cur.Item().(item.Diamond); !ok {
			t.Fatalf("cursor item = %T, want item.Diamond", cur.Item())
		}
	})
}

func TestVillagerMetadataAndXPOrbMetadata(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		s, _ := newCapturingSession(t)
		v := tx.AddEntity(entity.NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*entity.Villager)
		v.SetProfession("minecraft:librarian")
		items := s.buildEntityMetadata(v)

		var gotVD *v777.EntityVillagerData
		for _, entry := range items {
			if entry.Index == 19 && entry.Serializer == v777.SerVillagerData {
				if vd, ok := entry.Value.(v777.EntityVillagerData); ok {
					gotVD = &vd
				}
			}
		}
		if gotVD == nil {
			t.Fatalf("missing VillagerData metadata at index 19: %+v", items)
		}
		wantProf, _ := s.table().VillagerProfessionID("minecraft:librarian")
		if gotVD.ProfessionID != wantProf {
			t.Fatalf("VillagerData.ProfessionID = %d, want %d (librarian)", gotVD.ProfessionID, wantProf)
		}

		orb := tx.AddEntity(entity.NewExperienceOrb(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}, 17))
		orbItems := s.buildEntityMetadata(orb)
		foundXP := false
		for _, entry := range orbItems {
			if entry.Index == 8 && entry.Serializer == v777.SerInt && entry.Value == int32(17) {
				foundXP = true
			}
		}
		if !foundXP {
			t.Fatalf("missing XP orb DATA_VALUE=17 at index 8: %+v", orbItems)
		}
	})
}

func TestRespawnRemovesPreRespawnEntities(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		s, cap := newCapturingSession(t)
		s.dim = world.Overworld
		drop := tx.AddEntity(entity.NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}, item.NewStack(item.Diamond{}, 1)))
		orb := tx.AddEntity(entity.NewExperienceOrb(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}, 7))
		s.ViewEntity(drop)
		s.ViewEntity(orb)
		_ = cap.drain()

		s.SendRespawn(mgl64.Vec3{0, 64, 0}, nil)
		pkts := cap.drain()
		removedCount := 0
		for _, pk := range pkts {
			if rm, ok := pk.(*v777.PlayS2CRemoveEntitiesPacket); ok {
				removedCount += len(rm.EntityIDs)
			}
		}
		if removedCount < 2 {
			t.Fatalf("expected PlayS2CRemoveEntitiesPacket for pre-respawn item & xp orb, got %d removed", removedCount)
		}
	})
}

func TestBellVolumeDoorSelfEchoAndAmethystSuppression(t *testing.T) {
	s, cap := newCapturingSession(t)

	// Bell sound volume must be 2.0.
	_, _, vol, _, ok := mapJavaSound(s.table(), sound.BellRing{})
	if !ok || vol != 2.0 {
		t.Fatalf("BellRing volume = %v (ok=%v), want 2.0", vol, ok)
	}

	// Door open sound suppressed when placingBlock is set (local JE client already plays it).
	s.extras().placingBlock.Store(true)
	s.emitSoundPacket(sound.DoorOpen{Block: block.WoodDoor{}}, mgl64.Vec3{0.5, 64.5, 0.5})
	s.extras().placingBlock.Store(false)
	if len(cap.drain()) != 0 {
		t.Fatal("expected DoorOpen self-echo to be suppressed while placingBlock=true")
	}

	// Amethyst cluster crack overlay and punch particles suppressed for breaking player.
	bp := cube.Pos{1, 64, 1}
	s.setBreaking(bp, cube.FaceUp)
	s.ViewBlockAction(bp, block.StartCrackAction{BreakTime: 100})
	s.ViewParticle(bp.Vec3(), particle.PunchBlock{Block: block.AmethystCluster{}, Face: cube.FaceUp})
	s.clearBreaking()
	if pkts := cap.drain(); len(pkts) != 0 {
		t.Fatalf("expected self crack overlay & PunchBlock suppression, got %d packets", len(pkts))
	}
}

func TestViewLightUpdateAndBrushableNBT(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		s, cap := newCapturingSession(t)
		s.dim = world.Overworld
		cp := world.ChunkPos{0, 0}
		s.loadedChunksMu.Lock()
		s.loadedChunks = map[world.ChunkPos]struct{}{cp: {}}
		s.loadedChunksMu.Unlock()

		col := &world.Column{Chunk: chunk.New(w.BlockRegistry(), world.Overworld.Range())}
		s.ViewLightUpdate(cp, world.Overworld, col)
		pkts := cap.drain()
		foundLight := false
		for _, pk := range pkts {
			if lu, ok := pk.(*v777.PlayS2CLightUpdatePacket); ok && lu.X == 0 && lu.Z == 0 {
				foundLight = true
			}
		}
		if !foundLight {
			t.Fatalf("expected PlayS2CLightUpdatePacket from ViewLightUpdate, got %#v", pkts)
		}
	})

	nbt := translateBlockEntityNBT("minecraft:brushable_block", map[string]any{
		"brush_direction": byte(1),
		"item":            map[string]any{"Name": "minecraft:diamond", "Count": byte(1)},
	})
	if dir, ok := nbt["hit_direction"].(byte); !ok || dir != 1 {
		t.Fatalf("brushable_block hit_direction = %#v, want byte(1)", nbt["hit_direction"])
	}
	if _, ok := nbt["item"].(map[string]any); !ok {
		t.Fatalf("brushable_block missing translated item tag: %#v", nbt)
	}
}

func TestFishingHookSpawnDataAndWardenJavaProtocol(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		s, cap := newCapturingSession(t)
		owner := tx.AddEntity(entity.NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}))
		s.ViewEntity(owner)
		ownerID, _ := s.lookupEntityID(owner.H())

		hook := tx.AddEntity(tx.World().EntityRegistry().Config().FishingHook(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}}, owner, item.NewStack(item.FishingRod{}, 1)))
		if got := s.entitySpawnData(hook); got != ownerID {
			t.Fatalf("fishing hook entitySpawnData = %d, want ownerID %d", got, ownerID)
		}

		// Warden sound.Event mapping & shriek ring particles.
		name, src, vol, _ := mapJavaEventSound(sound.Event{Name: "sonic_boom", Entity: "minecraft:warden"})
		if name != "minecraft:entity.warden.sonic_boom" || src != v777.SoundSourceHostile || vol != 3.0 {
			t.Fatalf("warden sonic_boom mapping = (%q, %d, %v)", name, src, vol)
		}
		atkName, _, _, _ := mapJavaEventSound(sound.Event{Name: "attack", Entity: "minecraft:warden"})
		if atkName != "minecraft:entity.warden.attack_impact" {
			t.Fatalf("warden attack mapping = %q, want entity.warden.attack_impact", atkName)
		}

		_ = cap.drain()
		s.emitSoundPacket(sound.Custom{Name: "block.sculk_shrieker.shriek", Volume: 2, Pitch: 0.8}, mgl64.Vec3{0.5, 64.5, 0.5})
		shriekParticles := 0
		for _, pk := range cap.drain() {
			if _, ok := pk.(*v777.PlayS2CLevelParticlesPacket); ok {
				shriekParticles++
			}
		}
		if shriekParticles != 10 {
			t.Fatalf("expected 10 shriek ring particles, got %d", shriekParticles)
		}
	})
}
