package session

import (
	"fmt"
	"sync"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/player/dialogue"
	"github.com/dm-vev/adamant/server/world"
)

// NPCRequestHandler handles the NPCRequest packet.
type NPCRequestHandler struct {
	// mu guards dialogue state accessed by network handlers and gameplay goroutines.
	mu sync.Mutex

	dialogue        *dialogue.Dialogue
	entityRuntimeID uint64
	entityUniqueID  uint64
}

// Handle ...
func (h *NPCRequestHandler) Handle(p proto.Packet, s *Session, tx *world.Tx, c Controllable) error {
	pk := p.(*mc.NPCRequestPacket)
	h.mu.Lock()
	dialoguePtr := h.dialogue
	entityRuntimeID := h.entityRuntimeID
	h.mu.Unlock()
	if dialoguePtr == nil || entityRuntimeID == 0 || pk.EntityRuntimeID != entityRuntimeID {
		// Dialogue was closed or replaced before the response arrived, or targets another entity.
		return nil
	}
	dialogue := *dialoguePtr
	switch pk.RequestType {
	case mc.NPCRequestActionExecuteAction:
		if err := dialogue.Submit(uint(pk.ActionType), c, tx); err != nil {
			return fmt.Errorf("error submitting dialogue: %w", err)
		}
	case mc.NPCRequestActionExecuteClosingCommands:
		dialogue.Close(c, tx)
		h.mu.Lock()
		if h.dialogue == dialoguePtr {
			h.dialogue = nil
			h.entityRuntimeID = 0
			h.entityUniqueID = 0
		}
		h.mu.Unlock()
	}
	return nil
}
