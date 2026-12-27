package webui

// #470, after the first carry: the streamed song's row and its copy's row each keep their own, and the DJ works on whichever the deck
// loads: the copy while the song has Stems, the streamed row once they are deleted. Noted for each pair is what both rows held when they
// were last alike. A row that holds something else since is the one the DJ worked on:
//
//   - only the row the song leaves has changed: its work goes over (at stems/local to the copy, at a deleted copy to the streamed row);
//   - only the other one, or both: nothing is touched.
//
// What the DJ can prepare is compared (hot cues, saved loops, the cue point, a corrected grid), not the rows: Engine writes a row at every
// load, and an analysis of its own is nobody's work. Engine's analysis can also set a corrected grid back to its own seconds after a load,
// so a grid that is Engine's own never counts as a change and never replaces a corrected one.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var stemsPairsDir = "/data/enginex/state/stems-pairs" // one note per copy, named as its statements are

const stemsPairTTL = 366 * 24 * time.Hour // a pair nobody loaded for that long is forgotten, the drive it was on perhaps long gone

// stemsSides is what the two rows hold of the DJ's work (prepDigest).
type stemsSides struct {
	Stream string `json:"stream"`
	Copy   string `json:"copy"`
}

type stemsPair struct {
	UUID string `json:"uuid"` // the streamed row: its library, number and path
	ID   int64  `json:"id"`
	Path string `json:"path"`
	// Shift is how many samples later the copy has the sound than the stream, while the copy's file is the one of CopySize and CopyTime.
	Shift    int64 `json:"shift"`
	CopySize int64 `json:"copySize,omitempty"` // 0: the two were never compared
	CopyTime int64 `json:"copyTime,omitempty"`
	// Base is what the rows held when last alike; Next what they will hold once the statements that wait for To have run.
	Base stemsSides  `json:"base"`
	Next *stemsSides `json:"next,omitempty"`
	To   string      `json:"to,omitempty"` // "copy" or "stream"
}

