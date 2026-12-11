// Package v2259 checks the codecs of Bedrock protocol 2259 (1.26.70) of
// the net module against those of gophertunnel, as package interop checks
// those of 2193.
//
// It is a module of its own: interop pins gophertunnel v1.62.0, which
// speaks 2193, and this module pins the gophertunnel that speaks 2259,
// master at cd60f72a (2026-12-09) or later, which has the 1.26.70 layouts.
// The commands of interop run against 2259 from here:
//
//	cd net/interop/v2259
//	go run github.com/dm-vev/adamant/net/interop/cmd/protoimport -o ../../bedrock/proto/v2259/schema.txt
//	go run github.com/dm-vev/adamant/net/interop/cmd/constimport -pkg v2259 -o ../../bedrock/proto/v2259/consts.go
package v2259
