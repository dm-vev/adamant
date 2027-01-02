package mcdb

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/dm-vev/adamant/server/world"
)

func (db *DB) postProcessing(g getter, k dbKey) ([][]uint16, error) {
	data, err := g.get(k.Sum([]byte(keyAdamantPostProcessing)...))
	if err != nil {
		return nil, err
	}
	sections := dimensionSectionCount(k.dim)
	if len(data) < 3 {
		return nil, errors.New("truncated header")
	}
	if data[0] != postProcessingVersion {
		return nil, fmt.Errorf("unsupported version %d", data[0])
	}
	rows := int(binary.LittleEndian.Uint16(data[1:3]))
	if rows > sections {
		return nil, fmt.Errorf("section row count %d exceeds dimension section count %d", rows, sections)
	}
	if rows == 0 {
		if len(data) != 3 {
			return nil, errors.New("unexpected data after empty section rows")
		}
		return nil, nil
	}
	if len(data)-3 < rows*4 {
		return nil, errors.New("truncated section counts")
	}
	out := make([][]uint16, rows)
	offset := 3
	for section := range out {
		if len(data)-offset < 4 {
			return nil, fmt.Errorf("truncated count in section %d", section)
		}
		count := binary.LittleEndian.Uint32(data[offset : offset+4])
		offset += 4
		if uint64(count) > uint64((len(data)-offset)/2) {
			return nil, fmt.Errorf("truncated markers in section %d", section)
		}
		if count != 0 {
			out[section] = make([]uint16, int(count))
			for i := range out[section] {
				value := binary.LittleEndian.Uint16(data[offset : offset+2])
				offset += 2
				if value&0xf000 != 0 {
					return nil, fmt.Errorf("invalid packed marker 0x%04x in section %d", value, section)
				}
				out[section][i] = value
			}
		}
	}
	if offset != len(data) {
		return nil, errors.New("unexpected trailing marker data")
	}
	return out, nil
}

const postProcessingVersion = 1

func dimensionSectionCount(dim world.Dimension) int {
	r := dim.Range()
	return (r[1] - r[0] + 1) / 16
}

func encodePostProcessing(markers [][]uint16, dim world.Dimension) ([]byte, error) {
	if len(markers) == 0 {
		return nil, nil
	}
	if len(markers) > dimensionSectionCount(dim) || len(markers) > int(^uint16(0)) {
		return nil, fmt.Errorf("section row count %d exceeds supported dimension range", len(markers))
	}
	size := 3 + 4*len(markers)
	maxInt := int(^uint(0) >> 1)
	for section, row := range markers {
		if uint64(len(row)) > uint64(^uint32(0)) {
			return nil, fmt.Errorf("marker count %d in section %d exceeds supported range", len(row), section)
		}
		if len(row) > (maxInt-size)/2 {
			return nil, errors.New("post-processing payload is too large")
		}
		size += 2 * len(row)
		for _, marker := range row {
			if marker&0xf000 != 0 {
				return nil, fmt.Errorf("invalid packed marker 0x%04x in section %d", marker, section)
			}
		}
	}
	data := make([]byte, size)
	data[0] = postProcessingVersion
	binary.LittleEndian.PutUint16(data[1:3], uint16(len(markers)))
	offset := 3
	for _, row := range markers {
		binary.LittleEndian.PutUint32(data[offset:offset+4], uint32(len(row)))
		offset += 4
		for _, marker := range row {
			binary.LittleEndian.PutUint16(data[offset:offset+2], marker)
			offset += 2
		}
	}
	return data, nil
}
