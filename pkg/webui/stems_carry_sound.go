package webui

// Whether the copy with Stems is the sound the DJ prepared on, and on which samples (#470).

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
)

// stemsSound says where the copy's sound lies: sample p of the prepared song is sample p+shift of the copy, which has samples of them.
type stemsSound struct {
	shift, samples int64
	how            string
}

var errStemsSoundDiffers = errors.New("the sound of the copy is not that of the streamed song")

// stemsSameSound compares the copy with the song as it was prepared. source holds the length Engine counted for it and the size of the file
// it analysed; streams are files that may be that one. A file of that size is it: with the audio of the copy, or else compared with the copy
// sample by sample. Without one, only the very same length says that it is the same sound.
func stemsSameSound(ctx context.Context, source perfRow, copies []perfRow, copyPath string, streams []string) (stemsSound, error) {
	var none stemsSound
	rate, prepared, ok := trackLength(source.track)
	if !ok {
		return none, errors.New("the prepared row has no length")
	}
	var song decodedSong
	// The copy's length: as Engine counted it, else as a lossless file says it, else decoded.
	var length int64
	counted := false
	for _, c := range copies {
		if r, n, ok := trackLength(c.track); ok {
			if r != rate {
				return none, fmt.Errorf("the copy has %g Hz, the streamed song %g Hz", r, rate)
			}
			length, counted = n, true
		}
	}
	if length == 0 {
		if r, n, ok := losslessLength(copyPath); ok {
			if float64(r) != rate {
				return none, fmt.Errorf("the copy has %d Hz, the streamed song %g Hz", r, rate)
			}
			length, counted = n, true
		}
	}
	decodeCopy := func() error {
		if song.samples != nil {
			return nil
		}
		var err error
		if song, err = decodeSong(ctx, copyPath); err != nil {
			return fmt.Errorf("the copy could not be read: %w", err)
		}
		if float64(song.rate) != rate {
			return fmt.Errorf("the copy has %d Hz, the streamed song %g Hz", song.rate, rate)
		}
		return nil
	}
	near := func(a, b int64) bool { return max(a, b)-min(a, b) <= stemsCarrySlack }
	// The files that can be the one the row was analysed from.
	size := source.bytes.Int64
	var others []string
	for _, p := range streams {
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || size > 0 && st.Size() != size || size <= 0 && strings.HasSuffix(p, ".temp") {
			continue
		}
		if same, err := deemixclient.SameAudio(copyPath, p); err != nil || !same {
			others = append(others, p)
			continue
		}
		if size > 0 { // the very file the DJ prepared on
			if !counted {
				length = prepared
			}
			return stemsSound{samples: length, how: "the same file as the stream"}, nil
		}
		// The row does not say which file it was: the lengths have to agree.
		if length == 0 {
			if err := decodeCopy(); err != nil {
				return none, err
			}
			length = song.length()
		}
		if near(length, prepared) && (!counted || length == prepared) {
			return stemsSound{samples: prepared, how: "the same file as the stream"}, nil
		}
	}
	for _, p := range others {
		stream, err := decodeSong(ctx, p)
		if err != nil || float64(stream.rate) != rate || size <= 0 && !near(stream.length(), prepared) {
			continue // another deck's song, or a format nothing here reads
		}
		if err := decodeCopy(); err != nil {
			return none, err
		}
		lag, ok := soundLag(stream.samples, song.samples, int(stemsCarryMaxShift*rate))
		if !ok {
			return none, errStemsSoundDiffers
		}
		if !stream.exact || !song.exact {
			return none, errors.New("where Engine starts this kind of file is not known to the sample")
		}
		if !counted {
			length = song.length()
		}
		return stemsSound{shift: int64(lag) + song.start - stream.start, samples: length, how: "compared with the stream"}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if length == 0 {
		if err := decodeCopy(); err != nil {
			return none, err
		}
		length = song.length()
	}
	if length != prepared {
		return none, fmt.Errorf("the lengths differ (the streamed song %d samples, the copy %d) and the stream is not at hand", prepared, length)
	}
	return stemsSound{samples: length, how: "the same length to the sample"}, nil
}

// decodedSong is a file's mono sound and where Engine starts it: Engine's sample = decoded sample + start.
type decodedSong struct {
	samples []float32
	rate    int
	start   int64
	exact   bool // start is known to the sample
}

func (d decodedSong) length() int64 { return int64(len(d.samples)) + d.start }

type stemsTicker struct{ ctx context.Context }

func (t stemsTicker) Tick() error { return t.ctx.Err() }

var decodeSong = func(ctx context.Context, path string) (decodedSong, error) {
	a, err := analyzer.DecodeLocalFile(path, stemsTicker{ctx})
	if err != nil {
		return decodedSong{}, err
	}
	d := decodedSong{samples: a.Samples, rate: a.SampleRate, exact: true}
	switch {
	case a.Decoder != "": // libav's start is not always Engine's
		tl, err := analyzer.ProbeTimeline(path)
		d.start, d.exact = tl.FFmpegToEngineSamples, err == nil && tl.Exact
	case a.Format == "mp3":
		d.exact = false
	}
	return d, nil
}

// losslessLength reads the rate and the number of samples a FLAC or WAV file says it has, without decoding it.
func losslessLength(path string) (rate int, samples int64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	head := make([]byte, 42)
	if _, err := io.ReadFull(f, head); err != nil {
		return 0, 0, false
	}
	if bytes.Equal(head[:4], []byte("fLaC")) && head[4]&0x7f == 0 { // STREAMINFO is the first block
		v := binary.BigEndian.Uint64(head[18:26])
		rate, samples = int(v>>44), int64(v&(1<<36-1))
		return rate, samples, rate > 0 && samples > 0
	}
	if !bytes.Equal(head[:4], []byte("RIFF")) || !bytes.Equal(head[8:12], []byte("WAVE")) {
		return 0, 0, false
	}
	block := int64(0)
	for at := int64(12); at < 1<<20; {
		var chunk [24]byte
		if n, err := f.ReadAt(chunk[:], at); n < 8 || err != nil && n < 24 && string(chunk[:4]) == "fmt " {
			break
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:]))
		switch string(chunk[:4]) {
		case "fmt ":
			rate, block = int(binary.LittleEndian.Uint32(chunk[12:])), int64(binary.LittleEndian.Uint16(chunk[20:]))
		case "data":
			if block > 0 && rate > 0 {
				return rate, size / block, size >= block
			}
			return 0, 0, false
		}
		at += 8 + size + size&1
	}
	return 0, 0, false
}

