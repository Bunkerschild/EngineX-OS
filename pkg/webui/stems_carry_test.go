package webui

// #470: a streamed song keeps what the DJ prepared on it when it is loaded with its Stems.

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const (
	carryURI  = "streaming://TIDAL/Track/77640617"
	carryRate = 44100
	carryLen  = 8 * carryRate
)

// carrySong is a sound that is like itself at one place only.
func carrySong(n int) []int16 {
	r := rand.New(rand.NewPCG(470, 1))
	out := make([]int16, n)
	smooth := 0.0
	for i := range out {
		smooth = 0.7*smooth + 0.3*(r.Float64()*2-1)
		out[i] = int16(smooth * 30000)
	}
	return out
}

func carryWAV(t *testing.T, path string, samples []int16) {
	t.Helper()
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, uint32(36+2*len(samples)))
	b = append(b, "WAVEfmt "...)
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(carryRate), uint32(2 * carryRate), uint16(2), uint16(16)} {
		b, _ = binary.Append(b, binary.LittleEndian, v)
	}
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(2*len(samples)))
	b, _ = binary.Append(b, binary.LittleEndian, samples)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func qz(t *testing.T, raw []byte) []byte {
	t.Helper()
	b, err := enginedb.QCompress(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func carryTrackData(t *testing.T, samples int) []byte {
	raw := binary.BigEndian.AppendUint64(nil, math.Float64bits(carryRate))
	raw = binary.BigEndian.AppendUint64(raw, uint64(samples))
	raw = binary.BigEndian.AppendUint32(raw, 7)
	return qz(t, append(raw, make([]byte, 24)...))
}

// carryBeats is a beatData blob with two markers a grid; the DJ's grid is moved by moved samples against Engine's.
func carryBeats(t *testing.T, samples int, moved float64) []byte {
	raw := binary.BigEndian.AppendUint64(nil, math.Float64bits(carryRate))
	raw = binary.BigEndian.AppendUint64(raw, math.Float64bits(float64(samples)))
	raw = append(raw, 1)
	for _, by := range []float64{0, moved} {
		raw = binary.BigEndian.AppendUint64(raw, 2)
		for _, m := range [][3]int64{{-90000, -4, 20}, {360000, 16, 0}} {
			raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(float64(m[0])+by))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(m[1]))
			raw = binary.LittleEndian.AppendUint32(raw, uint32(m[2]))
			raw = binary.LittleEndian.AppendUint32(raw, 0)
		}
	}
	return qz(t, raw)
}

