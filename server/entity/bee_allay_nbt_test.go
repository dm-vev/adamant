package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

func roundTripWildlifeNBT(t *testing.T, kind world.EntityType, cfg world.EntityConfig) any {
	t.Helper()
	var before world.EntityData
	cfg.Apply(&before)
	after, _ := roundTripComplexMobNBT(t, kind, &before)
	return after.Data
}

func TestWolfNBTRoundTrip(t *testing.T) {
	owner := uuid.UUID{0: 0xa1, 7: 2, 8: 0xbf, 15: 3}.String()
	for _, sitting := range []bool{true, false} {
		cfg := WolfBehaviourConfig{Variant: 7, CollarColor: 11, Tamed: true, OwnerUUID: owner, Sitting: sitting, Angry: !sitting}
		got := roundTripWildlifeNBT(t, entityWolfType, cfg).(*wolfBehaviour)
		if int(got.variant) != cfg.Variant || got.collarColor != cfg.CollarColor || !got.tamed || got.ownerUUID != owner {
			t.Errorf("wolf variant=%d collar=%d tamed=%t owner=%q", got.variant, got.collarColor, got.tamed, got.ownerUUID)
		}
		if got.orderedToSit != cfg.Sitting || got.inSittingPose != cfg.Sitting || got.angry() != cfg.Angry {
			t.Errorf("wolf ordered=%t sitting=%t angry=%t for sitting=%t", got.orderedToSit, got.inSittingPose, got.angry(), sitting)
		}
	}
}

func TestFoxNBTRoundTrip(t *testing.T) {
	trusted := []string{uuid.UUID{2}.String(), uuid.UUID{1}.String()}
	for _, sleeping := range []bool{true, false} {
		cfg := foxConfig{Variant: 1, Sleeping: sleeping, Crouching: !sleeping, Trusted: trusted}
		got := roundTripWildlifeNBT(t, entityFoxType, cfg).(*foxState)
		if got.variant != cfg.Variant || got.sleeping != cfg.Sleeping || got.crouching != cfg.Crouching || !slices.Equal(got.trusted, trusted) {
			t.Errorf("fox type=%d sleeping=%t crouching=%t trusted=%v, want %+v", got.variant, got.sleeping, got.crouching, got.trusted, cfg)
		}
	}
	for _, list := range []any{trusted, []any{nil, trusted[0], int32(42), trusted[1]}} {
		var data world.EntityData
		entityFoxType.DecodeNBT(map[string]any{"Trusted": list}, &data)
		if got := data.Data.(*foxState).trusted; !slices.Equal(got, trusted) {
			t.Errorf("Trusted from %T = %v, want %v", list, got, trusted)
		}
	}
}

func TestAllayNBTRoundTrip(t *testing.T) {
	player := uuid.UUID{3, 4, 5}
	cfg := allayBehaviourConfig{Held: item.NewStack(item.Diamond{}, 1), LikedPlayer: player.String(), Cooldown: 317}
	got := roundTripWildlifeNBT(t, entityAllayType, cfg).(*allayBehaviour)
	liked, ok := got.br.get(memLikedPlayer)
	// Structure NBT also retains component data on the decoded stack.
	if got.held.Item() != cfg.Held.Item() || got.held.Count() != cfg.Held.Count() || !ok || liked != player || got.duplicationCooldown != cfg.Cooldown {
		t.Errorf("allay held=%v liked=%v cooldown=%d", got.held, liked, got.duplicationCooldown)
	}
}

func TestBeeNBTRoundTrip(t *testing.T) {
	hive, flower := cube.Pos{-15, 71, 23}, cube.Pos{8, 65, -31}
	for _, nectar := range []bool{true, false} {
		cfg := beeConfig{Hive: &hive, Flower: &flower, HasNectar: nectar, HasStung: !nectar}
		got := roundTripWildlifeNBT(t, entityBeeType, cfg).(*beeBehaviour)
		if got.hive == nil || *got.hive != hive || got.flower == nil || *got.flower != flower || got.hasNectar != nectar || got.hasStung != cfg.HasStung {
			t.Errorf("bee hive=%v flower=%v nectar=%t stung=%t for nectar=%t", got.hive, got.flower, got.hasNectar, got.hasStung, nectar)
		}
	}
}

func TestDolphinNBTRoundTrip(t *testing.T) {
	cfg := oceanWildlifeConfig{id: dolphinType.id, maxHealth: dolphinType.maxHealth, hasTreasure: true, gotFish: true,
		treasureX: -213, treasureY: 38, treasureZ: 115, moistness: 913}
	got := roundTripWildlifeNBT(t, dolphinType, cfg).(*oceanWildlifeBehaviour)
	pos := cube.Pos{got.treasureX, got.treasureY, got.treasureZ}
	want := cube.Pos{cfg.treasureX, cfg.treasureY, cfg.treasureZ}
	if !got.hasTreasure || !got.gotFish || pos != want || got.moistness != cfg.moistness {
		t.Errorf("dolphin hasTreasure=%t gotFish=%t treasure=%v moistness=%d", got.hasTreasure, got.gotFish, pos, got.moistness)
	}
}
