package claudecode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// Claude Code records every request it sends. An api-request line names the
// shape (the system prompt and the tool definitions) and lists the messages by
// hash: the first keep messages of the previous request in the file, then the
// hashes in tail. The shape comes in an api-request-shape line. A message
// whose sent form differs from the transcript comes in an api-request-blob
// line; every other message is a user line or an assistant message of the
// transcript itself. A message's hash is the SHA-256 of {"content":…,"role":…}
// as JSON with the keys sorted and no spaces.
//
// bodyLog collects the sizes of shapes and messages while the file is read
// and, once it is read, replays the requests to rebuild the size of each
// request body. Only sizes are kept, never content.
type bodyLog struct {
	sizes  map[[sha256.Size]byte]msgSize
	shapes map[string]int64
	reqs   []bodyRequest
	// asst holds the blocks of the latest assistant messages, which Claude
	// Code writes one block per line; asstOrder evicts the oldest.
	asst      map[string]*asstMessage
	asstOrder []string
	buf       []byte
}

// msgSize is the size of one message as JSON and the part of it in image
// blocks, nested ones included.
type msgSize struct{ bytes, image int64 }

// bodySize is the size of a request body and the part of it in image blocks.
type bodySize struct{ bytes, image int64 }

type bodyRequest struct {
	id    string
	base  *string
	keep  int
	tail  []string
	shape string
	ok    bool // the line has the fields the replay needs
	cut   bool // the request cut messages in a way not understood
}

type asstMessage struct {
	blocks []byte // canonical blocks, comma separated
	image  int64
	lines  map[string]bool
}

// keptAssistant is how many assistant messages keep their blocks. A message's
// lines come together, so the last few are enough.
const keptAssistant = 4

// maxMissingShare is the share of message references that may go unresolved
// before every body of the file is dropped: beyond it the format has likely
// changed and the sizes would mislead.
const maxMissingShare = 0.05

func newBodyLog() *bodyLog {
	return &bodyLog{sizes: map[[sha256.Size]byte]msgSize{}, shapes: map[string]int64{}, asst: map[string]*asstMessage{}}
}

// shape records an api-request-shape line.
func (l *bodyLog) shape(b []byte) {
	hash, ok := field(b, "shapeHash")
	shape, ok2 := field(b, "shape")
	if !ok || !ok2 || len(hash) < 2 || hash[0] != '"' {
		return
	}
	out, _, ok := canon(l.buf[:0], shape)
	l.buf = out
	if ok {
		l.shapes[unquote(hash)] = int64(len(out))
	}
}

// blob records an api-request-blob line.
func (l *bodyLog) blob(b []byte) {
	hash, ok := field(b, "hash")
	msg, ok2 := field(b, "message")
	if !ok || !ok2 || len(hash) < 2 || hash[0] != '"' {
		return
	}
	key, ok := hashKey(unquote(hash))
	if !ok {
		return
	}
	out, img, ok := canon(l.buf[:0], msg)
	l.buf = out
	if ok {
		l.sizes[key] = msgSize{int64(len(out)), img}
	}
}

// user records the message of a user line. Content written as a plain string
// is also recorded in the block form the API may have been sent.
func (l *bodyLog) user(content json.RawMessage) {
	content = bytes.TrimSpace(content)
	if len(content) == 0 {
		return
	}
	b := append(l.buf[:0], `{"content":`...)
	b, img, ok := canon(b, content)
	if ok {
		b = append(b, `,"role":"user"}`...)
		l.put(b, img)
		if content[0] == '"' {
			b = append(b[:0], `{"content":[{"text":`...)
			b = append(b, content...)
			b = append(b, `,"type":"text"}],"role":"user"}`...)
			l.put(b, 0)
		}
	}
	l.buf = b
}

