// Package v2259 holds the packets of Bedrock protocol 2259 (1.26.70) and
// their codecs, generated from schema.txt, which protoimport writes from
// the codecs of gophertunnel (net/interop/v2259), corrected where they
// differ from Mojang's protocol documentation. Codecs the schema cannot
// describe are written by hand in the hand*.go files, those of protocol
// 2225 with what 2259 changed of them. A packet whose codec is not
// complete keeps its fields as bytes; Raw reports it.
package v2259

//go:generate go run ../gen -schema schema.txt -o packets.go -pkg v2259

// Protocol and Version are the number of the protocol and the version of
// the game it is of.
const (
	Protocol = 2259
	Version  = "1.26.70"
)