func carryCues(t *testing.T, hot map[int]float64, cue float64, set bool) []byte {
	q, err := decodeQuickCues(nil)
	if err != nil {
		t.Fatal(err)
	}
	for slot, pos := range hot {
		q.slots[slot-1] = quickCue{name: []byte("Cue é"), pos: pos, color: [4]byte{255, byte(slot), 2, 3}}
	}
	q.cue, q.cueSet, q.firstCue = cue, set, 10000
	b, err := q.encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func carryLoops(loops map[int][2]float64) []byte {
	l := make(savedLoops, 8)
	for i := range l {
		l[i] = savedLoop{start: -1, end: -1}
	}
	for slot, x := range loops {
		l[slot-1] = savedLoop{name: []byte("Loop"), start: x[0], end: x[1], hasStart: true, hasEnd: true, color: [4]byte{255, 0, 255, 0}}
	}
	return l.encode()
}

type carryDeck struct {
	s                *Server
	lib, drive       string // the unit's own library, a drive's library
	copyPath, stream string
	own, prepared    *sql.DB
	source           perfRow
}

var carryHot = map[int]float64{1: 30011, 2: 150018, 8: 250007}
var carryLoop = map[int][2]float64{1: {100001, 144101}, 3: {200003, 288211}}

// newCarryDeck is a unit on which Plain Track was streamed, prepared (on a drive's library, where Engine keeps a streamed row when a
// drive is selected) and given its Stems: the copy stands in the unit's own library, not analysed.
func newCarryDeck(t *testing.T, copySound []int16) *carryDeck {
	t.Helper()
	data, media, run := t.TempDir(), t.TempDir(), t.TempDir()
	was := []string{shadowDataRoot, shadowMediaRoot, stemsCarryDir, stemsCarriedDir}
	shadowDataRoot, shadowMediaRoot = data, media
	stemsCarryDir, stemsCarriedDir = filepath.Join(run, "carry"), filepath.Join(run, "carried")
	t.Cleanup(func() {
		shadowDataRoot, shadowMediaRoot, stemsCarryDir, stemsCarriedDir = was[0], was[1], was[2], was[3]
	})
	d := &carryDeck{
		lib:      filepath.Join(data, "AppDataUser/AIR Music Technology/Engine/Engine Library"),
		drive:    filepath.Join(media, "STICK", "Engine Library"),
		copyPath: filepath.Join(data, "enginex/Stream/Stems/official-tidal-77640617/Mock Artist - Plain Track.wav"),
		stream:   filepath.Join(data, "downloads/TIDAL/f004707852e7bfaae999e88fde9ed0be8cde1a74.wav"),
	}
	carryWAV(t, d.stream, carrySong(carryLen))
	carryWAV(t, d.copyPath, copySound)
	open := func(lib, uuid string) *sql.DB {
		schema, err := os.ReadFile("../enginedb/schema.sql")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(lib, "Database2"), 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(lib, "Database2/m.db")}).String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		d.exec(t, db, "DELETE FROM Information")
		d.exec(t, db, "INSERT INTO Information(uuid, schemaVersionMajor) VALUES(?, 3)", uuid)
		return db
	}
	d.own, d.prepared = open(d.lib, "uuid-own"), open(d.drive, "uuid-stick")
	d.exec(t, d.prepared, "INSERT INTO Track(id, path, uri, isAnalyzed, bpm, bpmAnalyzed, key, isBeatGridLocked, fileType, fileBytes) VALUES(4, ?, ?, 1, 117, 117.02, 7, 0, 'wav', ?)",
		carryURI, carryURI, 44+2*carryLen)
	d.source = perfRow{track: carryTrackData(t, carryLen), overview: []byte("overview"), beat: carryBeats(t, carryLen, 22615),
		cues: carryCues(t, carryHot, 120007, true), loops: carryLoops(carryLoop)}
	d.exec(t, d.prepared, "INSERT OR REPLACE INTO PerformanceData(trackId, trackData, overviewWaveFormData, beatData, quickCues, loops, activeOnLoadLoops) VALUES(4,?,?,?,?,?,2)",
		d.source.track, d.source.overview, d.source.beat, d.source.cues, d.source.loops)
	rel, err := filepath.Rel(d.lib, d.copyPath)
	if err != nil {
		t.Fatal(err)
	}
	d.exec(t, d.own, "INSERT INTO Track(id, path, filename, isAnalyzed) VALUES(1, ?, ?, 0)", rel, filepath.Base(d.copyPath))
	d.exec(t, d.own, "INSERT OR REPLACE INTO PerformanceData(trackId) VALUES(1)")
	d.s = New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, NewJobs(Pipeline{Catalog: noCatalog{}}))
	t.Cleanup(d.s.Close)
	return d
}

func (d *carryDeck) exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (d *carryDeck) carry() {
	d.s.carryPrepared(context.Background(), []string{carryURI}, "tidal-77640617", d.copyPath, nil)
}

// statements is what waits for the hook for the copy, "" when nothing does.
func (d *carryDeck) statements() string {
	b, _ := os.ReadFile(filepath.Join(stemsCarryDir, stemsCarryKey(d.copyPath)))
	return string(b)
}

