// Package codec translates canonical Java 26.3 (protocol 777) packets to and
// from other Java Edition wire protocols (775 for 26.1–26.1.2, 776 for 26.2,
// 778 for 26.4, 779 for 26.4.1).
package codec

import (
	"fmt"
	"sync"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

// State identifies the protocol phase of a Java Edition connection.
type State uint8

const (
	// StateLogin covers login S2C/C2S packets after Handshake.
	StateLogin State = iota
	// StateConfig covers configuration S2C/C2S packets between LoginAcknowledged and FinishConfiguration.
	StateConfig
	// StatePlay covers gameplay S2C/C2S packets after FinishConfiguration.
	StatePlay
)

// Codec encodes canonical v777 packets onto one Java protocol's wire format
// and decodes incoming packets from that wire format into v777 equivalents.
//
// Registry-backed numeric IDs inside DataComponent, ParticleOptions,
// HashedStack, and Commands packets remain in the target protocol's registry ID
// space (resolved per connection via javadata.Table); legacy codecs use those
// target-protocol IDs to dispatch wire payload formats and translate packet
// IDs/fields.
type Codec struct {
	// Number is the protocol version exchanged during Handshake (775–779).
	Number int32
	// Version is the primary release string for this protocol.
	Version string

	encode func(w *java.Writer, state State, pk v777.Packet) (wireID int32, send bool, err error)
	decode func(state State, wireID int32, body []byte) (v777.Packet, error)
	wireID func(state State, v777ID int32) (int32, bool)
}

const maxPooledWriterCap = 256 << 10

var writerPool = sync.Pool{
	New: func() any { return java.NewWriter() },
}

func getWriter() *java.Writer {
	w := writerPool.Get().(*java.Writer)
	w.Reset()
	return w
}

func putWriter(w *java.Writer) {
	if cap(w.B) > maxPooledWriterCap {
		return
	}
	w.Reset()
	writerPool.Put(w)
}

var (
	// V775 speaks Java Edition 26.1–26.1.2 (protocol 775).
	V775 = &Codec{Number: 775, Version: "26.1.2", encode: encode775, decode: decode775, wireID: wireID775776}
	// V776 speaks Java Edition 26.2 (protocol 776).
	V776 = &Codec{Number: 776, Version: "26.2", encode: encode776, decode: decode776, wireID: wireID775776}
	// V777 speaks Java Edition 26.3 (protocol 777), the canonical model protocol.
	V777 = &Codec{Number: 777, Version: "26.3", encode: encode777, decode: decode777, wireID: wireID777}
	// V778 speaks Java Edition 26.4 (protocol 778).
	V778 = &Codec{Number: 778, Version: "26.4", encode: encode778, decode: decode778, wireID: wireID778779}
	// V779 speaks Java Edition 26.4.1 (protocol 779).
	V779 = &Codec{Number: 779, Version: "26.4.1", encode: encode779, decode: decode779, wireID: wireID778779}

	all = []*Codec{V775, V776, V777, V778, V779}
)

// All returns all registered Java wire codecs, oldest first.
func All() []*Codec {
	return append([]*Codec(nil), all...)
}

// ByNumber looks up the Codec for a Java protocol number.
func ByNumber(protocol int32) (*Codec, bool) {
	for _, c := range all {
		if c.Number == protocol {
			return c, true
		}
	}
	return nil, false
}

// WireID maps a canonical v777 packet ID in state to this protocol's wire ID,
// returning false if the packet does not exist on this protocol.
func (c *Codec) WireID(state State, v777ID int32) (int32, bool) {
	if c != nil && c.wireID != nil {
		return c.wireID(state, v777ID)
	}
	return v777ID, true
}

// EncodePacket encodes pk (in canonical v777 model form) for state, returning
// the protocol-specific wire ID, encoded payload bytes, and whether the packet
// exists on this protocol (send == false skips writing safely).
func (c *Codec) EncodePacket(state State, pk v777.Packet) (wireID int32, body []byte, send bool, err error) {
	if pk == nil {
		return 0, nil, false, nil
	}
	var w java.Writer
	id, send, err := c.encodeInto(&w, state, pk)
	if err != nil || !send {
		return 0, nil, false, err
	}
	return id, w.B, true, nil
}

func (c *Codec) encodeInto(w *java.Writer, state State, pk v777.Packet) (wireID int32, send bool, err error) {
	if c == nil || c.Number < 778 {
		if _, isMotion := pk.(*PlayS2CAddEntityMotionPacket); isMotion {
			return 0, false, nil
		}
	}
	if c != nil && c.encode != nil {
		return c.encode(w, state, pk)
	}
	pk.Encode(w)
	if err := w.Err(); err != nil {
		return 0, false, fmt.Errorf("encode %T: %w", pk, err)
	}
	return pk.ID(), true, nil
}

// WritePacket encodes pk in state for this protocol and writes it to conn.
func (c *Codec) WritePacket(conn *java.Conn, state State, pk v777.Packet) error {
	if pk == nil {
		return nil
	}
	w := getWriter()
	defer putWriter(w)
	id, send, err := c.encodeInto(w, state, pk)
	if err != nil || !send {
		return err
	}
	return conn.WritePacket(id, w.B)
}

// CanonicalC2SID maps an incoming wire packet ID in state to its canonical
// v777 C2S packet ID (or returns wireID unchanged when identical).
func (c *Codec) CanonicalC2SID(state State, wireID int32) int32 {
	if c != nil && state == StatePlay && (c.Number == 775 || c.Number == 776) {
		return canonicalPlayC2SID775776(wireID)
	}
	return wireID
}

// EncodedDataComponentSize returns the encoded wire byte length of comp for
// this codec's protocol version.
func (c *Codec) EncodedDataComponentSize(comp v777.DataComponent) (int, error) {
	if comp.Value == nil && comp.Raw != nil {
		return len(comp.Raw), nil
	}
	w := getWriter()
	defer putWriter(w)
	var mapComp func(int32) int32
	if c != nil {
		switch c.Number {
		case 775, 776:
			mapComp = mapComponent775776
		case 778, 779:
			mapComp = mapComponent778779
		}
	}
	v777.EncodeDataComponentValueWith(w, comp, mapComp)
	if err := w.Err(); err != nil {
		return 0, err
	}
	return w.Len(), nil
}

// DecodePacket decodes an incoming packet from state into a canonical v777
// packet. A nil packet with nil error indicates an ignored/no-op client packet.
func (c *Codec) DecodePacket(state State, wireID int32, body []byte) (v777.Packet, error) {
	if c != nil && c.decode != nil {
		return c.decode(state, wireID, body)
	}
	return nil, nil
}
