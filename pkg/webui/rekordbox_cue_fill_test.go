package webui

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A linked player loads a song rekordbox has no beat grid for from the other player's stick (#606 No. 23): the player
// with the stick gives the cues and loops, and the note of them lies on that stick, under its library's id.
func TestLinkedDeckGetsTheCuesOfASongWithoutAGrid(t *testing.T) {
	_, b, stick, _ := linkedDecks(t, nil)
	for _, ext := range []string{"DAT", "EXT"} {
		file := filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000."+ext)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		head := int(binary.BigEndian.Uint32(raw[4:]))
		bare := bytes.Clone(raw[:head])
		for off := head; off < len(raw); {
			n := int(binary.BigEndian.Uint32(raw[off+8:]))
			if tag := string(raw[off : off+4]); tag != "PQTZ" && tag != "PQT2" {
				bare = append(bare, raw[off:off+n]...)
			}
			off += n
		}
		binary.BigEndian.PutUint32(bare[8:], uint32(len(bare)))
		out, _, err := rekordbox.RewriteANLZCues(bare, []rekordbox.Cue{{HotCue: 1, TimeMS: 500}, {TimeMS: 700}}, ext == "EXT", false)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(stick, "Engine Library", "Database2")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := snap.Tracks[rbstate.FoldPath(testfixture.LargeTrackPath(1))]
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "m.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var key int64
	err = db.QueryRow(`SELECT pdbImportKey FROM Track WHERE id=?`, tr.EngineID).Scan(&key)
	if db.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(rbOnDemandRequest{DB: "net://" + linkFileOwner + "/STICK/Engine Library/Database2/m.db",
		UUID: snap.LibraryUUID, Path: "../" + tr.Rel, ID: tr.EngineID, ImportKey: key})
	if err != nil {
		t.Fatal(err)
	}

	answer := httptest.NewRecorder()
	b.serveRekordboxOnDemand(answer, httptest.NewRequest(http.MethodPost, RekordboxOnDemandRoute, bytes.NewReader(body)), true)
	if answer.Code != http.StatusOK {
		t.Fatalf("the linked player got %d: %s", answer.Code, answer.Body)
	}
	p, err := rbstate.DecodePerf(answer.Body.Bytes())
	if err != nil || len(p.QuickCues) == 0 || len(p.Beats) != 0 || len(p.TrackData) != 0 || p.Complete {
		t.Fatalf("not cues and loops alone: %v", err)
	}
	note, err := os.ReadFile(filepath.Join(dir, ".rb-cues-filled"))
	if err != nil || !bytes.Contains(note, []byte(`"u":"`+snap.LibraryUUID+`","id":`+strconv.FormatInt(tr.EngineID, 10)+`,`)) {
		t.Fatalf("no note on the drive that has the song: %v %s", err, note)
	}
}
