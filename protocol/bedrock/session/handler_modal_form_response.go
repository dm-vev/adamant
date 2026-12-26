package session

import (
	"bytes"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/player/form"
	"github.com/dm-vev/adamant/server/world"
)

// ModalFormResponseHandler handles the ModalFormResponse packet.
type ModalFormResponseHandler struct {
	mu        sync.Mutex
	forms     map[uint32]form.Form
	order     []uint32
	currentID atomic.Uint32
}

// Handle ...
func (h *ModalFormResponseHandler) Handle(p proto.Packet, _ *Session, tx *world.Tx, c Controllable) error {
	pk := p.(*mc.ModalFormResponsePacket)

	h.mu.Lock()
	f, ok := h.forms[pk.FormID]
	delete(h.forms, pk.FormID)
	if ok {
		for i, oid := range h.order {
			if oid == pk.FormID {
				h.order = append(h.order[:i], h.order[i+1:]...)
				break
			}
		}
	}
	h.mu.Unlock()

	resp, exists := pk.ResponseData.Value()
	cancelled := !exists || len(resp) == 0 || pk.CancelReason.Set || bytes.Equal(bytes.TrimSpace(resp), []byte("null"))
	if !ok && cancelled {
		// Sometimes the client seems to send a second response with no data, which would cause the player to be kicked
		// by the server. This should patch that.
		return nil
	}
	if cancelled {
		// The form was cancelled: The cross in the top right corner was clicked.
		resp = nil
	}
	if !ok {
		return fmt.Errorf("no form with ID %v currently opened", pk.FormID)
	}
	if err := f.SubmitJSON(resp, c, tx); err != nil {
		return fmt.Errorf("error submitting form data: %w", err)
	}
	return nil
}
