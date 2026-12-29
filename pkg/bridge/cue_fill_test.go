package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A stick with only export.pdb and a track rekordbox has no beat grid for (#606 No. 23): its hot cues and loops never
// reached the pads. The load gives the row the cues and loops alone, and write-back moves or removes one of rekordbox's
// cues only where the files still have what that load gave.

var cueFillCues = []rekordbox.Cue{
	{HotCue: 1, TimeMS: 500, Name: "A", Color: [4]byte{255, 0x30, 0x5a, 0xff}},
	{HotCue: 4, TimeMS: 900, Name: "D", Color: [4]byte{255, 0x30, 0x5a, 0xff}},
	{Loop: true, TimeMS: 1500, EndMS: 1750, Name: "Break"},
}

const (
	cueFillBare = 1 // the track without a grid
	cueFillFull = 2 // one with a grid: what the tests take Engine's own analysis from
)

// cueFillExport is rekordbox's export of the bare track's cue lists.
func cueFillExport(t *testing.T, mount string, cues []rekordbox.Cue) {
	t.Helper()
	issue381WriteTrackANLZ(t, mount, cueFillBare, cues, time.Unix(1700000000, 0))
	for _, ext := range []string{"DAT", "EXT"} {
		file := filepath.Join(mount, issue381ANLZRel(cueFillBare, ext))
		if err := os.WriteFile(file, noBeatGrid(mustReadFile(t, file)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func cueFillStick(t *testing.T) (mount string, id int64) {
	t.Helper()
	base := t.TempDir()
	t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
	mount = filepath.Join(base, "stick")
	wav := testfixture.WAV(false)
	pdb := issue381BuildPDB(2, uint32(len(wav)))
	le := binary.LittleEndian
	for off := testfixture.PageSize; off+136 < len(pdb); off += 2 {
		if le.Uint32(pdb[off+72:]) == cueFillBare && le.Uint32(pdb[off+8:]) == 48000 && le.Uint32(pdb[off+56:]) == 12000 {
			le.PutUint32(pdb[off+56:], 0) // no tempo
		}
	}
	for i := 1; i <= 2; i++ {
		testfixture.Write(t, mount, issue381TrackRel(i), wav)
		issue381WriteTrackANLZ(t, mount, i, cueFillCues, time.Unix(1700000000, 0))
	}
	cueFillExport(t, mount, cueFillCues)
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", pdb)
	mountNow(t, mount, MountOptions{OnDemand: true})
	return mount, trackOf(t, snapshot(t, mount), issue381TrackRel(cueFillBare)).EngineID
}

func cueFillAsk(t *testing.T, mount string) (*OnDemandResult, *CuesOnly, error) {
	t.Helper()
	s := snapshot(t, mount)
	tr := trackOf(t, s, issue381TrackRel(cueFillBare))
	res, err := NewOnDemandBuilder().Build(context.Background(), OnDemandRequest{Mount: mount, UUID: s.LibraryUUID, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1})
	var cues *CuesOnly
	errors.As(err, &cues)
	return res, cues, err
}

// cueFillLoad is the first load: the note, the row as the hook writes it, and Engine's own analysis beside the cues it read.
func cueFillLoad(t *testing.T, mount string, id int64) {
	t.Helper()
	_, cues, err := cueFillAsk(t, mount)
	if cues == nil {
		t.Fatalf("the load gets no cues for a track without a grid: %v", err)
	}
	if !errors.Is(err, ErrOnDemandDegraded) {
		t.Fatalf("to everyone else the track is one Engine has to analyse: %v", err)
	}
	s := snapshot(t, mount)
	if err = NoteCuesFilled(mount, s.LibraryUUID, cues); err != nil {
		t.Fatal(err)
	}
	p, err := rbstate.DecodePerf(cues.Result.RBXA1)
	if err != nil || len(p.Beats) != 0 || len(p.TrackData) != 0 || p.Complete {
		t.Fatalf("an answer with an analysis in it: %v", err)
	}
	cueFillEngine(t, mount, id, p.QuickCues, p.Loops)
}

// cueFillEngine stores the row as Engine does after it analysed the track itself: its own grid, and the cues it had read.
func cueFillEngine(t *testing.T, mount string, id int64, cues, loops []byte) {
	t.Helper()
	s := snapshot(t, mount)
	other := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, issue381TrackRel(cueFillFull)))
	if cues == nil { // no pad set, the CUE point not moved
		q := []byte{0, 0, 0, 0, 0, 0, 0, 8}
		for range 8 {
			q = append(binary.BigEndian.AppendUint64(append(q, 0), math.Float64bits(-1)), 0, 0, 0, 0)
		}
		var err error
		if cues, err = enginedb.QCompress(append(q, make([]byte, 17)...)); err != nil {
			t.Fatal(err)
		}
	}
	db := openStickDB(t, mount)
	defer db.Close()
	_, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=? WHERE trackId=?`,
		other.TrackData, other.Overview, ownGrid(t, other.Beats), cues, loops, id)
	if err == nil {
		_, err = db.Exec(`UPDATE Track SET isAnalyzed=1, bpmAnalyzed=120, lastEditTime=1800000000 WHERE id=?`, id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// cueFillEdits dates the deck's edits apart: write-back tells one from the last by Track.lastEditTime, in seconds.
var cueFillEdits int64 = 1800000000

// cueFillPad is the DJ on pad (0 is A): a hot cue at ms, or, with ms < 0, the pad cleared.
func cueFillPad(t *testing.T, mount string, id int64, pad int, ms float64) {
	t.Helper()
	q, err := enginedb.QUncompress(readPerfRow(t, mount, id).cues, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	out, off := bytes.Clone(q[:8]), 8
	for i := range 8 {
		n := 1 + int(q[off]) + 12
		entry := q[off : off+n]
		if i == pad && ms >= 0 {
			entry = append(binary.BigEndian.AppendUint64([]byte{1, 'N'}, math.Float64bits(ms*48)), 255, 0, 255, 0)
		} else if i == pad {
			entry = append(binary.BigEndian.AppendUint64([]byte{0}, math.Float64bits(-1)), 0, 0, 0, 0)
		}
		out = append(out, entry...)
		off += n
	}
	cues, err := enginedb.QCompress(append(out, q[off:]...))
	if err != nil {
		t.Fatal(err)
	}
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err = db.Exec(`UPDATE PerformanceData SET quickCues=? WHERE trackId=?`, cues, id); err == nil {
		cueFillEdits += 10
		_, err = db.Exec(`UPDATE Track SET lastEditTime=? WHERE id=?`, cueFillEdits, id)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// cueText is one cue of a file as "A500;" or "loop1500-1750;".
func cueText(c rekordbox.Cue) string {
	name := ""
	if c.HotCue > 0 {
		name = string(rune('A' + c.HotCue - 1))
	}
	if c.Loop {
		return fmt.Sprintf("%sloop%d-%d;", name, c.TimeMS, c.EndMS)
	}
	return fmt.Sprintf("%s%d;", name, c.TimeMS)
}

// cueFillFiles checks both cue files of the bare track, which never get a grid. want is the .EXT; the .DAT has
// pads A to C alone.
func cueFillFiles(t *testing.T, mount, when, want string) {
	t.Helper()
	for _, ext := range []string{"DAT", "EXT"} {
		var list []string
		for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(cueFillBare, ext)) {
			list = append(list, cueText(c))
		}
		slices.Sort(list)
		got, want := strings.Join(list, ""), want
		if ext == "DAT" {
			want = strings.ReplaceAll(want, "D900;", "")
		}
		if got != want {
			t.Errorf("%s: .%s has %q, want %q", when, ext, got, want)
		}
		raw := mustReadFile(t, filepath.Join(mount, issue381ANLZRel(cueFillBare, ext)))
		if bytes.Contains(raw, []byte("PQTZ")) || bytes.Contains(raw, []byte("PQT2")) {
			t.Errorf("%s: .%s got a beat grid", when, ext)
		}
	}
}

func cueFillPasses(t *testing.T, mount string) {
	t.Helper()
	for range 2 {
		passNow(t, mount)
	}
}

const cueFillAsExported = "A500;D900;loop1500-1750;"

func TestCuesOfATrackWithoutAGridReachItsRowAndComeBackAsSet(t *testing.T) {
	mount, id := cueFillStick(t)
	files := pioneerFiles(t, mount)
	if row := readPerfRow(t, mount, id); row.cues != nil || row.loops != nil {
		t.Fatal("the insert already gave the row cues")
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true}) // out and in again
	cueFillPasses(t, mount)
	if changed := changedPioneerFiles(t, mount, files); len(changed) != 0 {
		t.Fatalf("loaded and nothing touched, but changed: %v", changed)
	}

	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a new pad C", "A500;C2000;D900;loop1500-1750;")
	cueFillPad(t, mount, id, 2, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "C cleared again", cueFillAsExported)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "rekordbox's D cleared", "A500;loop1500-1750;")
	cueFillPad(t, mount, id, 0, 700)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "A moved", "A700;loop1500-1750;")
}

// Engine can store a row it read before the cues were in it. Its empty pads are no deletions.
func TestARowEngineStoredWithoutTheCuesDeletesNoneOfThem(t *testing.T) {
	mount, id := cueFillStick(t)
	_, cues, err := cueFillAsk(t, mount)
	if cues == nil {
		t.Fatal(err)
	}
	if err = NoteCuesFilled(mount, snapshot(t, mount).LibraryUUID, cues); err != nil {
		t.Fatal(err)
	}
	cueFillEngine(t, mount, id, nil, nil)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "stored without cues", cueFillAsExported)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then a pad C", "A500;C2000;D900;loop1500-1750;")
	cueFillPad(t, mount, id, 0, 3000) // the pad rekordbox has its A on: the deck never saw it, rekordbox's stays
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "then a pad A", "A500;C2000;D900;loop1500-1750;")
}

// rekordbox changed the cues after the load gave them: two readings, so none of rekordbox's is moved or brought back.
func TestANewExportsCuesStandBesideARowFilledFromTheOldOne(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	moved := []rekordbox.Cue{{HotCue: 1, TimeMS: 700, Name: "A"}, {Loop: true, TimeMS: 1500, EndMS: 1750, Name: "Break"}} // A moved, D deleted
	cueFillExport(t, mount, moved)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a pad C after a new export", "A700;C2000;loop1500-1750;")
}

// A power cut can leave a note half written; the next one must still be read.
func TestAHalfWrittenNoteOfCuesDoesNotTakeTheNextWithIt(t *testing.T) {
	mount, id := cueFillStick(t)
	note := filepath.Join(dbDir(mount), cuesFilledName)
	if err := os.WriteFile(note, []byte("\n{\"u\":\"cut"), 0o644); err != nil {
		t.Fatal(err)
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 3, -1)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "D cleared", "A500;loop1500-1750;")
}

// A track whose files cannot all be read stays as it is, and so does a track that has no cues.
func TestNoCuesAreGivenFromFilesThatCannotBeRead(t *testing.T) {
	mount, id := cueFillStick(t)
	ext := filepath.Join(mount, issue381ANLZRel(cueFillBare, "EXT"))
	good := mustReadFile(t, ext)
	if err := os.WriteFile(ext, []byte("PMAI damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, cues, err := cueFillAsk(t, mount); res != nil || cues != nil || err == nil {
		t.Fatalf("cues from half the files: %v", err)
	}
	if err := os.WriteFile(ext, good, 0o600); err != nil {
		t.Fatal(err)
	}
	cueFillExport(t, mount, nil)
	if _, cues, err := cueFillAsk(t, mount); cues != nil {
		t.Fatalf("an answer with no cues in it: %v", err)
	}
	if row := readPerfRow(t, mount, id); row.cues != nil {
		t.Fatal("the row changed")
	}
}

// The same through the next insert: nothing of the old cues goes into the new export's files.
func TestTheInsertOfANewExportWritesNoneOfTheOldCuesBack(t *testing.T) {
	mount, id := cueFillStick(t)
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillExport(t, mount, []rekordbox.Cue{{HotCue: 1, TimeMS: 700, Name: "A"}})
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), later, later); err != nil {
		t.Fatal(err)
	}
	files := pioneerFiles(t, mount)
	mountNow(t, mount, MountOptions{OnDemand: true})
	cueFillPasses(t, mount)
	if changed := changedPioneerFiles(t, mount, files); len(changed) != 0 {
		t.Fatalf("a new export inserted and nothing touched, but changed: %v", changed)
	}
	// The row is its stub again (the insert found it as the last load left it), and the next load gives the new cues.
	if row := readPerfRow(t, mount, id); row.cues != nil || row.loops != nil || row.beats != nil {
		t.Fatalf("the row after the insert of the new export: %d bytes of cues, %d of grid", len(row.cues), len(row.beats))
	}
	cueFillLoad(t, mount, id)
	cueFillPasses(t, mount)
	cueFillPad(t, mount, id, 2, 2000)
	cueFillPasses(t, mount)
	cueFillFiles(t, mount, "a pad C after loading the new export", "A700;C2000;")
}
