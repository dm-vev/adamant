package session

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/world"
)

const playerSkinCooldown = 2 * time.Second

// PlayerSkinHandler handles the PlayerSkin packet.
type PlayerSkinHandler struct {
	mu   sync.Mutex
	last time.Time
}

// Handle ...
func (h *PlayerSkinHandler) Handle(p proto.Packet, s *Session, _ *world.Tx, c Controllable) error {
	pk := p.(*mc.PlayerSkinPacket)
	now := time.Now()
	h.mu.Lock()
	if !h.last.IsZero() && now.Sub(h.last) < playerSkinCooldown {
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()

	sk := protocolToSkin(pk.Skin)
	current := c.Skin()
	if s.tables().proto.Number >= protocol2225 {
		// A client of 2225 sends no PlayFab ID in its skin: the player keeps
		// its own, which the player list tells.
		sk.PlayFabID = current.PlayFabID
	}
	if skinDigest(sk) == skinDigest(current) {
		return nil
	}
	h.mu.Lock()
	if !h.last.IsZero() && now.Sub(h.last) < playerSkinCooldown {
		h.mu.Unlock()
		return nil
	}
	h.last = now
	h.mu.Unlock()
	c.SetSkin(sk)
	return nil
}

func skinDigest(sk skin.Skin) [sha256.Size]byte {
	h := sha256.New()
	var buf [8]byte
	writeInt := func(v int) {
		binary.LittleEndian.PutUint64(buf[:], uint64(v))
		h.Write(buf[:])
	}
	writeBytes := func(b []byte) {
		writeInt(len(b))
		h.Write(b)
	}
	writeString := func(s string) {
		writeInt(len(s))
		_, _ = h.Write([]byte(s))
	}
	b := sk.Bounds()
	writeInt(b.Dx())
	writeInt(b.Dy())
	writeBytes(sk.Pix)
	if sk.Persona {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	writeBytes(sk.Model)
	writeBytes(sk.ModelConfig.Encode())
	writeString(sk.PlayFabID)
	writeString(sk.FullID)
	cb := sk.Cape.Bounds()
	writeInt(cb.Dx())
	writeInt(cb.Dy())
	writeBytes(sk.Cape.Pix)
	writeInt(len(sk.Animations))
	for _, a := range sk.Animations {
		ab := a.Bounds()
		writeInt(int(a.Type()))
		writeInt(ab.Dx())
		writeInt(ab.Dy())
		writeInt(a.FrameCount)
		writeInt(a.AnimationExpression)
		writeBytes(a.Pix)
	}
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}
