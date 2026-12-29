"""Read and validate JC11S data bundles. Nothing from a bundle is executed."""
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "az01-packer"))
sys.path.insert(0, str(HERE.parent / "ui-mod"))
import gen2_gate_tool as gate
import pack_delta

MODEL = "PRIME4PLUS"
VERSION = "5.4.0.5"
TAG = "v5.4.0.5-r10"
BASE_SHA256 = "116eec7e158954ead0051345631fe8aefff6e09b7c38d6ff5ce2add7f980ecc8"
HELPERS = ("apfs-fuse", "lklfuse", "fsck.hfsplus", "enginex-bootvid", "enginex-dvsd",
           "enginex-aacenc", "enginex-avdec")
BINARIES = {"bin/" + name for name in HELPERS} | {
    "bin/enginex-suite", "lib/libengine-ui-hook.so", "lib/libedisksd-hook.so"
}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def validate(image):
    header, payload = gate.read_image(image)
    require(header["prefix"] == MODEL and header["version"] == VERSION, "wrong target")
    require(hashlib.sha256(payload).hexdigest() == header["sha256"], "bad payload checksum")
    files, top = gate.bundle_files(payload)
    require(top == f"{MODEL}-{VERSION}-EngineX-OS-Data-Bundle", "wrong bundle folder")
    require(files["model"].decode().strip() == MODEL, "wrong bundle model")
    require(files["version.txt"].decode().strip() == VERSION, "wrong bundle version")
    require(files["release-tag"].decode().strip() == TAG, "unexpected base release")
    manifest = {}
    for line in files["SHA256SUMS"].decode().splitlines():
        digest, name = line.split("  ", 1)
        require(name not in manifest, "duplicate manifest entry")
        manifest[name] = digest
    actual = {name: hashlib.sha256(data).hexdigest() for name, data in files.items() if name != "SHA256SUMS"}
    require(actual == manifest, "manifest mismatch")
    for name in BINARIES:
        data = files[name]
        require(data[:6] == b"\x7fELF\x01\x01" and data[18:20] == b"\x28\x00", f"{name}: expected ELF32 ARM")
    for name in gate.BUNDLE_SCRIPTS:
        subprocess.run(["sh", "-n"], input=files[name], check=True)
    return files


def prepare(image, work):
    require(hashlib.sha256(image.read_bytes()).hexdigest() == BASE_SHA256, "unexpected upstream image")
    files = validate(image)
    # Copy only fixed filenames. Never unpack arbitrary paths or run downloaded helpers.
    for name in HELPERS:
        (work / name).write_bytes(files["bin/" + name])
    (work / "previous.tar").write_bytes(files["ui-packs.tar"])


def verify(image, packs):
    files = validate(image)
    ui = files["ui-packs.tar"]
    with tarfile.open(fileobj=io.BytesIO(ui)) as archive:
        members = {m.name for m in archive if m.isfile() and m.size}
    for path in ("packs/de/from-en.delta", "packs/pages.json.gz", "icons/splash/1280x800/intro.mp4"):
        require(path in members, "missing " + path)
    with tempfile.TemporaryDirectory() as tmp:
        archive_path = Path(tmp) / "ui-packs.tar"
        archive_path.write_bytes(ui)
        expanded = pack_delta.read_archive(archive_path)
    counts = {}
    for language in ("en", "zh-Hans", "zh-Hant", "es", "de"):
        for suffix in ("", "-ultra"):
            folder = language + suffix
            prefix = "packs/" + folder + "/"
            got = {p[len(prefix):]: data for p, data in expanded.items() if p.startswith(prefix)}
            require(got and got == pack_delta.tree(packs / folder), "different or empty pack " + folder)
            counts[folder] = len(got)
    require(any(b"Deutsch" in b for p, b in expanded.items() if p.startswith("packs/de/") and p.endswith(".qml")),
            "German language selector missing")
    print(json.dumps({"image": image.name, "model": MODEL, "base_release": TAG,
                      "pack_file_counts": counts, "verified_arm_binaries": sorted(BINARIES)}, indent=2))


if __name__ == "__main__":
    mode, image, directory = sys.argv[1:]
    {"prepare": prepare, "verify": verify}[mode](Path(image), Path(directory))
