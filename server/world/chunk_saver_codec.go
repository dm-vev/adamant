package world

import (
	"fmt"
	"slices"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// encodedColumn is a column encoded as a provider stores it: its blocks and
// biomes with chunk.DiskEncoding, its entities and block entities as little
// endian NBT.
type encodedColumn struct {
	blocks         chunk.SerialisedData
	entities       []encodedEntity
	blockEntities  []encodedBlockEntity
	ticks          []chunk.SavedScheduledTick
	postProcessing [][]uint16
	inhabitedTime  uint64
	components     []byte
	size           int
}

type encodedEntity struct {
	id   int64
	data []byte
}

type encodedBlockEntity struct {
	pos  cube.Pos
	data []byte
}

// encodeColumn encodes col. It only reads col.
func encodeColumn(col *chunk.Column) (*encodedColumn, error) {
	enc := &encodedColumn{
		blocks:         chunk.Encode(col.Chunk, chunk.DiskEncoding),
		ticks:          slices.Clone(col.ScheduledTicks),
		postProcessing: clonePostProcessing(col.PostProcessing),
		inhabitedTime:  col.InhabitedTime,
	}
	for _, sub := range enc.blocks.SubChunks {
		enc.size += len(sub)
	}
	enc.size += len(enc.blocks.Biomes) + 64*len(enc.ticks)
	for _, e := range col.Entities {
		b, err := nbt.MarshalEncoding(e.Data, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode entity %d: %w", e.ID, err)
		}
		enc.entities = append(enc.entities, encodedEntity{id: e.ID, data: b})
		enc.size += len(b)
	}
	for _, be := range col.BlockEntities {
		b, err := nbt.MarshalEncoding(be.Data, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode block entity at %v: %w", be.Pos, err)
		}
		enc.blockEntities = append(enc.blockEntities, encodedBlockEntity{pos: be.Pos, data: b})
		enc.size += len(b)
	}
	if len(col.Components) > 0 {
		b, err := nbt.MarshalEncoding(col.Components, nbt.LittleEndian)
		if err != nil {
			return nil, fmt.Errorf("encode chunk ECS components: %w", err)
		}
		enc.components = b
		enc.size += len(b)
	}
	return enc, nil
}

// decode decodes the column encoded, as a provider reads back the column
// it stored.
func (enc *encodedColumn) decode(br BlockRegistry, r cube.Range) (*chunk.Column, error) {
	c, err := chunk.DiskDecode(br, enc.blocks, r)
	if err != nil {
		return nil, fmt.Errorf("decode chunk data: %w", err)
	}
	col := &chunk.Column{
		Chunk:          c,
		Entities:       make([]chunk.Entity, 0, len(enc.entities)),
		BlockEntities:  make([]chunk.BlockEntity, 0, len(enc.blockEntities)),
		ScheduledTicks: slices.Clone(enc.ticks),
		PostProcessing: clonePostProcessing(enc.postProcessing),
		InhabitedTime:  enc.inhabitedTime,
	}
	for _, e := range enc.entities {
		ent := chunk.Entity{ID: e.id, Data: make(map[string]any)}
		if err := nbt.UnmarshalEncoding(e.data, &ent.Data, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode entity %d: %w", e.id, err)
		}
		col.Entities = append(col.Entities, ent)
	}
	for _, be := range enc.blockEntities {
		b := chunk.BlockEntity{Pos: be.pos, Data: make(map[string]any)}
		if err := nbt.UnmarshalEncoding(be.data, &b.Data, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode block entity at %v: %w", be.pos, err)
		}
		col.BlockEntities = append(col.BlockEntities, b)
	}
	if len(enc.components) > 0 {
		comps := make(map[string]any)
		if err := nbt.UnmarshalEncoding(enc.components, &comps, nbt.LittleEndian); err != nil {
			return nil, fmt.Errorf("decode chunk ECS components: %w", err)
		}
		col.Components = comps
	}
	return col, nil
}