// read runs what waits as the hook does when Engine reads the copy's row (tools/ui-mod/stems_carry.h), and returns the row.
func (d *carryDeck) read(t *testing.T) (row perfRow, analyzed int) {
	t.Helper()
	if s := d.statements(); s != "" {
		d.exec(t, d.own, strings.ReplaceAll(s, "@ID", "1"))
	}
	if err := d.own.QueryRow("SELECT p.trackData, p.overviewWaveFormData, p.beatData, p.quickCues, p.loops, t.isAnalyzed, t.bpmAnalyzed, t.key "+
		"FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=1").
		Scan(&row.track, &row.overview, &row.beat, &row.cues, &row.loops, &analyzed, &row.bpmAnalyzed, &row.tkey); err != nil {
		t.Fatal(err)
	}
	return row, analyzed
}

// prepared reads what a row holds of the DJ's work: hot cue places, cue point, loops, and the DJ's grid's first marker.
func prepared(t *testing.T, row perfRow) (hot map[int]float64, cue float64, loops map[int][2]float64, grid float64) {
	t.Helper()
	q, err := decodeQuickCues(row.cues)
	if err != nil {
		t.Fatal(err)
	}
	hot = map[int]float64{}
	for i, c := range q.slots {
		if c.pos != -1 {
			hot[i+1] = c.pos
			if string(c.name) != "Cue é" || c.color != [4]byte{255, byte(i + 1), 2, 3} {
				t.Errorf("hot cue %d: name %q, colour %v", i+1, c.name, c.color)
			}
		}
	}
	l, err := decodeSavedLoops(row.loops)
	if err != nil {
		t.Fatal(err)
	}
	loops = map[int][2]float64{}
	for i, x := range l {
		if x.hasStart {
			loops[i+1] = [2]float64{x.start, x.end}
		}
	}
	b, err := decodeBeatData(row.beat)
	if err != nil {
		t.Fatal(err)
	}
	return hot, q.cue, loops, math.Float64frombits(binary.LittleEndian.Uint64(b.dj[8:]))
}

func movedBy(by float64) (map[int]float64, map[int][2]float64) {
	hot, loops := map[int]float64{}, map[int][2]float64{}
	for k, v := range carryHot {
		hot[k] = v + by
	}
	for k, v := range carryLoop {
		loops[k] = [2]float64{v[0] + by, v[1] + by}
	}
	return hot, loops
}

func (d *carryDeck) wants(t *testing.T, row perfRow, by float64) {
	t.Helper()
	hot, cue, loops, grid := prepared(t, row)
	wantHot, wantLoops := movedBy(by)
	if !reflect.DeepEqual(hot, wantHot) || cue != 120007+by || !reflect.DeepEqual(loops, wantLoops) || grid != -90000+22615+by {
		t.Fatalf("the copy has hot cues %v, cue %v, loops %v, grid at %v; want them moved by %v", hot, cue, loops, grid, by)
	}
}