// assistant records one line of an assistant message: the message is the
// blocks of its lines so far.
func (l *bodyLog) assistant(id, uuid string, blocks json.RawMessage) {
	if id == "" || len(blocks) == 0 {
		return
	}
	m := l.asst[id]
	if m == nil {
		m = &asstMessage{lines: map[string]bool{}}
		l.asst[id] = m
		l.asstOrder = append(l.asstOrder, id)
		if len(l.asstOrder) > keptAssistant {
			delete(l.asst, l.asstOrder[0])
			l.asstOrder = l.asstOrder[1:]
		}
	}
	if uuid != "" {
		if m.lines[uuid] {
			return
		}
		m.lines[uuid] = true
	}
	out, img, ok := canon(l.buf[:0], blocks)
	l.buf = out
	if !ok || len(out) < 2 || out[0] != '[' {
		return
	}
	if inner := out[1 : len(out)-1]; len(inner) > 0 {
		if len(m.blocks) > 0 {
			m.blocks = append(m.blocks, ',')
		}
		m.blocks = append(m.blocks, inner...)
		m.image += img
	}
	b := append(l.buf[:0], `{"content":[`...)
	b = append(b, m.blocks...)
	b = append(b, `],"role":"assistant"}`...)
	l.put(b, m.image)
	l.buf = b
}

func (l *bodyLog) put(msg []byte, image int64) {
	l.sizes[sha256.Sum256(msg)] = msgSize{int64(len(msg)), image}
}

// request records an api-request line.
func (l *bodyLog) request(a *apiRequestLine) {
	q := bodyRequest{id: a.ID, base: a.Base, tail: a.Tail, shape: a.ShapeHash, cut: a.Cut != nil && len(a.Cut.Messages) > 0}
	if a.Keep != nil && a.Tail != nil && a.ShapeHash != "" {
		q.keep, q.ok = *a.Keep, true
	}
	l.reqs = append(l.reqs, q)
}

// bodies replays the requests in file order and returns the body size of each
// one it can rebuild, by api-request id. A request is left out when its line
// lacks a field, when it continues a request other than the previous one or
// keeps more messages than that one had, when its shape is unknown, or when it
// cut messages; a reference to an unknown message counts as empty. Nil when
// too many references went unresolved.
func (l *bodyLog) bodies() map[string]bodySize {
	out := map[string]bodySize{}
	var list []msgSize
	known := false
	prev := ""
	refs, missing := 0, 0
	for _, q := range l.reqs {
		id := q.id
		if !q.ok || q.keep < 0 || (q.keep > 0 && (!known || (q.base != nil && *q.base != prev) || q.keep > len(list))) {
			known, list, prev = false, list[:0], id
			continue
		}
		list = list[:q.keep]
		for _, h := range q.tail {
			refs++
			s, found := msgSize{}, false
			if key, ok := hashKey(h); ok {
				s, found = l.sizes[key]
			}
			if !found {
				missing++
			}
			list = append(list, s)
		}
		known, prev = true, id
		shape, ok := l.shapes[q.shape]
		if !ok || q.cut {
			continue
		}
		b := bodySize{bytes: shape}
		for _, s := range list {
			b.bytes += s.bytes
			b.image += s.image
		}
		out[id] = b
	}
	if float64(missing) > maxMissingShare*float64(refs) {
		return nil
	}
	return out
}

func hashKey(h string) ([sha256.Size]byte, bool) {
	var k [sha256.Size]byte
	if len(h) != 2*sha256.Size {
		return k, false
	}
	_, err := hex.Decode(k[:], []byte(h))
	return k, err == nil
}

// field returns the raw value of a top-level key of the JSON object in b,
// skipping the other values without decoding them, which matters for lines
// of megabytes. Like scanTop it does not validate; canon rejects a value that
// is not well formed.
func field(b []byte, key string) ([]byte, bool) {
	i := skipWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return nil, false
	}
	i = skipWS(b, i+1)
	for i < len(b) && b[i] == '"' {
		kend, ok := stringEnd(b, i)
		if !ok {
			return nil, false
		}
		k := b[i+1 : kend-1]
		i = skipWS(b, kend)
		if i >= len(b) || b[i] != ':' {
			return nil, false
		}
		start := skipWS(b, i+1)
		end, ok := skipValue(b, start)
		if !ok {
			return nil, false
		}
		if string(k) == key {
			return b[start:end], true
		}
		i = skipWS(b, end)
		if i >= len(b) || b[i] != ',' {
			return nil, false
		}
		i = skipWS(b, i+1)
	}
	return nil, false
}