// prepDigest names what the DJ has prepared on a row: "<pads, loops and cue point>/<corrected grid>", "" when there is neither.
func prepDigest(r perfRow) string {
	cues, errC := decodeQuickCues(r.cues)
	loops, errL := decodeSavedLoops(r.loops)
	if errC != nil || errL != nil {
		return "unreadable"
	}
	var b strings.Builder
	for i, c := range cues.slots {
		if c.pos != -1 {
			fmt.Fprintf(&b, "hot %d %.3f %q %x\n", i, c.pos, c.name, c.color)
		}
	}
	for i, x := range loops {
		if x.hasStart || x.hasEnd {
			fmt.Fprintf(&b, "loop %d %v %.3f %v %.3f %q %x\n", i, x.hasStart, x.start, x.hasEnd, x.end, x.name, x.color)
		}
	}
	if loops.set() > 0 {
		fmt.Fprintf(&b, "on %v\n", r.activeLoops.Float64)
	}
	if cues.cueSet {
		fmt.Fprintf(&b, "cue %.3f\n", cues.cue)
	}
	name := func(text string) string {
		if text == "" {
			return ""
		}
		sum := sha1.Sum([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	work, moved := name(b.String()), ""
	if len(r.beat) > 0 {
		if grid, err := decodeBeatData(r.beat); err == nil && grid.corrected() {
			moved = name(string(grid.dj))
		}
	}
	if work == "" && moved == "" {
		return ""
	}
	return work + "/" + moved
}

// workChanged tells whether the DJ has done something to a row since it held was (both from prepDigest).
func workChanged(now, was string) bool {
	work, grid, _ := strings.Cut(now, "/")
	wasWork, wasGrid, _ := strings.Cut(was, "/")
	return work != wasWork || grid != "" && grid != wasGrid
}

func analysed(r *perfRow) bool { return r != nil && len(r.track) > 0 && len(r.beat) > 0 }

func firstAnalysed(rows []perfRow) *perfRow {
	for i := range rows {
		if analysed(&rows[i]) {
			return &rows[i]
		}
	}
	return nil
}

func lastEdited(rows []perfRow) *perfRow {
	var best *perfRow
	for i := range rows {
		if best == nil || analysed(&rows[i]) && !analysed(best) || analysed(&rows[i]) == analysed(best) && rows[i].edit > best.edit {
			best = &rows[i]
		}
	}
	return best
}

// row is the noted streamed row among rows, nil when its library is not there.
func (p *stemsPair) row(rows []perfRow) *perfRow {
	for i := range rows {
		if r := &rows[i]; r.uuid == p.UUID && r.id == p.ID && r.path == p.Path {
			return r
		}
	}
	return nil
}

// settle moves the note on once the statements it speaks of have run: the hook noted the row it filled, or the row already holds it.
func (p *stemsPair) settle(copyPath string, stream, mine *perfRow) {
	if p.Next == nil {
		return
	}
	dest, keys, want := mine, stemsCarryKeys(copyPath), p.Next.Copy
	if p.To == "stream" {
		dest, keys, want = stream, []string{stemsCarryStreamKey(p.UUID, p.Path)}, p.Next.Stream
	}
	if dest == nil {
		return
	}
	if stemsMarked(keys, *dest) || prepDigest(*dest) == want {
		p.Base, p.Next, p.To = *p.Next, nil, ""
	}
}

// compared keeps what a comparison found for as long as the copy is that file.
func (p *stemsPair) compared(copyPath string, shift int64) {
	p.Shift, p.CopySize, p.CopyTime = shift, 0, 0
	if st, err := os.Stat(copyPath); err == nil {
		p.CopySize, p.CopyTime = st.Size(), st.ModTime().UnixNano()
	}
}

func (p *stemsPair) knowsShift(copyPath string) bool {
	st, err := os.Stat(copyPath)
	return err == nil && p.CopySize != 0 && st.Size() == p.CopySize && st.ModTime().UnixNano() == p.CopyTime
}

func loadStemsPair(copyPath string) *stemsPair {
	for _, key := range stemsCarryKeys(copyPath) {
		b, err := os.ReadFile(filepath.Join(stemsPairsDir, key))
		if err != nil {
			continue
		}
		var p stemsPair
		if json.Unmarshal(b, &p) == nil && p.Path != "" {
			return &p
		}
	}
	return nil
}

func saveStemsPair(copyPath string, p *stemsPair) error {
	if err := os.MkdirAll(stemsPairsDir, 0o700); err != nil {
		return err
	}
	old, _ := os.ReadDir(stemsPairsDir)
	for _, f := range old {
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > stemsPairTTL {
			os.Remove(filepath.Join(stemsPairsDir, f.Name()))
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	for _, key := range stemsCarryKeys(copyPath) {
		if err := writeAtomicTemp(stemsPairsDir, ".pair-*", filepath.Join(stemsPairsDir, key), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// --- one row's work in place of the other's ----------------------------------------------------------------------------

// stemsReplaceSQL writes what the hook runs to give the row dst, analysed and known as it is now, what the DJ has on src, shift samples
// later: src's pads and loops in place of dst's, a removed one too, and src's grid if the DJ corrected it. A cue point nobody set does not
// replace one. after is dst as it will be; statements is "" when dst holds all of it already.
func stemsReplaceSQL(src, dst perfRow, shift int64) (statements string, after perfRow, what string, err error) {
	from, errC := decodeQuickCues(src.cues)
	loops, errL := decodeSavedLoops(src.loops)
	grid, errB := decodeBeatData(src.beat)
	to, errD := decodeQuickCues(dst.cues)
	theirLoops, errM := decodeSavedLoops(dst.loops)
	if err := errors.Join(errC, errL, errB, errD, errM); err != nil {
		return "", dst, "", err
	}
	_, samples, ok := trackLength(dst.track)
	if !ok {
		return "", dst, "", errBlob
	}
	by, length := float64(shift), float64(samples)
	inside := func(p float64) bool { return p >= 0 && p <= length }

	merged := to
	merged.slots = slices.Clone(from.slots)
	for i, c := range merged.slots {
		if c.pos == -1 {
			continue
		}
		if merged.slots[i].pos = c.pos + by; shift != 0 && !inside(merged.slots[i].pos) {
			return "", dst, "", fmt.Errorf("hot cue %d would fall outside the other file", i+1)
		}
	}
	if from.cueSet {
		merged.cue, merged.cueSet = min(max(from.cue+by, 0), length), true
	}
	quick, err := merged.encode()
	if err != nil {
		return "", dst, "", err
	}
	after = dst
	after.cues = quick
	set := []string{"quickCues=" + sqlBlob(quick)}

	if loops.set() > 0 || theirLoops.set() > 0 {
		moved := slices.Clone(loops)
		if len(moved) == 0 {
			moved = make(savedLoops, 8)
			for i := range moved {
				moved[i] = savedLoop{start: -1, end: -1}
			}
		}
		for i, x := range moved {
			if x.hasStart {
				moved[i].start = x.start + by
			}
			if x.hasEnd {
				moved[i].end = x.end + by
			}
			if shift != 0 && (x.hasStart && !inside(moved[i].start) || x.hasEnd && !inside(moved[i].end)) {
				return "", dst, "", fmt.Errorf("saved loop %d would fall outside the other file", i+1)
			}
		}
		after.loops, after.activeLoops = moved.encode(), src.activeLoops
		set = append(set, "loops="+sqlBlob(after.loops), "activeOnLoadLoops="+sqlNumber(src.activeLoops))
	}

	var beat []byte
	if grid.corrected() {
		if beat, err = grid.moved(by, length); err != nil {
			return "", dst, "", err
		}
		after.beat = beat
		set = append(set, "beatData="+sqlBlob(beat))
	}
	if prepDigest(after) == prepDigest(dst) {
		return "", dst, "", nil
	}

	var out strings.Builder
	fmt.Fprintf(&out, "UPDATE PerformanceData SET %s WHERE trackId=@ID AND trackId=%d AND (SELECT uuid FROM Information)=%s AND quickCues IS %s AND loops IS %s",
		strings.Join(set, ", "), dst.id, sqlText(dst.uuid), sqlBlob(dst.cues), sqlBlob(dst.loops))
	if beat != nil {
		fmt.Fprintf(&out, " AND beatData IS %s;\n", sqlBlob(dst.beat))
		fmt.Fprintf(&out, "UPDATE Track SET bpm=%s, bpmAnalyzed=%s WHERE id=@ID AND changes()>0;\n", sqlNumber(src.bpm), sqlNumber(src.bpmAnalyzed))
	} else {
		out.WriteString(";\n")
	}

	parts := []string{strconv.Itoa(from.hotCues()) + " hot cues", strconv.Itoa(loops.set()) + " saved loops"}
	if from.cueSet {
		parts = append(parts, "the cue point")
	}
	if beat != nil {
		parts = append(parts, "the beat grid")
	}
	return out.String(), after, strings.Join(parts, ", "), nil
}

// --- back to the streamed row --------------------------------------------------------------------------------------------

// carryBackLater is carryBack on its own: a deck's report of a deletion does not wait for two libraries and perhaps a comparison.
func (s *Server) carryBackLater(copyPath string) {
	e := &s.stemsEar
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-s.closed:
		return
	default:
	}
	e.running.Add(1)
	go func() {
		defer e.running.Done()
		s.carryBack(copyPath)
	}()
}

// carryBack gives the streamed row what the DJ set on the copy whose Stems were just deleted, if the DJ set anything there since the two
// were alike and nothing on the streamed row. The statements wait for the hook until Engine next reads that row.
func (s *Server) carryBack(copyPath string) {
	note := loadStemsPair(copyPath)
	if note == nil {
		return // never loaded with Stems as a streamed song
	}
	ctx, cancel := context.WithTimeout(context.Background(), stemsEarLimit)
	defer cancel()
	dataRoot, mediaRoot := s.shadow.dataRoot, s.shadow.mediaRoot
	copies, err := readCopyRows(ctx, engineLibrary(copyPath, dataRoot, mediaRoot), copyPath)
	mine := firstAnalysed(copies)
	if mine == nil {
		if err != nil {
			log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, the library of the copy did not answer: %v", err)
		}
		return
	}
	row := note.row(s.streamedRows(ctx, "t.path = ?", []any{note.Path}, func(path, _ string) bool { return path == note.Path }))
	note.settle(copyPath, row, mine)
	held := prepDigest(*mine)
	if !workChanged(held, note.Base.Copy) {
		return // nothing new on the copy
	}
	switch {
	case row == nil:
		log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, its library is not there")
		return
	case workChanged(prepDigest(*row), note.Base.Stream):
		log.Printf("stream-sync: stems cues: both the streamed song and its copy with Stems have new work: each keeps its own")
		return
	case !analysed(row):
		log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, Engine never analysed it")
		return
	}
	shift := note.Shift
	if !note.knowsShift(copyPath) {
		sound, ok := s.soundOfPair(ctx, *row, copies, copyPath, nil)
		if !ok {
			return
		}
		shift = sound.shift
		note.compared(copyPath, shift)
	}
	statements, after, what, err := stemsReplaceSQL(*mine, *row, -shift)
	if err != nil {
		log.Printf("stream-sync: stems cues: not taken back to the streamed song: %v", err)
		return
	}
	if statements == "" {
		return
	}
	note.Next, note.To = &stemsSides{Stream: prepDigest(after), Copy: held}, "stream"
	if err := handOver(copyPath, note, []string{stemsCarryStreamKey(row.uuid, row.path)}, statements); err != nil {
		log.Printf("stream-sync: stems cues: not taken back to the streamed song: %v", err)
		return
	}
	log.Printf("stream-sync: stems cues: %s of the copy with Stems for the streamed song at its next load (moved %d samples)", what, -shift)
}

// handOver notes the pair and leaves the statements for the hook, under keys, forgetting that it filled that row before.
func handOver(copyPath string, note *stemsPair, keys []string, statements string) error {
	for _, key := range keys {
		os.Remove(filepath.Join(stemsCarriedDir, key))
	}
	if err := saveStemsPair(copyPath, note); err != nil {
		return err
	}
	return writeStemsCarry(keys, statements)
}
