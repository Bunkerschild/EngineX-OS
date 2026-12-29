"""Run the real Gen-2 packer against small local fixtures, without firmware or devices."""
import contextlib
import hashlib
import io
import json
from pathlib import Path
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import jc11s as ci


class TestGermanImage(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = w = Path(tmp.name)
        self.packs = w / "packs"
        elf = bytearray(84)
        elf[:6] = b"\x7fELF\x01\x01"
        struct.pack_into("<H", elf, 18, 40)
        struct.pack_into("<I", elf, 28, 52)
        struct.pack_into("<HH", elf, 42, 32, 1)
        for binary in ci.BINARIES:
            (w / Path(binary).name).write_bytes(elf)
        with tarfile.open(w / "ui.tar", "w") as tar:
            def add(name, data):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))

            en = {"Test.qml": b"English"}
            for lang in ("en", "zh-Hans", "zh-Hant", "es", "de"):
                for suffix in ("", "-ultra"):
                    folder = lang + suffix
                    raw = {"Test.qml": {"de": b"Deutsch", "en": b"English"}.get(lang, lang.encode())}
                    (self.packs / folder).mkdir(parents=True)
                    (self.packs / folder / "Test.qml").write_bytes(raw["Test.qml"])
                    packed = raw if suffix or lang == "en" else ci.pack_delta.make(en, raw)
                    for name, data in packed.items():
                        add("packs/" + folder + "/" + name, data)
            add("packs/pages.json.gz", b"fixture")
            add("icons/splash/1280x800/intro.mp4", b"fixture")
        (w / "clip").write_bytes(b"fixture")
        command = [sys.executable, ci.HERE.parent / "az01-packer/build-data-bundle.py", ci.VERSION,
                   "--prefix", ci.MODEL, "--release-tag", ci.TAG, "--suite", w / "enginex-suite",
                   "--hook", w / "libengine-ui-hook.so", "--fsck-hfsplus", w / "fsck.hfsplus",
                   "--require-lklfuse", "--ui-packs", w / "ui.tar", "--boot-clip", w / "clip", "--out", w / "out"]
        self.image = Path(json.loads(subprocess.check_output(command))["image"])

    def test_packed_files_and_import(self):
        with contextlib.redirect_stdout(io.StringIO()):
            ci.verify(self.image, self.packs)
        imported = self.work / "imported"
        imported.mkdir()
        with self.assertRaisesRegex(ValueError, "unexpected upstream"):
            ci.prepare(self.image, imported)
        with patch.object(ci, "BASE_SHA256", hashlib.sha256(self.image.read_bytes()).hexdigest()):
            ci.prepare(self.image, imported)
        self.assertEqual({f.name for f in imported.iterdir()}, set(ci.HELPERS) | {"previous.tar"})

    def test_damaged_and_wrong_model(self):
        payload = self.image.read_bytes()
        self.image.write_bytes(payload[:-1])
        with self.assertRaisesRegex(ValueError, "bad payload"):
            ci.validate(self.image)
        self.image.write_bytes(payload.replace(b"PRIME4PLUS", b"OTHERBOARD", 1))
        with self.assertRaisesRegex(ValueError, "wrong target"):
            ci.validate(self.image)

    def test_missing_german_ultra(self):
        (self.packs / "de-ultra/Test.qml").unlink()
        with self.assertRaisesRegex(ValueError, "de-ultra"):
            ci.verify(self.image, self.packs)


if __name__ == "__main__":
    unittest.main()
