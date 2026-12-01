package agy

import (
	"encoding/binary"
	"math"
	"unicode/utf8"
)

// The conversation database stores protobuf messages, but agy does not
// publish a schema. Decode the wire fields used below and skip the rest.
type field struct {
	num  uint64
	val  uint64
	data []byte
}

type message []field

func decode(data []byte) message {
	out := make(message, 0, 8)
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		if n <= 0 || tag>>3 == 0 {
			return nil
		}
		data = data[n:]
		f := field{num: tag >> 3}
		switch tag & 7 {
		case 0:
			f.val, n = binary.Uvarint(data)
			if n <= 0 {
				return nil
			}
		case 2:
			size, prefix := binary.Uvarint(data)
			if prefix <= 0 || size > uint64(len(data)-prefix) {
				return nil
			}
			n = prefix + int(size)
			f.data = data[prefix:n]
		case 1, 5:
			n = 8
			if tag&7 == 5 {
				n = 4
			}
			if len(data) < n {
				return nil
			}
			data = data[n:]
			continue
		default:
			return nil
		}
		out = append(out, f)
		data = data[n:]
	}
	return out
}

func (m message) bytes(num uint64) []byte {
	for _, f := range m {
		if f.num == num && f.data != nil {
			return f.data
		}
	}
	return nil
}

func (m message) sub(num uint64) message { return decode(m.bytes(num)) }

func (m message) text(num uint64) string {
	b := m.bytes(num)
	if !utf8.Valid(b) {
		return ""
	}
	return string(b)
}

func (m message) integer(num uint64) int64 {
	for _, f := range m {
		if f.num == num && f.data == nil && f.val <= math.MaxInt64 {
			return int64(f.val)
		}
	}
	return 0
}

// GenerationMetadata.step_indices can be written as packed or unpacked ints.
func (m message) indices(num uint64) []int64 {
	var out []int64
	for _, f := range m {
		if f.num != num {
			continue
		}
		if f.data == nil {
			if f.val <= math.MaxInt64 {
				out = append(out, int64(f.val))
			}
			continue
		}
		for b := f.data; len(b) > 0; {
			v, n := binary.Uvarint(b)
			if n <= 0 || v > math.MaxInt64 {
				break
			}
			out = append(out, int64(v))
			b = b[n:]
		}
	}
	return out
}

// Protobuf timestamps and durations both store seconds and nanos.
func (m message) millis() int64 {
	sec, nano := m.integer(1), m.integer(2)
	if sec > (math.MaxInt64-999)/1000 || nano >= 1_000_000_000 {
		return 0
	}
	return sec*1000 + nano/1_000_000
}