// maxCanonDepth bounds the nesting canon follows.
const maxCanonDepth = 256

// canon appends the JSON value v to dst with the keys of every object sorted
// and no space between tokens. Strings and numbers are copied as written,
// since Claude Code writes the transcript with the serializer it hashes with.
// It also returns how many of the appended bytes are image blocks (objects
// whose "type" is "image"), and false when v is not well formed.
func canon(dst, v []byte) ([]byte, int64, bool) {
	dst, img, end, ok := canonValue(dst, v, skipWS(v, 0), 0)
	if !ok || skipWS(v, end) != len(v) {
		return dst, 0, false
	}
	return dst, img, true
}

func canonValue(dst, v []byte, i, depth int) ([]byte, int64, int, bool) {
	if i >= len(v) || depth > maxCanonDepth {
		return dst, 0, i, false
	}
	switch v[i] {
	case '{':
		return canonObject(dst, v, i, depth)
	case '[':
		return canonArray(dst, v, i, depth)
	case '}', ']', ',', ':':
		return dst, 0, i, false
	}
	end, ok := skipValue(v, i)
	if !ok {
		return dst, 0, i, false
	}
	return append(dst, v[i:end]...), 0, end, true
}

var imageType = []byte(`"image"`)

type member struct {
	key      string
	from, to int // the member's "key":value in dst
}

func canonObject(dst, v []byte, i, depth int) ([]byte, int64, int, bool) {
	start := len(dst)
	dst = append(dst, '{')
	i = skipWS(v, i+1)
	if i < len(v) && v[i] == '}' {
		return append(dst, '}'), 0, i + 1, true
	}
	var ms []member
	var img int64
	image := false
	for {
		if i >= len(v) || v[i] != '"' {
			return dst, 0, i, false
		}
		kend, ok := stringEnd(v, i)
		if !ok {
			return dst, 0, i, false
		}
		keyRaw := v[i:kend]
		i = skipWS(v, kend)
		if i >= len(v) || v[i] != ':' {
			return dst, 0, i, false
		}
		i = skipWS(v, i+1)
		if len(ms) > 0 {
			dst = append(dst, ',')
		}
		from := len(dst)
		dst = append(dst, keyRaw...)
		dst = append(dst, ':')
		vstart := i
		var vimg int64
		dst, vimg, i, ok = canonValue(dst, v, i, depth+1)
		if !ok {
			return dst, 0, i, false
		}
		img += vimg
		key := unquote(keyRaw)
		if key == "type" && bytes.Equal(v[vstart:i], imageType) {
			image = true
		}
		ms = append(ms, member{key, from, len(dst)})
		i = skipWS(v, i)
		if i < len(v) && v[i] == ',' {
			i = skipWS(v, i+1)
			continue
		}
		if i < len(v) && v[i] == '}' {
			i++
			break
		}
		return dst, 0, i, false
	}
	byKey := func(a, b member) int { return strings.Compare(a.key, b.key) }
	if !slices.IsSortedFunc(ms, byKey) {
		region := slices.Clone(dst[start:])
		slices.SortStableFunc(ms, byKey)
		dst = append(dst[:start], '{')
		for j, m := range ms {
			if j > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, region[m.from-start:m.to-start]...)
		}
	}
	dst = append(dst, '}')
	if image {
		img = int64(len(dst) - start)
	}
	return dst, img, i, true
}

func canonArray(dst, v []byte, i, depth int) ([]byte, int64, int, bool) {
	dst = append(dst, '[')
	i = skipWS(v, i+1)
	if i < len(v) && v[i] == ']' {
		return append(dst, ']'), 0, i + 1, true
	}
	var img int64
	for n := 0; ; n++ {
		if n > 0 {
			dst = append(dst, ',')
		}
		var vimg int64
		var ok bool
		dst, vimg, i, ok = canonValue(dst, v, i, depth+1)
		if !ok {
			return dst, 0, i, false
		}
		img += vimg
		i = skipWS(v, i)
		if i < len(v) && v[i] == ',' {
			i = skipWS(v, i+1)
			continue
		}
		if i < len(v) && v[i] == ']' {
			return append(dst, ']'), img, i + 1, true
		}
		return dst, 0, i, false
	}
}
