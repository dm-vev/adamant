package session

import (
	"encoding/base64"
	"encoding/json"
	"image"
	"math"

	"github.com/dm-vev/adamant/net/bedrock/login"
	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/protocol/bedrock/netconn"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/google/uuid"
)

// A skin is what a client says it is: the functions below trust nothing in
// it. A texture that does not fill its size exactly becomes the empty one,
// as BDS makes it, a cape or an animation that does not becomes none, and
// geometry that is no JSON is left out. Every skin a session holds goes to
// other clients as one they can read, whatever a client sent.

const (
	maxSkinGeometryLen      = 256 << 10
	maxSkinResourcePatchLen = 64 << 10
	maxSkinPlayFabLen       = 64
	maxSkinFullIDLen        = 256
)

func clampString(s string, maxLen int) string {
	if len(s) > maxLen {
		return ""
	}
	return s
}

// ClientSkin returns the skin of the client data of a login.
func ClientSkin(data login.ClientData) skin.Skin {
	pix, _ := base64.StdEncoding.DecodeString(data.SkinData)
	s := skin.FromPixels(data.SkinImageWidth, data.SkinImageHeight, pix, data.PersonaSkin)
	if len(data.SkinGeometry) <= base64.StdEncoding.EncodedLen(maxSkinGeometryLen) {
		if geometry, err := base64.StdEncoding.DecodeString(data.SkinGeometry); err == nil && len(geometry) <= maxSkinGeometryLen && json.Valid(geometry) {
			s.Model = geometry
		}
	}
	if len(data.SkinResourcePatch) <= base64.StdEncoding.EncodedLen(maxSkinResourcePatchLen) {
		if patch, err := base64.StdEncoding.DecodeString(data.SkinResourcePatch); err == nil && len(patch) <= maxSkinResourcePatchLen {
			s.ModelConfig, _ = skin.DecodeModelConfig(patch)
		}
	}
	s.PlayFabID = clampString(data.PlayFabID, maxSkinPlayFabLen)
	s.FullID = clampString(data.SkinID, maxSkinFullIDLen)

	capePix, _ := base64.StdEncoding.DecodeString(data.CapeData)
	s.Cape = skin.CapeFromPixels(data.CapeImageWidth, data.CapeImageHeight, capePix)
	for _, a := range data.AnimatedImageData {
		t, ok := animationType(int64(a.Type))
		if !ok || len(s.Animations) == skin.MaxAnimations {
			continue
		}
		animPix, _ := base64.StdEncoding.DecodeString(a.Image)
		if anim, ok := skin.AnimationFromPixels(a.ImageWidth, a.ImageHeight, animPix, t, frameCount(a.Frames), a.AnimationExpression); ok {
			s.Animations = append(s.Animations, anim)
		}
	}
	return s
}

// protocolToSkin returns the skin a PlayerSkin packet carries.
func protocolToSkin(sk mc.Skin) skin.Skin {
	s := skin.FromPixels(int(sk.SkinImageWidth), int(sk.SkinImageHeight), sk.SkinData, sk.PersonaSkin)
	if len(sk.SkinGeometry) <= maxSkinGeometryLen && json.Valid(sk.SkinGeometry) {
		s.Model = append([]byte(nil), sk.SkinGeometry...)
	}
	if len(sk.SkinResourcePatch) <= maxSkinResourcePatchLen {
		s.ModelConfig, _ = skin.DecodeModelConfig(sk.SkinResourcePatch)
	}
	s.PlayFabID = clampString(sk.PlayFabID, maxSkinPlayFabLen)
	s.FullID = clampString(sk.FullID, maxSkinFullIDLen)

	s.Cape = skin.CapeFromPixels(int(sk.CapeImageWidth), int(sk.CapeImageHeight), sk.CapeData)
	for _, a := range sk.Animations {
		t, ok := animationType(int64(a.AnimationType))
		if !ok || len(s.Animations) == skin.MaxAnimations {
			continue
		}
		if anim, ok := skin.AnimationFromPixels(int(a.ImageWidth), int(a.ImageHeight), a.ImageData, t, frameCount(float64(a.FrameCount)), int(a.ExpressionType)); ok {
			s.Animations = append(s.Animations, anim)
		}
	}
	return s
}

// animationType returns the animation type of the protocol's, and false for
// one the game does not know.
func animationType(t int64) (skin.AnimationType, bool) {
	switch t {
	case mc.SkinAnimationHead:
		return skin.AnimationHead, true
	case mc.SkinAnimationBody32x32:
		return skin.AnimationBody32x32, true
	case mc.SkinAnimationBody128x128:
		return skin.AnimationBody128x128, true
	}
	return 0, false
}

// frameCount returns the frames a client names as an int, zero for a count
// out of the range of one.
func frameCount(f float64) int {
	if !(f >= 1 && f <= math.MaxInt32) {
		return 0
	}
	return int(f)
}

