"""The ticked songs of a list are the songs the DJ ticked, at every library number (tools/ui-mod/build_packs.py).

Engine's number of a song in a list is library number x 2^48 + the song's own number; a page's script holds it as a double. A drive is library 16
at its first insertion and 4 higher at each further one, so from the fifth insertion on a row reads as a neighbouring song's number: the ticked
song's neighbour went into the playlist. The stand-in Engine here rounds as Engine does (Number() of the exact digits) and answers its selection
with the exact text. The pages' own code, patched as the pack patches it, runs in node."""
import importlib.util
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BUILD_PACKS = Path(os.environ.get("SONGNUMBERS_BUILD_PACKS", ROOT / "tools/ui-mod/build_packs.py"))  # for a run on the code before
spec = importlib.util.spec_from_file_location("build_packs_song_numbers", BUILD_PACKS)
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

COMPONENTS = bp.ROOT + "Views/BrowseView/Components/"

# Only what the patches go into, and what the official page does there.
SELECT = """Item {
    property bool visualUpdateOnly: false

    onCheckedChanged: {
        if (visualUpdateOnly) {
            return
        }
        if (!dragHandle.payload) {
            dragHandle.payload = {}
        }
        const trackId = String(row.modelData.trackId)
        if (trackId === "" || trackId === "undefined" || trackId === "null") {
            return
        }
        if (checked) {
            dragHandle.payload[trackId] = {
                index: index,
                uniqueID: row.modelData.trackId,
            }
        } else {
            delete dragHandle.payload[trackId]
        }
        trackList.updateSelected()
    }
}
"""
TRACKLIST = """Item {
                function syncSongEditSelectionFromPayload() {
                    const payloadKey = String(row.modelData.trackId)
                    const isSelected = dragHandle.payloadContains(row.modelData.trackId)
                    if (isSelected && index >= 0 && dragHandle.payload && dragHandle.payload[payloadKey]) {
                        dragHandle.payload[payloadKey].index = index
                    }
                    if (songEditCheck.checked !== isSelected) {
                        songEditCheck.visualUpdateOnly = true
                        songEditCheck.setChecked(isSelected)
                        songEditCheck.visualUpdateOnly = false
                    }
                }
        function payloadContains(trackId) {
            if (!payload) {
                return false
            }
            return payload[String(trackId)] !== undefined
        }
}
"""


def block(text: str, head: str) -> str:
    """From `head` to the brace that closes its first one."""
    start = text.index(head)
    depth = 0
    for at in range(text.index("{", start), len(text)):
        depth += {"{": 1, "}": -1}.get(text[at], 0)
        if not depth:
            return text[start:at + 1]
    raise AssertionError(head)


def pages() -> dict:
    """The JavaScript of the two pages, patched as the pack patches them."""
    changes = bp.edits(False)
    select, track_list = SELECT, TRACKLIST
    for old, new in changes.get(COMPONENTS + "Components/Select.qml", []):
        select = bp.patch(select, old, new, "Select.qml")
    for old, new in changes[COMPONENTS + "TrackList.qml"]:
        if "payloadKey" in old or "function payloadContains" in old:
            track_list = bp.patch(track_list, old, new, "TrackList.qml")
    helper = re.search(r"\n\tfunction scExactId\([\s\S]*?\n\t\}", bp.SERVICES_MAIN)  # not there on the code before
    return {
        "HELPER": helper.group(0) if helper else "",
        "UNTICK": block(select, "function scUntick") if "function scUntick" in select else "undefined",
        "CHANGED": block(select, "onCheckedChanged:").partition(":")[2],
        "SYNC": block(track_list, "function syncSongEditSelectionFromPayload"),
        "KEY": block(track_list, "function payloadKey(") if "function payloadKey(" in track_list else "",
        "CONTAINS": block(track_list, "function payloadContains"),
    }