// The deck asks for the copy right before it loads it: from that moment the copy's row gets all of it, as the hook runs it.
func TestStemsLocalCarriesWhatWasPreparedOnTheStreamedSong(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	entry := stemmedTrack{Track: providers.Track{Provider: officialProvider, ID: "tidal-77640617", Title: "Plain Track"}, Path: d.copyPath}
	if err := d.s.addStemmed("tidal", entry); err != nil {
		t.Fatal(err)
	}
	stemsFile := filepath.Join(d.lib, "Stems", "1 uuid-own.stems")
	os.MkdirAll(filepath.Dir(stemsFile), 0o755)
	if err := os.WriteFile(stemsFile, []byte("stems"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/v1/enginex/stems/local?uri="+url.QueryEscape(carryURI), nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	d.s.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ready":true`) {
		t.Fatalf("stems/local: %d %s", w.Code, w.Body.String())
	}
	row, analyzed := d.read(t)
	d.wants(t, row, 0)
	// The same sound, so Engine need not analyse it again.
	if analyzed != 1 || !reflect.DeepEqual(row.track, d.source.track) || string(row.overview) != "overview" || row.bpmAnalyzed.Float64 != 117.02 || row.tkey.Float64 != 7 {
		t.Fatalf("analysis: analyzed %d, track data kept %v, overview %q, bpm %v, key %v", analyzed, reflect.DeepEqual(row.track, d.source.track), row.overview, row.bpmAnalyzed, row.tkey)
	}
}

// A copy that starts elsewhere (a cut, an encoder's lead-in): the cues move by exactly that, found by comparing the sound.
func TestStemsCarryMovesByWhatTheCopyIsShifted(t *testing.T) {
	song := carrySong(carryLen)
	for name, c := range map[string]struct {
		copy []int16
		by   float64
	}{
		"cut at the start": {song[1105:], -1105},
		"a lead-in":        {append(make([]int16, 2117), song...), 2117},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, c.copy)
			d.carry()
			row, analyzed := d.read(t)
			d.wants(t, row, c.by)
			if _, n, ok := trackLength(row.track); !ok || n != int64(len(c.copy)) || analyzed != 1 {
				t.Fatalf("length %d (ok %v), analyzed %d; want the copy's %d", n, ok, analyzed, len(c.copy))
			}
		})
	}
}

// A copy Engine has analysed since its Stems were made months ago: the DJ's work alone, its analysis stays.
func TestStemsCarryOverAnAnalysedCopy(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	own := perfRow{track: carryTrackData(t, carryLen), overview: []byte("its own"), beat: carryBeats(t, carryLen, 0), cues: carryCues(t, nil, 0, false), loops: carryLoops(nil)}
	d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", own.track, own.overview, own.beat, own.cues, own.loops)
	d.exec(t, d.own, "UPDATE Track SET isAnalyzed=1 WHERE id=1")
	os.Remove(d.stream) // the stream is gone: the very same length speaks for the sound
	d.carry()
	row, _ := d.read(t)
	d.wants(t, row, 0)
	if string(row.overview) != "its own" {
		t.Fatalf("overview %q: the copy's analysis was replaced", row.overview)
	}
	var on int
	if err := d.own.QueryRow("SELECT activeOnLoadLoops FROM PerformanceData WHERE trackId=1").Scan(&on); err != nil || on != 2 {
		t.Fatalf("loops on at a load: %d %v, want the streamed row's 2", on, err)
	}
}

func TestStemsCarryLeavesACopyWithCuesOfItsOwn(t *testing.T) {
	for name, set := range map[string]struct{ cues, loops []byte }{
		"a hot cue": {carryCues(t, map[int]float64{4: 5000}, 0, false), carryLoops(nil)},
		"a loop":    {carryCues(t, nil, 0, false), carryLoops(map[int][2]float64{2: {10, 20}})},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen))
			d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), set.cues, set.loops)
			d.carry()
			if s := d.statements(); s != "" {
				t.Fatalf("statements wait for a copy the DJ has prepared:\n%s", s)
			}
		})
	}
}

// What the DJ sets on the copy between the reading and the load is never overwritten.
func TestStemsCarryNeverOverwritesWhatCameInBetween(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), carryCues(t, nil, 0, false), carryLoops(nil))
	d.carry()
	theirs := carryCues(t, map[int]float64{5: 777}, 0, false)
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=? WHERE trackId=1", theirs)
	row, _ := d.read(t)
	if !reflect.DeepEqual(row.cues, theirs) {
		t.Fatal("a hot cue set in between was overwritten")
	}
}

// The row says how large the file was that Engine analysed it from. The quality of the stream changed since: what the deck holds now is not
// that file, although the Stems are made of it, and nothing is carried over. That file may still be named .temp, or be gone and stand beside
// the Stems' folder as the download they were made from: it is known by its size in both places.
func TestStemsCarryKnowsTheFileTheSongWasPreparedOn(t *testing.T) {
	t.Run("another quality now", func(t *testing.T) {
		d := newCarryDeck(t, carrySong(carryLen))
		longer := carrySong(carryLen + 2112)
		carryWAV(t, d.stream, longer)
		carryWAV(t, d.copyPath, longer)
		d.carry()
		if s := d.statements(); s != "" {
			t.Fatalf("statements wait although the DJ prepared on another file:\n%s", s)
		}
	})
	for name, file := range map[string]func(d *carryDeck) string{
		"still named .temp": func(d *carryDeck) string { return strings.TrimSuffix(d.stream, ".wav") + ".temp" },
		"beside the Stems": func(*carryDeck) string {
			return filepath.Join(shadowDataRoot, "enginex/Stream/official-tidal-77640617.wav")
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen)[1105:])
			if err := os.Rename(d.stream, file(d)); err != nil {
				t.Fatal(err)
			}
			d.carry()
			row, _ := d.read(t)
			d.wants(t, row, -1105)
		})
	}
}

// Once: the hook notes the row it filled, and a DJ who deletes the cues on the copy does not get them back.
func TestStemsCarryHappensOnce(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	os.MkdirAll(stemsCarriedDir, 0o755)
	os.WriteFile(filepath.Join(stemsCarriedDir, stemsCarryKey(d.copyPath)), []byte("uuid-own 1\n"), 0o644)
	d.carry()
	if d.statements() != "" {
		t.Fatal("a row that was carried over once gets it again")
	}
	// Another row (the library was set up anew) is another copy.
	os.WriteFile(filepath.Join(stemsCarriedDir, stemsCarryKey(d.copyPath)), []byte("uuid-old 1\n"), 0o644)
	d.carry()
	if d.statements() == "" {
		t.Fatal("the note of another library's row held this one back")
	}
}

func TestStemsCarryTakesNothingFromAnotherSound(t *testing.T) {
	other := carrySong(carryLen + 3000)[3000:]
	r := rand.New(rand.NewPCG(9, 9))
	for i := range other {
		other[i] = int16(r.IntN(40000) - 20000)
	}
	for name, sound := range map[string][]int16{"another recording of the same length": other, "another edit": carrySong(carryLen - 90000)[:]} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, sound)
			if name == "another edit" {
				os.Remove(d.stream)
			}
			d.carry()
			if s := d.statements(); s != "" {
				t.Fatalf("statements wait for another sound:\n%s", s)
			}
		})
	}
}

func TestStemsCarryDoesNothingForASongNobodyPrepared(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.exec(t, d.prepared, "UPDATE PerformanceData SET beatData=?, quickCues=?, loops=? WHERE trackId=4", carryBeats(t, carryLen, 0), carryCues(t, nil, 120007, false), carryLoops(nil))
	was := decodeSong
	decodeSong = func(context.Context, string) (decodedSong, error) {
		t.Fatal("a song was decoded for nothing")
		return decodedSong{}, nil
	}
	defer func() { decodeSong = was }()
	d.carry()
	if d.statements() != "" {
		t.Fatal("statements wait although nothing was prepared")
	}
}

// Music that repeats is like itself at many places: then no place is the answer.
func TestSoundLag(t *testing.T) {
	a := make([]float32, carryLen)
	for i, v := range carrySong(carryLen) {
		a[i] = float32(v) / 32768
	}
	for _, by := range []int{0, 1, -1, 529, -1105, 2112, 88200} {
		b := make([]float32, carryLen+100000)
		for i := range b {
			if j := i - by; j >= 0 && j < len(a) {
				b[i] = a[j]
			}
		}
		if lag, ok := soundLag(a, b, 3*carryRate); !ok || lag != by {
			t.Errorf("moved by %d: found %d (%v)", by, lag, ok)
		}
	}
	loop := make([]float32, carryLen)
	for i := range loop {
		loop[i] = a[i%22050]
	}
	if lag, ok := soundLag(loop, loop, 3*carryRate); ok {
		t.Errorf("a loop of half a second: found %d, want no answer", lag)
	}
}
