package session

import (
	"testing"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

func TestRequestAbilityHandlerFlyingValue(t *testing.T) {
	t.Parallel()
	h := RequestAbilityHandler{}
	s := newFlightTestSession()

	c := newFlightControllable(world.GameModeCreative)
	if err := h.Handle(&mc.RequestAbilityPacket{Ability: mc.AbilityFlyingIndex, Value: true}, s, nil, c); err != nil {
		t.Fatal(err)
	}
	if !c.askedToFly {
		t.Fatal("Value: true did not call StartFlying")
	}

	c.askedToFly = false
	c.flying = true
	if err := h.Handle(&mc.RequestAbilityPacket{Ability: mc.AbilityFlyingIndex, Value: false}, s, nil, c); err != nil {
		t.Fatal(err)
	}
	if c.askedToFly {
		t.Fatal("Value: false called StartFlying")
	}
	if c.flying {
		t.Fatal("Value: false did not call StopFlying")
	}

	c.askedToFly = false
	c.flying = true
	if err := h.Handle(&mc.RequestAbilityPacket{Ability: mc.AbilityFlyingIndex, Value: float32(1)}, s, nil, c); err != nil {
		t.Fatal(err)
	}
	if c.askedToFly || !c.flying {
		t.Fatalf("non-bool Value mutated flight state: askedToFly=%v flying=%v", c.askedToFly, c.flying)
	}

	c.askedToFly = false
	c.flying = true
	if err := h.Handle(&mc.RequestAbilityPacket{Ability: mc.AbilityMayFlyIndex, Value: false}, s, nil, c); err != nil {
		t.Fatal(err)
	}
	if c.askedToFly || !c.flying {
		t.Fatalf("unrelated ability mutated flight state: askedToFly=%v flying=%v", c.askedToFly, c.flying)
	}
}
