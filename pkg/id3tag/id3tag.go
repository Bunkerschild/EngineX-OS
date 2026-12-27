// Package id3tag walks the frames of an ID3v2.3 or ID3v2.4 tag. It only reads, and every length it
// meets is bounded before it is used, so a damaged, truncated or hostile tag ends in an error, never
// in a large allocation. It is shared by the importers of the data DJ programs keep in MP3 files
// (pkg/traktor, pkg/serato).
package id3tag

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// MaxTagBytes: a tag larger than this is not read.
	MaxTagBytes = 16 << 20
	maxFrames   = 4096
)

var (
	// ErrNoTag: there is no ID3v2.3 or ID3v2.4 tag at the given offset (ID3v2.2 is not read).
	ErrNoTag = errors.New("id3: no tag")
	// ErrMalformed: the tag cannot be walked.
	ErrMalformed = errors.New("id3: damaged tag")
	// ErrTooLarge: a length is beyond the limits.
	ErrTooLarge = errors.New("id3: tag too large")
	// ErrUnsupported: the frame is compressed or encrypted.
	ErrUnsupported = errors.New("id3: compressed or encrypted frame")
)

// Frame is one frame of a tag. Its content is read on demand, so a large frame of no interest (a
// cover picture) is never read.
type Frame struct {
	ID    string
	Major byte // 3 or 4
	Size  int64

	src       io.ReaderAt
	at        int64
	format    byte
	tagUnsync bool // ID3v2.4 with the whole tag flagged as unsynchronised
}

// skip is the number of bytes before the content proper: a grouping byte, a data length indicator.
func (f Frame) skip() int64 {
	var n int64
	if f.Major == 4 {
		if f.format&0x40 != 0 { // grouping identity
			n++
		}
		if f.format&0x01 != 0 { // data length indicator
			n += 4
		}
	} else if f.format&0x20 != 0 { // ID3v2.3 grouping identity
		n++
	}
	return n
}

// Stored is the number of content bytes as stored (still unsynchronised, if they are).
func (f Frame) Stored() int64 { return max(0, f.Size-f.skip()) }

// Peek reads the first len(p) stored content bytes. A frame shorter than that gives ok false.
func (f Frame) Peek(p []byte) (ok bool, err error) {
	if f.Stored() < int64(len(p)) {
		return false, nil
	}
	if _, err := f.src.ReadAt(p, f.at+f.skip()); err != nil {
		return false, fmt.Errorf("%w: frame", ErrMalformed)
	}
	return true, nil
}

// Body reads the content of the frame, with unsynchronisation undone. A frame whose stored content
// is longer than limit is ErrTooLarge; a compressed or encrypted one is ErrUnsupported.
func (f Frame) Body(limit int64) ([]byte, error) {
	if (f.Major == 3 && f.format&0xc0 != 0) || (f.Major == 4 && f.format&0x0c != 0) {
		return nil, ErrUnsupported
	}
	n := f.Stored()
	if n > limit {
		return nil, ErrTooLarge
	}
	buf := make([]byte, n)
	if _, err := f.src.ReadAt(buf, f.at+f.skip()); err != nil {
		return nil, fmt.Errorf("%w: frame", ErrMalformed)
	}
	if f.Major == 4 && (f.format&0x02 != 0 || f.tagUnsync) {
		buf = Deunsync(buf)
	}
	return buf, nil
}

