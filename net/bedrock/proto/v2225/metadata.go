package v2225

// Positions as the packets hold them.
type (
	// BlockPos is the position of a block.
	BlockPos = [3]int32
	// ChunkPos is the position of a chunk column.
	ChunkPos = [2]int32
	// SubChunkPos is the position of a sub-chunk.
	SubChunkPos = [3]int32
)

// NewMetadata returns metadata with the flags of an entity all unset.
func NewMetadata() Metadata {
	return Metadata{
		EntityDataKeyFlags:       int64(0),
		EntityDataKeyFlagsTwo:    int64(0),
		EntityDataKeyPlayerFlags: byte(0),
	}
}

// SetFlag sets the flag of an index in the flags of a key.
func (m Metadata) SetFlag(key uint32, index uint8) {
	switch key {
	case EntityDataKeyPlayerFlags:
		v, _ := m[key].(byte)
		m[key] = v | 1<<index
	default:
		v, _ := m[key].(int64)
		m[key] = v | 1<<int64(index)
	}
}

// UnsetFlag unsets the flag of an index in the flags of a key.
func (m Metadata) UnsetFlag(key uint32, index uint8) {
	switch key {
	case EntityDataKeyPlayerFlags:
		if v, ok := m[key].(byte); ok {
			m[key] = v &^ (1 << index)
		}
	default:
		if v, ok := m[key].(int64); ok {
			m[key] = v &^ (1 << int64(index))
		}
	}
}

// Flag reports whether the flag of an index in the flags of a key is set.
func (m Metadata) Flag(key uint32, index uint8) bool {
	switch key {
	case EntityDataKeyPlayerFlags:
		v, _ := m[key].(byte)
		return v&(1<<index) != 0
	default:
		v, _ := m[key].(int64)
		return v&(1<<int64(index)) != 0
	}
}
