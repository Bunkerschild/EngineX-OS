"""Run the real Gen-2 packer against small local fixtures, without firmware or devices."""
import contextlib
import hashlib
import io
import json
import lzma
from pathlib import Path
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import Mock, patch

import german_images as ci
from german_models import GROUPS, MODELS, board, select

MODEL = "PRIME4PLUS"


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
        for binary in ci.binaries(MODEL):
            (w / Path(binary).name).write_bytes(elf)
        with tarfile.open(w / "ui.tar", "w") as tar:
            def add(name, data):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))

            rows = ci.build_packs.load_dict()
            def pages(lang):
                text = ci.build_packs.search_cancel(lang, rows).encode()
                return {page: text for page in ci.build_packs.SEARCH_CANCEL_PAGES}

            en = {"Test.qml": b"English", **pages("en")}
            for lang in ("en", "zh-Hans", "zh-Hant", "es", "de"):
                for suffix in ("", "-ultra"):
                    folder = lang + suffix
                    raw = {"Test.qml": {"de": b"Deutsch", "en": b"English"}.get(lang, lang.encode())}
                    if not suffix:
                        raw.update(pages(lang))
                    for path, data in raw.items():
                        target = self.packs / folder / path
                        target.parent.mkdir(parents=True, exist_ok=True)
                        target.write_bytes(data)
                    packed = raw if suffix or lang == "en" else ci.pack_delta.make(en, raw)
                    for name, data in packed.items():
                        add("packs/" + folder + "/" + name, data)
            add("packs/pages.json.gz", b"fixture")
            add("icons/splash/1280x800/intro.mp4", b"fixture")
        (w / "clip").write_bytes(b"fixture")
        command = [sys.executable, ci.HERE.parent / "az01-packer/build-data-bundle.py", ci.VERSION,
                   "--prefix", MODEL, "--release-tag", ci.TAG, "--suite", w / "enginex-suite",
                   "--hook", w / "libengine-ui-hook.so", "--fsck-hfsplus", w / "fsck.hfsplus",
                   "--require-lklfuse", "--ui-packs", w / "ui.tar", "--boot-clip", w / "clip", "--out", w / "out"]
        self.image = Path(json.loads(subprocess.check_output(command))["image"])

    def test_packed_files_and_import(self):
        with contextlib.redirect_stdout(io.StringIO()):
            ci.verify(self.image, self.packs, MODEL)
        imported = self.work / "imported"
        imported.mkdir()
        with self.assertRaisesRegex(ValueError, "unexpected upstream"):
            ci.prepare(self.image, imported, MODEL)
        with patch.dict(MODELS[MODEL], sha256=hashlib.sha256(self.image.read_bytes()).hexdigest()):
            ci.prepare(self.image, imported, MODEL)
        self.assertEqual({f.name for f in imported.iterdir()}, set(ci.helpers(MODEL)) | {"previous.tar"})

    def test_damaged_and_wrong_model(self):
        payload = self.image.read_bytes()
        self.image.write_bytes(payload[:-1])
        with self.assertRaisesRegex(ValueError, "bad payload"):
            ci.validate(self.image, MODEL)
        self.image.write_bytes(payload.replace(b"PRIME4PLUS", b"OTHERBOARD", 1))
        with self.assertRaisesRegex(ValueError, "wrong target"):
            ci.validate(self.image, MODEL)

    def test_missing_german_ultra(self):
        (self.packs / "de-ultra/Test.qml").unlink()
        with self.assertRaisesRegex(ValueError, "de-ultra"):
            ci.verify(self.image, self.packs, MODEL)


    def test_bundle_rejects_other_model(self):
        with self.assertRaisesRegex(ValueError, "wrong target"):
            ci.validate(self.image, "MIXSTREAMPROGO")


class TestTargets(unittest.TestCase):
    def test_groups_and_individual_downloads(self):
        all_models = []
        for family in GROUPS:
            group, members = select("ALL", family)
            for model in members:
                self.assertEqual(select(model, "single"), (group, (model,)))
                all_models.append(model)
                self.assertTrue(MODELS[model]["image"].startswith(model + "-" + ci.VERSION + "-"))
                self.assertRegex(MODELS[model]["sha256"], r"^[a-f0-9]{64}$")
        self.assertCountEqual(all_models, MODELS)
        self.assertEqual(len(set(map(board, all_models))), 16)
        self.assertEqual(board("MIXSTREAMPROGO"), "NH10")
        self.assertEqual(board("PRIME4PLUS"), "JC11S")
        for model, group in [("ALL", "single"), ("PRIME4PLUS", "AZ04"), ("unknown", "single")]:
            with self.assertRaises(ValueError):
                select(model, group)

    def test_gen1_root_is_inflated_before_inspection(self):
        image = Mock()
        data = b"fixture" * 2048
        image.payload.return_value = lzma.compress(data)
        with tempfile.TemporaryDirectory() as tmp, patch.object(ci.az01_packer, "ExtFS") as check:
            fs = Path(tmp) / "root.ext2"
            ci.unpack_root(image, fs)
            self.assertEqual(fs.read_bytes(), data)
            check.assert_called_once_with(fs)
            image.payload.return_value += b"extra"
            with self.assertRaises(ci.az01_packer.SafetyError):
                ci.unpack_root(image, fs)

    def test_architecture(self):
        for arm64, machine in [(True, 183), (False, 40)]:
            data = b"\x7fELF" + bytes([2 if arm64 else 1, 1]) + bytes(12) + bytes([machine, 0])
            ci.check_elf(data, "test", arm64)
            with self.assertRaisesRegex(ValueError, "wrong ELF"):
                ci.check_elf(data, "test", not arm64)


if __name__ == "__main__":
    unittest.main()