// Walk calls visit for each frame of the tag that starts at offset at of r (size bytes long), until
// visit returns true or an error, the padding begins or the tag ends. It returns the offset behind
// the tag, where another tag or the audio starts. Only frame headers are read, unless the whole tag
// is unsynchronised (ID3v2.3), when the tag is read (at most MaxTagBytes).
func Walk(r io.ReaderAt, size, at int64, visit func(Frame) (stop bool, err error)) (end int64, err error) {
	var h [10]byte
	if at < 0 || size-at < int64(len(h)) {
		return at, ErrNoTag
	}
	if _, err := r.ReadAt(h[:], at); err != nil {
		return at, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if string(h[:3]) != "ID3" {
		return at, ErrNoTag
	}
	major := h[3]
	if major < 3 || major > 4 || h[4] == 0xff {
		return at, ErrNoTag // ID3v2.2 is not read
	}
	tagSize, ok := Syncsafe(h[6:10])
	if !ok {
		return at, fmt.Errorf("%w: tag size", ErrMalformed)
	}
	if tagSize > MaxTagBytes {
		return at, ErrTooLarge
	}
	end = at + 10 + int64(tagSize)
	if end > size {
		return at, fmt.Errorf("%w: tag runs past the end of the file", ErrMalformed)
	}
	flags := h[5]
	if major == 4 && flags&0x10 != 0 { // footer
		defer func() {
			if err == nil {
				end += 10
			}
		}()
	}
	var src io.ReaderAt = r
	base, limit := at+10, end
	if flags&0x80 != 0 && major == 3 {
		// The whole ID3v2.3 tag is unsynchronised: undo it, then walk the result.
		buf := make([]byte, tagSize)
		if _, err := r.ReadAt(buf, at+10); err != nil {
			return end, fmt.Errorf("%w: %v", ErrMalformed, err)
		}
		buf = Deunsync(buf)
		src, base, limit = bytes.NewReader(buf), 0, int64(len(buf))
	}
	pos := base
	if flags&0x40 != 0 { // extended header
		var e [4]byte
		if _, err := src.ReadAt(e[:], pos); err != nil {
			return end, fmt.Errorf("%w: extended header", ErrMalformed)
		}
		var n int64
		if major == 3 {
			n = int64(binary.BigEndian.Uint32(e[:])) + 4
		} else {
			v, ok := Syncsafe(e[:])
			if !ok {
				return end, fmt.Errorf("%w: extended header", ErrMalformed)
			}
			n = int64(v)
		}
		if n < 4 || pos+n > limit {
			return end, fmt.Errorf("%w: extended header", ErrMalformed)
		}
		pos += n
	}
	tagUnsync := flags&0x80 != 0 && major == 4
	for count := 0; pos+10 <= limit; count++ {
		if count >= maxFrames {
			return end, ErrTooLarge
		}
		var fh [10]byte
		if _, err := src.ReadAt(fh[:], pos); err != nil {
			return end, fmt.Errorf("%w: frame header", ErrMalformed)
		}
		if fh[0] == 0 {
			return end, nil // padding: no more frames
		}
		if !ValidFrameID(fh[:4]) {
			return end, fmt.Errorf("%w: frame id", ErrMalformed)
		}
		var n int64
		if major == 3 {
			n = int64(binary.BigEndian.Uint32(fh[4:8]))
		} else {
			v, ok := Syncsafe(fh[4:8])
			if !ok || !frameFits(src, pos+10+int64(v), limit) {
				// Some writers store a plain 32-bit size in ID3v2.4. Use it only when it, and not
				// the syncsafe reading, lands on the next frame or the end of the tag.
				plain := int64(binary.BigEndian.Uint32(fh[4:8]))
				if !frameFits(src, pos+10+plain, limit) {
					return end, fmt.Errorf("%w: frame size", ErrMalformed)
				}
				n = plain
			} else {
				n = int64(v)
			}
		}
		if n < 0 || pos+10+n > limit {
			return end, fmt.Errorf("%w: frame runs past the tag", ErrMalformed)
		}
		stop, err := visit(Frame{ID: string(fh[:4]), Major: major, Size: n, src: src, at: pos + 10, format: fh[9], tagUnsync: tagUnsync})
		if err != nil || stop {
			return end, err
		}
		pos += 10 + n
	}
	return end, nil
}

// frameFits reports whether next is the end of the tag, padding, or a plausible frame header.
func frameFits(src io.ReaderAt, next, limit int64) bool {
	if next == limit {
		return true
	}
	if next > limit {
		return false
	}
	var id [4]byte
	k := min(int64(4), limit-next)
	if _, err := src.ReadAt(id[:k], next); err != nil {
		return false
	}
	if id[0] == 0 {
		return true
	}
	return k == 4 && ValidFrameID(id[:])
}

// ValidFrameID reports whether id is made of capital letters and digits.
func ValidFrameID(id []byte) bool {
	for _, c := range id {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// Syncsafe reads a 28-bit number stored seven bits to the byte.
func Syncsafe(b []byte) (uint32, bool) {
	var v uint32
	for _, c := range b {
		if c&0x80 != 0 {
			return 0, false
		}
		v = v<<7 | uint32(c)
	}
	return v, true
}

// Deunsync removes the zero byte unsynchronisation put behind every 0xFF.
func Deunsync(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xff && i+1 < len(b) && b[i+1] == 0 {
			i++
		}
	}
	return out
}
