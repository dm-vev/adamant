package session

import (
	"fmt"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

const maxBlobStatusHashes = 2 * maxPendingBlobs

// ClientCacheBlobStatusHandler handles the ClientCacheBlobStatus packet.
type ClientCacheBlobStatusHandler struct {
}

// Handle ...
func (c *ClientCacheBlobStatusHandler) Handle(p proto.Packet, s *Session, _ *world.Tx, _ Controllable) error {
	pk := p.(*mc.ClientCacheBlobStatusPacket)
	if len(pk.HitHashes) > maxBlobStatusHashes || len(pk.MissHashes) > maxBlobStatusHashes-len(pk.HitHashes) {
		return fmt.Errorf("too many cache blob status hashes: %d hits, %d misses", len(pk.HitHashes), len(pk.MissHashes))
	}

	s.blobMu.Lock()
	blobs := make([]mc.CacheBlob, 0, min(len(pk.MissHashes), len(s.blobs)))
	var resolved map[uint64]struct{}
	if len(s.openChunkTransactions) > 0 && len(s.blobs) > 0 && (len(pk.HitHashes) > 0 || len(pk.MissHashes) > 0) {
		resolved = make(map[uint64]struct{}, min(len(pk.HitHashes)+len(pk.MissHashes), len(s.blobs)))
	}
	for _, hit := range pk.HitHashes {
		if _, ok := s.blobs[hit]; !ok {
			continue
		}
		delete(s.blobs, hit)
		if resolved != nil {
			resolved[hit] = struct{}{}
		}
	}
	for _, miss := range pk.MissHashes {
		blob, ok := s.blobs[miss]
		if !ok {
			continue
		}
		blobs = append(blobs, mc.CacheBlob{Hash: miss, Payload: blob})
		s.chunkBytes += len(blob)
		delete(s.blobs, miss)
		if resolved != nil {
			resolved[miss] = struct{}{}
		}
	}
	if len(resolved) > 0 {
		n := 0
		for _, m := range s.openChunkTransactions {
			for hash := range resolved {
				delete(m, hash)
			}
			if len(m) != 0 {
				s.openChunkTransactions[n] = m
				n++
			}
		}
		clear(s.openChunkTransactions[n:])
		s.openChunkTransactions = s.openChunkTransactions[:n]
	}
	s.blobMu.Unlock()

	if len(blobs) > 0 {
		s.writePacket(&mc.ClientCacheMissResponsePacket{Blobs: blobs})
	}
	return nil
}
