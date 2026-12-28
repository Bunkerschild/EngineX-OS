#!/usr/bin/env python3
"""Buttons of a player in the linked (4-deck) layout.

"Shift + Eject" ejects the active layer's track. The official module asks the unnamed deck group which deck that is; with Show Linked Player on,
Engine has no such group on a player (#49), and the press unloaded nothing: Engine was asked for /Engine/Deck/TryUnload. The pack's module
asks the player's own deck group. tools/az01-packer/restart-keys-probe.qml and tools/shadow-twin/check_restart_keys.py press it in the real
Engine. All of it fails on the code before.
"""

from __future__ import annotations

import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_restart_keys", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy  # noqa: E402

QRC = Path(os.environ.get("ENGINEX_QRC", str(Path(legacy.LAB) / "5.4.0/qrc")))
MEDIA = "ControlSurfaceModules/ControlSurfaceModules/Media.qml"


def eject_path(page: str, world: str) -> str:
    """What "Eject Active Layer Track" asks Engine for, by the page's own lines, run by node in a given world."""
    body = re.search(r"^    readonly property string activeLayerIndex: (.*?)(?=^\s*$|^    (?:readonly )?property )", page, re.S | re.M)
    target = re.search(r'"Eject Active Layer Track": (`[^`]*`)', page)
    assert body and target, "the module no longer has these lines"
    script = world + "\nconst activeLayerIndex = (%s)\nconsole.log(JSON.stringify(%s))" % (body.group(1).strip(), target.group(1))
    r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


# The unnamed group of a stock player has a deck; in the linked layout there is none. The player's own group, deckConfig, always has one.
STOCK = 'const pActiveLayer = {translator: {string: "2"}}; const deckConfig = {activeDeckIndex: "2"};'
LINKED = 'const pActiveLayer = {translator: null}; const deckConfig = {activeDeckIndex: "4"};'  # role 2+4, layer B
ALL_IN_ONE = 'const pActiveLayer = {translator: {string: "1"}};'  # its deck groups are inside a Repeater: no deckConfig here


@unittest.skipUnless((QRC / MEDIA).is_file() and shutil.which("node"), "requires the official 5.4.0 QML (build host) and node")
class EjectActiveLayerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import packs_once
        cls._tmp = tempfile.mkdtemp(prefix="restart-keys-")
        out = Path(cls._tmp) / "packs"
        packs_once.run([sys.executable, str(ROOT / "tools/ui-mod/build_packs.py"), "--qrc", str(QRC), "--out", str(out)], check=True, stdout=subprocess.DEVNULL)
        built = out / "en" / MEDIA
        cls.page = (built if built.is_file() else QRC / MEDIA).read_text(encoding="utf-8")  # a module the pack leaves alone runs as official

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls._tmp, ignore_errors=True)

    def test_a_linked_player_ejects_the_track_of_its_own_deck(self):
        self.assertEqual(eject_path(self.page, LINKED), "/Engine/Deck4/TryUnload")

    def test_a_player_without_the_linked_layout_is_as_before(self):
        self.assertEqual(eject_path(self.page, STOCK), "/Engine/Deck2/TryUnload")

    def test_an_all_in_one_is_as_before(self):
        self.assertEqual(eject_path(self.page, ALL_IN_ONE), "/Engine/Deck1/TryUnload")

    def test_the_official_module_still_asks_the_unnamed_group(self):  # when this fails, look again: ours may have to change or can go
        official = (QRC / MEDIA).read_text(encoding="utf-8")
        self.assertEqual(eject_path(official, LINKED), "/Engine/Deck/TryUnload")


class ButtonFileTest(unittest.TestCase):
    def test_the_start_script_names_the_group_that_the_module_reads(self):
        # deckConfig's deck is right in the linked layout only because the player's copy of its button file names that group Left or Right.
        guard = (ROOT / "rootfs-overlay/etc/enginex/engine-ui-guard").read_text(encoding="utf-8")
        self.assertIn('print "        name: Config.device.isPlayer ? \\"\\" : " group', guard)


if __name__ == "__main__":
    unittest.main()
