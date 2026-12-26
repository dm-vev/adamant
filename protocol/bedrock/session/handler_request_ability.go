package session

import (
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

// RequestAbilityHandler handles the RequestAbility packet.
type RequestAbilityHandler struct{}

// Handle ...
func (a RequestAbilityHandler) Handle(p proto.Packet, s *Session, _ *world.Tx, c Controllable) error {
	pk := p.(*mc.RequestAbilityPacket)
	if pk.Ability == mc.AbilityFlyingIndex {
		flying, ok := pk.Value.(bool)
		if !ok {
			return nil
		}
		if flying {
			// The game refuses a flight the game mode does not allow.
			c.StartFlying()
		} else {
			c.StopFlying()
		}
	}
	return nil
}
