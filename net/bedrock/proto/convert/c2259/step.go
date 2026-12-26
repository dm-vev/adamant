// Package c2259 converts the packets of protocol 2259 (1.26.70) to and
// from those of 2225 (1.26.60 and 1.26.61), the protocol before it. It
// converts layouts and enum values; blocks, items and biomes are mapped by
// the adapter.
package c2259

//go:generate go run ../../gen -compare ../../v2225/schema.txt -schema ../../v2259/schema.txt -from github.com/dm-vev/adamant/net/bedrock/proto/v2225 -to github.com/dm-vev/adamant/net/bedrock/proto/v2259 -pkg c2259 -o same_gen.go -convert convert_gen.go

import (
	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2259"
)

// From and To are the protocols of the step: 2225 and 2259 after it.
const From, To = v2225.Protocol, v2259.Protocol

// Up converts a packet of 2225 to the packets of 2259 that carry it.
func Up(pk proto.Packet) []proto.Packet {
	if Same(pk.ID()) {
		return []proto.Packet{pk}
	}
	if out, ok := upPacket(pk); ok {
		return []proto.Packet{out}
	}
	return nil
}

// Down converts a packet of 2259 to the packets of 2225 that carry it.
func Down(pk proto.Packet) []proto.Packet {
	if !downValues(pk) {
		return nil
	}
	if Same(pk.ID()) {
		return []proto.Packet{pk}
	}
	if out, ok := downPacket(pk); ok {
		return []proto.Packet{out}
	}
	return nil
}

// DownKeeps reports whether Down returns a packet of 2259 as it is.
func DownKeeps(pk proto.Packet) bool { return Same(pk.ID()) && downValues(pk) }
