package dsh

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// A compressed log is a series of independent zstd frames: the header row
// alone in the first, then one frame per durable append, each a whole
// number of rows. A frame being written may be torn at the end of the file.
// A plain log is one row per line.

const (
	zstdMagic     = 0xFD2FB528
	skippableMask = 0xFFFFFFF0
	skippableBase = 0x184D2A50
	// maxFrame caps the decoded size of one frame, so a damaged size field
	// cannot ask for unbounded memory. One append holds a batch of rows.
	maxFrame = 1 << 30
)

var decoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(maxFrame))
})

// frameLen returns the length of the zstd frame (or skippable frame) at the
// start of b. complete is false when b ends before the frame does, valid is
// false when b does not start with a frame.
func frameLen(b []byte) (n int, complete, valid bool) {
	if len(b) < 4 {
		return 0, false, true
	}
	magic := binary.LittleEndian.Uint32(b)
	if magic&skippableMask == skippableBase {
		if len(b) < 8 {
			return 0, false, true
		}
		size := int64(binary.LittleEndian.Uint32(b[4:]))
		if 8+size > int64(len(b)) {
			return 0, false, true
		}
		return 8 + int(size), true, true
	}
	if magic != zstdMagic {
		return 0, false, false
	}
	if len(b) < 5 {
		return 0, false, true
	}
	fhd := b[4]
	if fhd&0x08 != 0 { // reserved bit
		return 0, false, false
	}
	single := fhd&0x20 != 0
	pos := 5
	if !single {
		pos++ // window descriptor
	}
	pos += [4]int{0, 1, 2, 4}[fhd&0x03] // dictionary id
	fcs := [4]int{0, 2, 4, 8}[fhd>>6]
	if fcs == 0 && single {
		fcs = 1
	}
	pos += fcs
	for {
		if pos+3 > len(b) {
			return 0, false, true
		}
		h := uint32(b[pos]) | uint32(b[pos+1])<<8 | uint32(b[pos+2])<<16
		pos += 3
		size := int(h >> 3)
		switch (h >> 1) & 3 {
		case 0, 2: // raw, compressed
			pos += size
		case 1: // RLE
			pos++
		default:
			return 0, false, false
		}
		if pos > len(b) {
			return 0, false, true
		}
		if h&1 != 0 {
			break
		}
	}
	if fhd&0x04 != 0 {
		pos += 4 // content checksum
	}
	if pos > len(b) {
		return 0, false, true
	}
	return pos, true, true
}

// scanRows calls fn for every complete row of a log with the offset of the
// stored bytes it came from: the row's own offset in a plain log, its
// frame's in a compressed one. It returns the offset just past the last
// complete line or frame, and the number of complete frames that would not
// decode. fn returning false stops the scan.
func scanRows(data []byte, compressed bool, fn func(row []byte, off int64) bool) (next int64, bad int) {
	if !compressed {
		var off int64
		for len(data) > 0 {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				break
			}
			if !fn(data[:i], off) {
				return off + int64(i) + 1, 0
			}
			data = data[i+1:]
			off += int64(i) + 1
		}
		return off, 0
	}
	dec, err := decoder()
	if err != nil {
		return 0, 0
	}
	var buf []byte
	var off int64
	for len(data) > 0 {
		n, complete, valid := frameLen(data)
		if !valid || !complete {
			break
		}
		frame := data[:n]
		data = data[n:]
		start := off
		off += int64(n)
		if binary.LittleEndian.Uint32(frame)&skippableMask == skippableBase {
			continue
		}
		buf, err = dec.DecodeAll(frame, buf[:0])
		if err != nil {
			bad++
			continue
		}
		rows := buf
		for len(rows) > 0 {
			row := rows
			if i := bytes.IndexByte(rows, '\n'); i >= 0 {
				row, rows = rows[:i], rows[i+1:]
			} else {
				rows = nil
			}
			if len(bytes.TrimSpace(row)) == 0 {
				continue
			}
			if !fn(row, start) {
				return off, bad
			}
		}
	}
	return off, bad
}

// Header is the first row of a session log.
type Header struct {
	Type            string `json:"type"`
	Version         int    `json:"version"`
	ID              string `json:"id"`
	CreatedAt       int64  `json:"createdAt"`
	Cwd             string `json:"cwd"`
	ParentSession   string `json:"parentSession"`
	IsSeeded        bool   `json:"isSeeded"`
	Origin          string `json:"origin"` // "subagent", "side", "rewind" or empty
	DelegationDepth int    `json:"delegationDepth"`
}

// Event is one event row of a session log.
type Event struct {
	Type string          `json:"type"`
	Seq  int64           `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

var endSeedType = []byte(`"session/end-seed"`)

// seedCut returns the index (counting event rows from 0) of the last
// session/end-seed marker tagged inherited, or -1. A forked, side or
// rewound session starts with a copy of its source's history ending at
// that marker; those rows are not its own work.
func seedCut(data []byte, compressed bool) int {
	cut, i := -1, -1
	first := true
	scanRows(data, compressed, func(row []byte, _ int64) bool {
		if first {
			first = false
			return true
		}
		i++
		if !bytes.Contains(row, endSeedType) {
			return true
		}
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Inherited bool `json:"inherited"`
			} `json:"data"`
		}
		if json.Unmarshal(row, &ev) == nil && ev.Type == "session/end-seed" && ev.Data.Inherited {
			cut = i
		}
		return true
	})
	return cut
}

// walkLog reads a whole log: the header, then each event with whether it
// was inherited from the session's source, and the offset of the stored
// bytes it came from. It returns what scanRows returns; a log whose first
// row is not a session header yields no events.
func walkLog(data []byte, compressed bool, fn func(h *Header, ev *Event, inherited bool, off int64) bool) (next int64, bad int, h *Header) {
	cut := -2 // not known until the header is read
	i := -1
	next, bad = scanRows(data, compressed, func(row []byte, off int64) bool {
		if h == nil {
			var hd Header
			if json.Unmarshal(row, &hd) != nil || hd.Type != "session" || hd.ID == "" {
				return false
			}
			h = &hd
			cut = -1
			if hd.IsSeeded {
				cut = seedCut(data, compressed)
			}
			return true
		}
		i++
		var ev Event
		if json.Unmarshal(row, &ev) != nil || ev.Type == "" {
			return true
		}
		return fn(h, &ev, i <= cut, off)
	})
	if h == nil {
		// A file cut short inside the header frame is not consumed.
		next = 0
	}
	return next, bad, h
}

// compressedPath reports whether a log file is zstd-compressed.
func compressedPath(path string) bool { return strings.HasSuffix(path, ".zstd") }

// ReadLog reads the session log at path and calls fn with its header and
// each event of the session's own history, skipping what a forked, side or
// rewound session inherited from its source. fn returning false stops
// reading. Rows still being written at the end of the file are left out.
func ReadLog(path string, fn func(h *Header, ev *Event) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	walkLog(data, compressedPath(path), func(h *Header, ev *Event, inherited bool, _ int64) bool {
		if inherited {
			return true
		}
		return fn(h, ev)
	})
	return nil
}
