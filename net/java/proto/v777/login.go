package v777

import "github.com/dm-vev/adamant/net/java"

// HandshakeIntentionPacket is Handshake C2S 0x00 (minecraft:intention).
type HandshakeIntentionPacket struct {
	ProtocolVersion int32
	HostName        string
	Port            uint16
	Intention       int32
}

func (p *HandshakeIntentionPacket) ID() int32 { return HandshakeC2SIntention }
func (p *HandshakeIntentionPacket) Encode(w *java.Writer) {
	w.VarInt(p.ProtocolVersion)
	w.String(p.HostName)
	w.Uint16(p.Port)
	w.VarInt(p.Intention)
}
func (p *HandshakeIntentionPacket) Decode(r *java.Reader) {
	p.ProtocolVersion = r.VarInt()
	p.HostName = r.StringMax(255)
	p.Port = r.Uint16()
	p.Intention = r.VarInt()
}

// StatusRequestPacket is Status C2S 0x00 (minecraft:status_request).
type StatusRequestPacket struct{}

func (p *StatusRequestPacket) ID() int32           { return StatusC2SRequest }
func (p *StatusRequestPacket) Encode(*java.Writer) {}
func (p *StatusRequestPacket) Decode(*java.Reader) {}

// StatusResponsePacket is Status S2C 0x00 (minecraft:status_response).
type StatusResponsePacket struct {
	JSON string
}

func (p *StatusResponsePacket) ID() int32             { return StatusS2CResponse }
func (p *StatusResponsePacket) Encode(w *java.Writer) { w.String(p.JSON) }
func (p *StatusResponsePacket) Decode(r *java.Reader) { p.JSON = r.String() }

// StatusPingPacket is Status C2S 0x01 (minecraft:ping_request).
type StatusPingPacket struct {
	Time int64
}

func (p *StatusPingPacket) ID() int32             { return StatusC2SPing }
func (p *StatusPingPacket) Encode(w *java.Writer) { w.Int64(p.Time) }
func (p *StatusPingPacket) Decode(r *java.Reader) { p.Time = r.Int64() }

// StatusPongPacket is Status S2C 0x01 (minecraft:pong_response).
type StatusPongPacket struct {
	Time int64
}

func (p *StatusPongPacket) ID() int32             { return StatusS2CPong }
func (p *StatusPongPacket) Encode(w *java.Writer) { w.Int64(p.Time) }
func (p *StatusPongPacket) Decode(r *java.Reader) { p.Time = r.Int64() }

// LoginDisconnectPacket is Login S2C 0x00 (minecraft:login_disconnect).
// Reason is a JSON text component string (not NBT).
type LoginDisconnectPacket struct {
	ReasonJSON string
}

func (p *LoginDisconnectPacket) ID() int32             { return LoginS2CDisconnect }
func (p *LoginDisconnectPacket) Encode(w *java.Writer) { w.String(p.ReasonJSON) }
func (p *LoginDisconnectPacket) Decode(r *java.Reader) { p.ReasonJSON = r.StringMax(262144) }

// LoginHelloS2CPacket is Login S2C 0x01 (minecraft:hello), initiating encryption.
type LoginHelloS2CPacket struct {
	ServerID           string
	PublicKey          []byte
	Challenge          []byte
	ShouldAuthenticate bool
}

func (p *LoginHelloS2CPacket) ID() int32 { return LoginS2CHello }
func (p *LoginHelloS2CPacket) Encode(w *java.Writer) {
	w.String(p.ServerID)
	w.ByteArray(p.PublicKey)
	w.ByteArray(p.Challenge)
	w.Bool(p.ShouldAuthenticate)
}
func (p *LoginHelloS2CPacket) Decode(r *java.Reader) {
	p.ServerID = r.StringMax(20)
	p.PublicKey = r.ByteArray()
	p.Challenge = r.ByteArray()
	p.ShouldAuthenticate = r.Bool()
}

// LoginFinishedPacket is Login S2C 0x02 (minecraft:login_finished).
// In 26.3 it carries a trailing UUID sessionId after GameProfile.
type LoginFinishedPacket struct {
	Profile   GameProfile
	SessionID [16]byte
}

func (p *LoginFinishedPacket) ID() int32 { return LoginS2CFinished }
func (p *LoginFinishedPacket) Encode(w *java.Writer) {
	p.Profile.encode(w)
	w.UUID(p.SessionID)
}
func (p *LoginFinishedPacket) Decode(r *java.Reader) {
	p.Profile = decodeGameProfile(r)
	p.SessionID = r.UUID()
}

// LoginCompressionPacket is Login S2C 0x03 (minecraft:login_compression).
type LoginCompressionPacket struct {
	Threshold int32
}