// skinToProtocol returns a skin as the protocol holds it, its geometry of
// the engine of version engine. A texture whose pixels do not fill it,
// which a skin changed by hand may have, goes as the empty one, so that
// what goes to a client is always one it can read.
func skinToProtocol(s skin.Skin, engine string) mc.Skin {
	var animations []mc.SkinAnimation
	for _, animation := range s.Animations {
		if !fills(animation.Bounds(), animation.Pix) {
			continue
		}
		protocolAnim := mc.SkinAnimation{
			ImageWidth:     uint32(animation.Bounds().Dx()),
			ImageHeight:    uint32(animation.Bounds().Dy()),
			ImageData:      animation.Pix,
			FrameCount:     float32(animation.FrameCount),
			ExpressionType: uint32(animation.AnimationExpression),
		}
		switch animation.Type() {
		case skin.AnimationHead:
			protocolAnim.AnimationType = mc.SkinAnimationHead
		case skin.AnimationBody32x32:
			protocolAnim.AnimationType = mc.SkinAnimationBody32x32
		case skin.AnimationBody128x128:
			protocolAnim.AnimationType = mc.SkinAnimationBody128x128
		}
		animations = append(animations, protocolAnim)
	}
	bounds, pix := s.Bounds(), s.Pix
	if !fills(bounds, pix) {
		bounds, pix = image.Rectangle{}, nil
	}
	capeBounds, capePix := s.Cape.Bounds(), s.Cape.Pix
	if !fills(capeBounds, capePix) {
		capeBounds, capePix = image.Rectangle{}, nil
	}

	fullID := clampString(s.FullID, maxSkinFullIDLen)
	if fullID == "" {
		fullID = uuid.New().String()
	}
	model := s.Model
	if len(model) == 0 || len(model) > maxSkinGeometryLen {
		model = []byte("{}")
	}
	return mc.Skin{
		PlayFabID:                 clampString(s.PlayFabID, maxSkinPlayFabLen),
		SkinID:                    uuid.New().String(),
		SkinResourcePatch:         s.ModelConfig.Encode(),
		SkinImageWidth:            uint32(bounds.Dx()),
		SkinImageHeight:           uint32(bounds.Dy()),
		SkinData:                  pix,
		CapeImageWidth:            uint32(capeBounds.Dx()),
		CapeImageHeight:           uint32(capeBounds.Dy()),
		CapeData:                  capePix,
		SkinGeometry:              model,
		PersonaSkin:               s.Persona,
		CapeID:                    uuid.New().String(),
		FullID:                    fullID,
		Animations:                animations,
		Trusted:                   proto.Some(true),
		OverrideAppearance:        true,
		GeometryDataEngineVersion: []byte(engine),
	}
}

// fills reports whether pix holds exactly the RGBA values of a texture of
// the bounds.
func fills(b image.Rectangle, pix []byte) bool {
	w, h := b.Dx(), b.Dy()
	return w >= 0 && h >= 0 && (w == 0 || h <= math.MaxInt/4/w) && w*h*4 == len(pix)
}

// newListEntry returns the PlayerList packet adding the player of the
// session with a skin, for every session.
func (s *Session) newListEntry(sk skin.Skin) *netconn.Shared {
	return s.newListEntryWithSkin(clampString(sk.PlayFabID, maxSkinPlayFabLen), skinToProtocol(sk, s.primary().Version))
}

func (s *Session) newListEntryWithSkin(playFabID string, protoSkin mc.Skin) *netconn.Shared {
	return &netconn.Shared{Packet: &mc.PlayerListPacket{Entries: []mc.PlayerListEntry{{
		ActionType:     mc.PlayerListActionAdd,
		UUID:           s.ent.UUID(),
		EntityUniqueID: s.ent.UniqueID(),
		Username:       s.conn.IdentityData().DisplayName,
		XUID:           s.conn.IdentityData().XUID,
		PlayFabID:      playFabID,
		BuildPlatform:  int32(mc.DeviceUnknown),
		Skin:           protoSkin,
	}}}}
}

// playerListEntry returns the PlayerList packet adding the player of the
// session, made with an empty skin for a session that never set one.
func (s *Session) playerListEntry() *netconn.Shared {
	if p := s.listEntry.Load(); p != nil {
		return p
	}
	s.listEntry.CompareAndSwap(nil, s.newListEntry(skin.Skin{}))
	return s.listEntry.Load()
}

// ShowSkin shows every session the new skin of the player of the session,
// whether it sees the player or only lists it, with one PlayerSkin encoded
// once, and lists the player with it for sessions that join later.
func (s *Session) ShowSkin(sk skin.Skin) {
	if s == nop {
		return
	}
	protoSkin := skinToProtocol(sk, s.primary().Version)
	s.listEntry.Store(s.newListEntryWithSkin(protoSkin.PlayFabID, protoSkin))
	pk := &netconn.Shared{Packet: &mc.PlayerSkinPacket{UUID: s.ent.UUID(), Skin: protoSkin}}
	for _, p := range s.roster().Players() {
		if other, ok := p.Client.(*Session); ok {
			other.writePacket(pk)
		}
	}
}
