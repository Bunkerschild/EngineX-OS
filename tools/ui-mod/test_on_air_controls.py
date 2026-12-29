"""Deck broadcast controls without a firmware image or a network connection."""
import re
import shutil
import subprocess
import unittest

import build_packs as bp


class OnAirControls(unittest.TestCase):
    def test_placement(self):
        for quantize in ("    QuantizeButton {}\n", "    Buttons.QuantizeButton {\n        dividerVisible: true\n    }\n"):
            source = quantize + "    NextButton {}\n" + bp.SOUNDSWITCH_BUTTON
            result = bp.place_on_air(source)
            self.assertEqual(result, quantize + bp.ON_AIR_BUTTON + "    NextButton {}\n" + bp.SOUNDSWITCH_BUTTON)
        self.assertEqual(bp.place_on_air(bp.SOUNDSWITCH_BUTTON), bp.ON_AIR_BUTTON + bp.SOUNDSWITCH_BUTTON)

    def test_shared_controls(self):
        self.assertEqual(bp.load_dict()["Show Live Stream Controls"]["de"], "Livestream bereitstellen")
        self.assertIn('scCall("broadcastQuickAccess="', bp.SERVICES_ENTRIES)
        self.assertIn('!root.scHasMixer || root.scBroadcastState === "unconfigured"', bp.SERVICES_ENTRIES)
        for qml in (bp.ON_AIR_BUTTON, bp.ON_AIR_TILE):
            for token in ("root.scOnAirColor", "root.scToggleOnAir()", "root.scShowOnAir"):
                self.assertIn(token, qml)

    @unittest.skipUnless(shutil.which("node"), "requires node")
    def test_colors_taps_and_room(self):
        code = bp.SERVICES_MAIN
        handlers = code[code.index("function scAirColor("):code.index("Timer { id: scAirRejected")]
        fit = re.search(r"scRoom: (\{.*?\n\t\t\t\})", bp.ON_AIR_TILE, re.S)[1]
        subprocess.run(["node"], check=True, text=True, input=handlers + """
const assert = require("node:assert/strict")
assert.equal(scAirColor(false, "live", false), "#989fa6")
assert.equal(scAirColor(true, "connecting", false), "#ffcf33")
assert.equal(scAirColor(true, "live", false), "#51e36c")
assert.equal(scAirColor(true, "error", false), "#ff5252")
assert.equal(scAirColor(true, "live", true), "#ff5252")
let scShowOnAir = true, scUiLoaded = true, scUiPending = 0, scBroadcastOn = false
let scPerfBlocksOptional = false, scBroadcastState = "off", rejected = 0
const calls = [], scCall = q => calls.push(q)
const scAirRejected = {restart(){rejected++}, stop(){}}
scToggleOnAir()
scUiPending = 1
scToggleOnAir()
scUiPending = 0
scBroadcastOn = true
scPerfBlocksOptional = true
scToggleOnAir()
scBroadcastOn = false
scToggleOnAir()
scPerfBlocksOptional = false
scBroadcastState = "unconfigured"
scToggleOnAir()
assert.equal(rejected, 2)
assert.deepEqual(calls, ["broadcast=1", "broadcast=0"])
const scAirTile = {visible:true, width:256}, scUber = {y:504}
const fits = parent => """ + fit + """
const parent = {parent:{width:1280}, y:64, spacing:24, children:[scAirTile]}
for (let n=0; n<15; ++n) {
    assert.equal(fits(parent), n < 12)
    parent.children.push({width:256, visible:true})
}
parent.children.length = 12
parent.children[1].width = 536
assert.equal(fits(parent), false)
parent.children[1].visible = false
assert.equal(fits(parent), true)
""")