ENGINE = r"""
const assert = require('node:assert/strict');
const STRIDE = 1n << 48n;
const exact = (library, song) => String(BigInt(library) * STRIDE + BigInt(song));
let asked = 0, later = [], broken = '';
const Qt = { callLater: f => later.push(f) };
const settle = () => { const run = later; later = []; run.forEach(f => f()) };
HELPER
const root = typeof scExactId === 'function' ? { scExactId } : {};

// Engine: a list's rows hold exact numbers; a page reads them as doubles, the selection answers with the digits.
function controller(songs) {
    let selected = [];
    const at = row => ({ row, valid: row >= 0 && row < songs.length });
    const selection = {
        get selectedIndexes() { return selected.slice() },
        select(index, how) {
            if (broken === 'nothing') return;
            if (how & 1) selected = [];
            if (how & 2 && !selected.some(i => i.row === index.row)) selected.push(at(index.row));
        },
        isSelected(index) { return selected.some(i => i.row === index.row) },
        clearSelection() { selected = [] },
    };
    return {
        songs, collectionSelectionModel: selection, collectionModel: { index: at },
        getSelectedTrackUniversalIds() {
            asked++;
            if (broken === 'gone') return '';
            return selected.map(i => songs[i.row]).join(';');
        },
        rows() { return selected.map(i => i.row) },
    };
}

// The list on the screen: a delegate per row, made anew as after scrolling.
function screen(c) {
    const trackList = { collectionController: c, updateSelected() {} };
    const dragHandle = { payload: undefined };
    dragHandle.payloadContains = id => { with (dragHandle) { return contains(id) } };
    function contains(trackId) { const payload = dragHandle.payload; CONTAINS; return payloadContains(trackId) }
    dragHandle.payloadKey = (trackId, rowIndex) => { const payload = dragHandle.payload; KEY; return payloadKey(trackId, rowIndex) };
    function delegate(index) {
        const row = { modelData: { trackId: Number(c.songs[index]) } };
        const box = {
            checked: false, visualUpdateOnly: false,
            setChecked(value) { if (value !== this.checked) { this.checked = value; changed() } },
        };
        with (box) { box.scUntick = UNTICK }  // the page's own function, in the checkbox's scope
        const changed = () => { with (box) { (function () CHANGED).call(box) } };
        const songEditCheck = box;
        SYNC
        syncSongEditSelectionFromPayload();
        return { box, sync: syncSongEditSelectionFromPayload };
    }
    return {
        dragHandle, delegate,
        tick(index, on = true) { const d = delegate(index); d.box.setChecked(on); settle(); return d },
        shown() { return c.songs.map((_, i) => delegate(i).box.checked ? i : -1).filter(i => i >= 0) },
        dragged() { return Object.values(dragHandle.payload || {}).sort((a, b) => a.index - b.index).map(t => t.uniqueID) },
    };
}
"""

SCENARIOS = r"""
// every library number a drive can come to: the ticked songs, and only they, are handed on
for (const library of [16, 31, 32, 40, 64, 200]) {
    const songs = [1, 2, 3, 4, 5, 6, 7, 8].map(n => exact(library, n));
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 6 }, 1 | 2);
    asked = 0;
    for (const row of [2, 3, 4]) s.tick(row);
    const high = library >= 32;
    assert.deepEqual(s.dragged(), [2, 3, 4].map(i => high ? songs[i] : Number(songs[i])), `three neighbours at library ${library}`);
    assert.deepEqual(s.shown(), [2, 3, 4], `the ticks at library ${library}`);
    if (!high) assert.equal(asked, 0, `nothing is asked at library ${library}`);
    assert.deepEqual(c.rows(), [6], 'the selection is what it was');
    s.tick(3, true);
    s.delegate(3).box.setChecked(false);  // scrolled away and back: a new delegate takes the tick off
    assert.deepEqual(s.dragged(), [2, 4].map(i => high ? songs[i] : Number(songs[i])), `untick at library ${library}`);
    assert.deepEqual(s.shown(), [2, 4]);
}
// one song in the library, a neighbour that does not exist, two drives in one list, several rows selected before
{
    const songs = [exact(33, 1), exact(36, 3), exact(36, 4), exact(36, 7)];
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 1 }, 1 | 2);
    c.collectionSelectionModel.select({ row: 2 }, 2);
    for (const row of [0, 1, 3]) s.tick(row);
    assert.deepEqual(s.dragged(), [songs[0], songs[1], songs[3]]);
    assert.deepEqual(s.shown(), [0, 1, 3]);
    assert.deepEqual(c.rows(), [1, 2], 'both rows stay selected');
    const empty = controller(songs), e = screen(empty);
    e.tick(0);
    assert.deepEqual(empty.rows(), [], 'nothing selected stays nothing');
}
// Engine does not answer: no tick and nothing to drag, never the rounded number
for (const how of ['gone', 'nothing']) {
    const songs = [exact(40, 1), exact(40, 2), exact(40, 3)];
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 0 }, 1 | 2);
    broken = how;
    const d = s.tick(2);
    assert.deepEqual(s.dragged(), [], how);
    assert.equal(d.box.checked, false, 'no half-ticked row');
    assert.equal(d.box.visualUpdateOnly, false);
    broken = '';
    assert.deepEqual(c.rows(), [0]);
}
// ... and a tick that was there comes off without an answer, its neighbour's stays
{
    const songs = [exact(40, 3), exact(40, 4)];  // both read ...244
    const c = controller(songs), s = screen(c);
    s.tick(0); s.tick(1);
    const d = s.delegate(1);
    assert.equal(d.box.checked, true);
    broken = 'gone';
    d.box.setChecked(false); settle();
    broken = '';
    assert.deepEqual(s.dragged(), [songs[0]]);
}
"""


@unittest.skipUnless(shutil.which("node"), "Node is required to run the screens' JavaScript")
class TickedSongs(unittest.TestCase):
    def test_the_ticked_songs_are_handed_on_at_every_library_number(self):
        script = ENGINE
        for name, code in pages().items():
            script = script.replace(name, code)
        result = subprocess.run(["node", "-e", script + SCENARIOS], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr[-3000:])


if __name__ == "__main__":
    unittest.main()
