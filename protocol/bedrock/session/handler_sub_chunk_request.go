package session

import (
	"fmt"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/world"
)

const maxSubChunkPart = min(maxSubChunkOffsets, maxSubChunkPerTick)

// SubChunkRequestHandler handles sub-chunk requests from the client. The server will respond with a packet containing
// the requested sub-chunks, once the connection has room for them: see loadChunks. A request for more than
// maxSubChunkPart sub-chunks is answered in parts of as many, each with a packet of its own.
type SubChunkRequestHandler struct{}

// Handle ...
func (*SubChunkRequestHandler) Handle(p proto.Packet, s *Session, _ *world.Tx, _ Controllable) error {
	pk := p.(*mc.SubChunkRequestPacket)
	if len(pk.Offsets) == 0 {
		return nil
	}
	if len(pk.Offsets) > maxHardQueuedSubChunks {
		return fmt.Errorf("too many sub-chunk offsets: %d", len(pk.Offsets))
	}
	remaining := maxHardQueuedSubChunks - s.subChunkOffsets
	if remaining <= 0 || len(s.subChunkQueue) >= maxSubChunkQueueLen {
		if s.conf.Log != nil {
			s.conf.Log.Debug("dropping sub-chunk request: queue limit reached", "queued_offsets", s.subChunkOffsets, "queued_requests", len(s.subChunkQueue))
		}
		return nil
	}
	offsets := dedupeSubChunkOffsets(pk.Offsets)
	if len(offsets) > remaining {
		offsets = offsets[:remaining]
	}
	parts := (len(offsets) + maxSubChunkPart - 1) / maxSubChunkPart
	if avail := maxSubChunkQueueLen - len(s.subChunkQueue); parts > avail {
		offsets = offsets[:avail*maxSubChunkPart]
	}
	cur := *pk
	cur.Offsets = offsets
	pk = &cur
	for len(pk.Offsets) > maxSubChunkPart {
		part, rest := *pk, *pk
		part.Offsets, rest.Offsets = pk.Offsets[:maxSubChunkPart:maxSubChunkPart], pk.Offsets[maxSubChunkPart:]
		s.subChunkQueue = append(s.subChunkQueue, &part)
		s.subChunkOffsets += len(part.Offsets)
		pk = &rest
	}
	s.subChunkQueue = append(s.subChunkQueue, pk)
	s.subChunkOffsets += len(pk.Offsets)
	return nil
}

func dedupeSubChunkOffsets(offsets []mc.SubChunkOffset) []mc.SubChunkOffset {
	if len(offsets) <= 1 {
		return offsets
	}
	seen := make(map[mc.SubChunkOffset]struct{}, len(offsets))
	out := make([]mc.SubChunkOffset, 0, len(offsets))
	for _, off := range offsets {
		if _, dup := seen[off]; dup {
			continue
		}
		seen[off] = struct{}{}
		out = append(out, off)
	}
	return out
}

// answerSubChunks answers a sub-chunk request of the client with the
// sub-chunks as they are now, and returns the bytes of chunks it took.
func (s *Session) answerSubChunks(pk *mc.SubChunkRequestPacket, tx *world.Tx) int {
	if dimID, _ := world.DimensionID(tx.World().Dimension()); pk.Dimension != int32(dimID) {
		// Outdated sub chunk request from a previous dimension.
		s.writePacket(&mc.SubChunkPacket{
			Dimension:       pk.Dimension,
			Position:        pk.Position,
			CacheEnabled:    s.conn.ClientCacheEnabled(),
			SubChunkEntries: []mc.SubChunkEntry{},
		})
		return 0
	}
	return s.ViewSubChunks(world.SubChunkPos(pk.Position), pk.Offsets, tx)
}
