"""Read and validate Gen-2 bundles and Gen-1 root filesystems. Nothing from a bundle is executed."""
import hashlib
import io
import json
import lzma
import re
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
import az01_packer
import build_packs
from german_models import MODELS, GROUPS, group_for

VERSION = "5.4.0.5"
TAG = "v5.4.0.5-r10"
COMMON = ("fsck.hfsplus", "enginex-bootvid", "enginex-dvsd", "enginex-aacenc", "enginex-avdec")


def helpers(model):
    if model in GROUPS["AZ04"]:
        return COMMON + ("apfs-shadow",)
    if model in GROUPS["GEN2"]:
        return COMMON + ("apfs-fuse", "lklfuse")
    raise ValueError(f"{model} is not a Gen-2 bundle")


def binaries(model):
    return {"bin/" + name for name in helpers(model)} | {
        "bin/enginex-suite", "lib/libengine-ui-hook.so", "lib/libedisksd-hook.so"
    }


def check_elf(data, name, arm64=False):
    elf, machine = (2, 183) if arm64 else (1, 40)
    require(data[:6] == b"\x7fELF" + bytes([elf, 1]) and int.from_bytes(data[18:20], "little") == machine,
            f"{name}: wrong ELF architecture")


def require(ok, message):
    if not ok:
        raise ValueError(message)


def validate(image, model):
    header, payload = gate.read_image(image)
    require(header["prefix"] == model and header["version"] == VERSION, "wrong target")
    require(hashlib.sha256(payload).hexdigest() == header["sha256"], "bad payload checksum")
    files, top = gate.bundle_files(payload)
    require(top == f"{model}-{VERSION}-EngineX-OS-Data-Bundle", "wrong bundle folder")
    require(files["model"].decode().strip() == model, "wrong bundle model")
    require(files["version.txt"].decode().strip() == VERSION, "wrong bundle version")
    require(files["release-tag"].decode().strip() == TAG, "unexpected base release")
    manifest = {}
    for line in files["SHA256SUMS"].decode().splitlines():
        digest, name = line.split("  ", 1)
        require(name not in manifest, "duplicate manifest entry")
        manifest[name] = digest
    actual = {name: hashlib.sha256(data).hexdigest() for name, data in files.items() if name != "SHA256SUMS"}
    require(actual == manifest, "manifest mismatch")
    for name in binaries(model):
        check_elf(files[name], name, model in GROUPS["AZ04"])
    for name in gate.BUNDLE_SCRIPTS:
        subprocess.run(["sh", "-n"], input=files[name], check=True)
    return files


def prepare(image, work, model):
    require(hashlib.sha256(image.read_bytes()).hexdigest() == MODELS[model]["sha256"], "unexpected upstream image")
    files = validate(image, model)
    for name in helpers(model):
        (work / name).write_bytes(files["bin/" + name])
    (work / "previous.tar").write_bytes(files["ui-packs.tar"])


def check_packs(ui, packs, model):
    family = group_for(model)
    with tarfile.open(fileobj=io.BytesIO(ui)) as archive:
        members = {m.name for m in archive if m.isfile() and m.size}
    for path in ("packs/de/from-en.delta", "packs/pages.json.gz"):
        require(path in members, "missing " + path)
    if family in ("GEN2", "AZ04"):
        orientation = "800x1280" if model == "SYSTEMONE" else "1280x800"
        require(f"icons/splash/{orientation}/intro.mp4" in members, "wrong or missing intro")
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
    rows = build_packs.load_dict()
    for lang in build_packs.LANGUAGES:
        for page in build_packs.SEARCH_CANCEL_PAGES:
            data = expanded[f"packs/{lang}/{page}"].decode()
            require(data.count(build_packs.search_cancel(lang, rows)) == 1, f"search label: {lang} {page}")
    return counts


def unpack_root(image, fs):
    with fs.open("wb") as stream:
        az01_packer.inflate(image.payload(), stream)
    az01_packer.ExtFS(fs)


def dump(fs, source, target):
    subprocess.run(["debugfs", "-R", f"dump {source} {target}", str(fs)], check=True)
    require(target.is_file() and target.stat().st_size, "missing " + source)
    return target.read_bytes()


def get_module(image, work):
    require(hashlib.sha256(image.read_bytes()).hexdigest() == MODELS["SC5000"]["sha256"], "unexpected Gen-1 reference")
    fs = work / "reference.ext2"
    unpack_root(az01_packer.Image(image.read_bytes()), fs)
    ls = subprocess.check_output(["debugfs", "-R", "ls -p /usr/lib/modules", str(fs)], text=True)
    versions = re.findall(r"^/\d+/040755/\d+/\d+/([0-9][a-zA-Z0-9._+-]*)//", ls, re.M)
    require(len(versions) == 1, "expected one Gen-1 module directory")
    module = dump(fs, f"/usr/lib/modules/{versions[0]}/extra/hfsplusx.ko", work / "hfsplusx.ko")
    check_elf(module, "hfsplusx.ko")
    fs.unlink()


def gen1_files(image, work, model):
    base = work / "fw" / (model + "-5.4.0-Update.img")
    stock = az01_packer.Image(base.read_bytes())
    built = az01_packer.Image(image.read_bytes())
    require((built.compatible, built.models, built.usb_devices) ==
            (stock.compatible, stock.models, stock.usb_devices), "different stock compatibility")
    for p in stock.parts:
        if p["name"] not in ("rootfs", "splash"):
            require(stock.payload(p["name"]) == built.payload(p["name"]), "unexpected partition change")
    with tempfile.TemporaryDirectory() as tmp:
        tmp = Path(tmp)
        fs = tmp / "root.ext2"
        unpack_root(built, fs)
        for name, value in (("version.txt", VERSION), ("release-tag", TAG)):
            require(dump(fs, "/etc/enginex/" + name, tmp / name).decode().strip() == value, "wrong " + name)
        for i, path in enumerate(("/etc/enginex/libengine-ui-hook.so", "/etc/enginex/libedisksd-hook.so",
                                  "/usr/local/lib/enginex/libengine-ui-hook.so")):
            data = dump(fs, path, tmp / str(i))
            require(data == (work / Path(path).name).read_bytes(), "stale hook: " + path)
            check_elf(data, path)
        suite = lzma.decompress(dump(fs, "/usr/share/enginex/enginex-suite.xz", tmp / "suite.xz"))
        check_elf(suite, "enginex-suite")
        return dump(fs, "/usr/share/enginex/ui-packs.tar.xz", tmp / "packs.xz")


def verify(image, packs, model):
    require(image.name == MODELS[model]["image"], "unexpected image name")
    family = group_for(model)
    if family in ("GEN2", "AZ04"):
        ui = validate(image, model)["ui-packs.tar"]
    else:
        ui = gen1_files(image, packs.parent, model)
    counts = check_packs(ui, packs, model)
    print(json.dumps({"image": image.name, "model": model, "group": family, "base_release": TAG,
                      "pack_file_counts": counts, "sha256": hashlib.sha256(image.read_bytes()).hexdigest()}))


if __name__ == "__main__":
    mode, image, directory, model = sys.argv[1:]
    if mode == "module":
        get_module(Path(image), Path(directory))
    else:
        {"prepare": prepare, "verify": verify}[mode](Path(image), Path(directory), model)