const (
	stemsCarryMaxShift = 3.0     // seconds either way: a cut at the start, or an encoder's lead-in
	lagWindow          = 1 << 17 // samples compared at each place
	lagStep            = 16      // of the first, coarse search
	lagAlike           = 0.9     // how alike the two must be where they are compared
	lagClear           = 0.004   // and by how much more than at any other place
)

// soundLag is the lag of b against a, b[i+lag] being the sound of a[i]: the same at three places of the song, or ok is false.
func soundLag(a, b []float32, maxLag int) (lag int, ok bool) {
	window := min(lagWindow, len(a)/4)
	if window < 1<<13 || len(b) < window {
		return 0, false
	}
	found := 0
	for _, part := range []float64{0.12, 0.45, 0.78} {
		at := loudest(a, int(part*float64(len(a))), window)
		if at < 0 {
			continue // silence there
		}
		l, ok := lagAt(a[at:at+window], b, at, maxLag)
		if !ok || found > 0 && l != lag {
			return 0, false
		}
		lag, found = l, found+1
	}
	return lag, found >= 2
}

// loudest is where the loudest window near at starts, -1 when all of it is silent.
func loudest(a []float32, at, window int) int {
	best, bestEnergy := -1, 1e-4*float64(window)/64
	for _, start := range []int{at - window, at - window/2, at, at + window/2} {
		if start < 0 || start+window > len(a) {
			continue
		}
		e := 0.0
		for i := start; i < start+window; i += 16 {
			e += float64(a[i]) * float64(a[i])
		}
		if e > bestEnergy {
			best, bestEnergy = start, e
		}
	}
	return best
}

// lagAt finds the piece x of a, which starts at sample at, in b at most maxLag samples from there.
func lagAt(x, b []float32, at, maxLag int) (int, bool) {
	coarseX := thinned(x, lagStep)
	from, to := max(at-maxLag, 0), min(at+maxLag+len(x), len(b))
	if to-from < len(x) {
		return 0, false
	}
	coarseB := thinned(b[from:to], lagStep)
	scores := make([]float64, max(len(coarseB)-len(coarseX)+1, 0))
	best := -1
	for i := range scores {
		scores[i] = correlation(coarseX, coarseB[i:i+len(coarseX)])
		if best < 0 || scores[i] > scores[best] {
			best = i
		}
	}
	if best < 0 {
		return 0, false
	}
	// Full rate around the coarse place.
	lag, top := 0, -2.0
	for l := from + best*lagStep - at - 2*lagStep; l <= from+best*lagStep-at+2*lagStep; l++ {
		if at+l < 0 || at+l+len(x) > len(b) {
			continue
		}
		if c := correlation(x, b[at+l:at+l+len(x)]); c > top {
			lag, top = l, c
		}
	}
	if top < lagAlike {
		return 0, false
	}
	// A song that repeats is alike at more than one place: then no place is the answer.
	for i, c := range scores {
		if (i < best-4 || i > best+4) && c > scores[best]-lagClear {
			return 0, false
		}
	}
	return lag, true
}

// thinned is every step samples as one, their mean.
func thinned(a []float32, step int) []float32 {
	out := make([]float32, len(a)/step)
	for i := range out {
		var sum float32
		for _, v := range a[i*step : (i+1)*step] {
			sum += v
		}
		out[i] = sum / float32(step)
	}
	return out
}

// correlation is the normalised correlation of two pieces of one length.
func correlation(x, y []float32) float64 {
	var xy, xx, yy float64
	for i, v := range x {
		w := y[i]
		xy += float64(v) * float64(w)
		xx += float64(v) * float64(v)
		yy += float64(w) * float64(w)
	}
	if xx == 0 || yy == 0 {
		return 0
	}
	return xy / math.Sqrt(xx*yy)
}