func (p *LoginCompressionPacket) ID() int32             { return LoginS2CCompression }
func (p *LoginCompressionPacket) Encode(w *java.Writer) { w.VarInt(p.Threshold) }
func (p *LoginCompressionPacket) Decode(r *java.Reader) { p.Threshold = r.VarInt() }

// LoginCustomQueryPacket is Login S2C 0x04 (minecraft:custom_query).
type LoginCustomQueryPacket struct {
	TransactionID int32
	Channel       string
	Data          []byte
}

func (p *LoginCustomQueryPacket) ID() int32 { return LoginS2CCustomQuery }
func (p *LoginCustomQueryPacket) Encode(w *java.Writer) {
	w.VarInt(p.TransactionID)
	w.String(p.Channel)
	w.Bytes(p.Data)
}
func (p *LoginCustomQueryPacket) Decode(r *java.Reader) {
	p.TransactionID = r.VarInt()
	p.Channel = r.String()
	if r.Len() > 1048576 {
		r.Failf("v777: login custom query payload %d > 1048576", r.Len())
		return
	}
	p.Data = r.Bytes()
}

// LoginCookieRequestPacket is Login S2C 0x05 (minecraft:cookie_request).
type LoginCookieRequestPacket struct {
	Key string
}

func (p *LoginCookieRequestPacket) ID() int32             { return LoginS2CCookieReq }
func (p *LoginCookieRequestPacket) Encode(w *java.Writer) { w.String(p.Key) }
func (p *LoginCookieRequestPacket) Decode(r *java.Reader) { p.Key = r.String() }

// LoginHelloC2SPacket is Login C2S 0x00 (minecraft:hello).
type LoginHelloC2SPacket struct {
	Name      string
	ProfileID [16]byte
}

func (p *LoginHelloC2SPacket) ID() int32 { return LoginC2SHello }
func (p *LoginHelloC2SPacket) Encode(w *java.Writer) {
	w.String(p.Name)
	w.UUID(p.ProfileID)
}
func (p *LoginHelloC2SPacket) Decode(r *java.Reader) {
	p.Name = r.StringMax(16)
	p.ProfileID = r.UUID()
}

// LoginKeyPacket is Login C2S 0x01 (minecraft:key).
type LoginKeyPacket struct {
	KeyBytes           []byte
	EncryptedChallenge []byte
}

func (p *LoginKeyPacket) ID() int32 { return LoginC2SKey }
func (p *LoginKeyPacket) Encode(w *java.Writer) {
	w.ByteArray(p.KeyBytes)
	w.ByteArray(p.EncryptedChallenge)
}
func (p *LoginKeyPacket) Decode(r *java.Reader) {
	p.KeyBytes = r.ByteArrayMax(512)
	p.EncryptedChallenge = r.ByteArrayMax(512)
}

// LoginCustomQueryAnswerPacket is Login C2S 0x02 (minecraft:custom_query_answer).
type LoginCustomQueryAnswerPacket struct {
	TransactionID int32
	Payload       java.Optional[[]byte]
}

func (p *LoginCustomQueryAnswerPacket) ID() int32 { return LoginC2SCustomAnswer }
func (p *LoginCustomQueryAnswerPacket) Encode(w *java.Writer) {
	w.VarInt(p.TransactionID)
	w.Bool(p.Payload.Set)
	if p.Payload.Set {
		w.Bytes(p.Payload.Val)
	}
}
func (p *LoginCustomQueryAnswerPacket) Decode(r *java.Reader) {
	p.TransactionID = r.VarInt()
	if !r.Bool() || r.Err() != nil {
		p.Payload = java.Optional[[]byte]{}
		return
	}
	if r.Len() > 1048576 {
		r.Failf("v777: login custom query answer %d > 1048576", r.Len())
		return
	}
	p.Payload = java.Some(r.Bytes())
}

// LoginAcknowledgedPacket is Login C2S 0x03 (minecraft:login_acknowledged).
type LoginAcknowledgedPacket struct{}

func (p *LoginAcknowledgedPacket) ID() int32           { return LoginC2SAcknowledged }
func (p *LoginAcknowledgedPacket) Encode(*java.Writer) {}
func (p *LoginAcknowledgedPacket) Decode(*java.Reader) {}

// LoginCookieResponsePacket is Login C2S 0x04 (minecraft:cookie_response).
type LoginCookieResponsePacket struct {
	Key     string
	Payload java.Optional[[]byte]
}

func (p *LoginCookieResponsePacket) ID() int32 { return LoginC2SCookieResp }
func (p *LoginCookieResponsePacket) Encode(w *java.Writer) {
	w.String(p.Key)
	java.WriteOptional(w, p.Payload, (*java.Writer).ByteArray)
}
func (p *LoginCookieResponsePacket) Decode(r *java.Reader) {
	p.Key = r.String()
	p.Payload = java.ReadOptional(r, func(r *java.Reader) []byte { return r.ByteArrayMax(5120) })
}
