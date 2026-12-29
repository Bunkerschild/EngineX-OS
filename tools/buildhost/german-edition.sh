#!/usr/bin/env bash
# JC11S only. Run at /src inside the project's buildhost container with /output mounted.
set -euo pipefail
version=$(cat rootfs-overlay/etc/enginex/version.txt)
[[ $version == 5.4.0.5 && ${SOURCE_COMMIT:?} =~ ^[0-9a-f]{40}$ ]]
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export ENGINEX_LAB="$work/lab"
qrc="$ENGINEX_LAB/5.4.0/qrc"
mkdir -p "$(dirname "$qrc")" "$work/reports" "$work/files"
ui=tools/ui-mod
packer=tools/az01-packer
tag=v5.4.0.5-r10
image="PRIME4PLUS-$version-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img"
stock=SC5000-5.4.0-Update.img
get() { curl --fail --location --silent --show-error --retry 3 --max-time 600 --proto '=https' -o "$2" "$1"; }
report() {
    local name=$1
    shift
    "$@" 2>&1 | tee "$work/reports/$name.log"
}

echo 'Checking German UI, login, language selectors and Gen-2 packer'
report go go test -buildvcs=false -count=1 -v -run '^Test(ConsoleIsFullyTranslated|ConsoleDeckLanguageSwitchesLive|DeckNoticesFollowTheDecksLanguage|EveryPhoneTextHasEveryLanguage|PhonePagesDefaultToEnglishAndSwitchLanguage|ConsoleLoginScriptShowsTheMessageForEachRefusal|OwnListNamesFollowTheLanguage|SignInRowFollowsTheLanguage|BootNoticePollerOnceAndWordingShared|ConsoleBroadcastCardOffersIcecastWAVAndShoutcastAAC|ConsolePerformanceModeConfirmAndPausedHints|ConsoleSongsWithoutStems_549|WebConsoleSingleProlinkSwitch|ConsoleStemsBulk_546|ConsoleSafeModeAndStorageFullNotices|GermanKeyboardJC11S|ViewLayouts)$' ./pkg/webui ./pkg/bridge ./pkg/mods
(cd "$packer" && report console python3 -m unittest -v test_german_console test_german_sandbox test_lang_switch_compare test_gen2_gate_tool.ImageTests)
(cd tools/buildhost && report bundle python3 -m unittest -v test_jc11s)

echo "Building ARMv7 suite and hooks for $SOURCE_COMMIT"
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -buildvcs=false -trimpath \
    -ldflags="-s -w -X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1" -o "$work/enginex-suite" ./cmd/enginex-suite
OUT="$work/libengine-ui-hook.so" sh "$ui/build.sh"
OUT="$work/libedisksd-hook.so" sh tools/edisksd-hook/build.sh

echo "Verifying the JC11S reference image and importing the unchanged helpers"
get "https://github.com/Cd1s/EngineX-OS/releases/download/$tag/$image" "$work/reference.img"
python3 tools/buildhost/jc11s.py prepare "$work/reference.img" "$work"
python3 "$ui/page_history.py" add "$work/history.tar.xz" "$tag" "$work/previous.tar"

# Same QML and splash source as build-release.sh for all Gen-2 targets.
get "https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63/$stock" "$work/$stock"
sum=$(awk -v path="fw-5.4.0/$stock" '$2 == path {print $1}' tools/buildhost/firmware.sha256)
[[ $sum =~ ^[a-f0-9]{64}$ ]]
printf '%s  %s\n' "$sum" "$work/$stock" | sha256sum -c -
arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$work/qrc_dump.so" "$ui/qrc_dump.c" -ldl
python3 -I "$ui/extract_qrc.py" --image "$work/$stock" --preload "$work/qrc_dump.so" --out "$qrc"
test -s "$qrc/Skins/Embedded/EmbeddedMain.qml"
python3 -I - "$work/$stock" "$work/splash.bin" <<'PY'
import sys
from pathlib import Path
sys.path.insert(0, "tools/az01-packer")
import az01_packer
Path(sys.argv[2]).write_bytes(az01_packer.Image(Path(sys.argv[1]).read_bytes()).payload("splash"))
PY
python3 -I tools/splash/splash_tool.py render --preset enginex-logo --stock "$work/splash.bin" --version "$version" \
    --png "$work/splash.png" --portrait-png "$work/portrait.png" --version-png "$work/version.png" \
    --prologue-version-png "$work/prologue.png"
(cd "$ui" && report languages python3 -m unittest -v test_german test_pack_delta test_layout_notes)
(cd "$packer" && PYTHONPATH=../ui-mod report live-ui python3 -m unittest -v \
    test_ui_mod.UiModSourceTest.test_i18n_translations_keep_english_lookups \
    test_ui_mod.EngineXChoiceRowsTest.test_language_is_a_row_of_buttons_and_copy_logins_keeps_its_label \
    test_ui_mod.UiModSourceTest.test_sd_high_speed_switch_rk3288_only_and_five_languages \
    test_ui_mod.UiModSourceTest.test_remote_access_toggle_and_about_console_qr_five_languages \
    test_ui_mod.LanguagePackSelectionTest test_ui_mod.LanguageRowSwitchesEveryTextTest \
    test_remote_hint_ui.RemoteHintSourceTest.test_transition_hint_rows)
python3 "$ui/build_packs.py" --release --qrc "$qrc" --out "$work/packs" --history "$work/history.tar.xz" \
    --splash "$work/splash.png" --splash-portrait "$work/portrait.png" --splash-version "$work/version.png" \
    --splash-prologue-version "$work/prologue.png"
python3 "$ui/page_history.py" check "$work/packs/pages.json.gz" "$work/packs/en" "$work/previous.tar"

# build-data-bundle also discovers the sibling helpers. verify checks the entire list.
python3 "$packer/build-data-bundle.py" "$version" --prefix PRIME4PLUS --release-tag "$tag" \
    --suite "$work/enginex-suite" --hook "$work/libengine-ui-hook.so" --fsck-hfsplus "$work/fsck.hfsplus" \
    --require-lklfuse --ui-packs "$work/packs.tar.gz" --out "$work/bundle"
python3 tools/buildhost/jc11s.py verify "$work/bundle/$image" "$work/packs" | tee "$work/reports/image.json"
cp "$work/bundle/$image" docs/mods/local/keyboard-german-1.0.0.tar.gz "$work/files/"
printf 'Unsigned JC11S test build, Engine OS 5.4.0 only. No hardware boot test.\nSource: %s\nUpstream base: %s\n' \
    "$SOURCE_COMMIT" "$tag" > "$work/files/BUILD.txt"
(cd "$work/reports" && python3 -m zipfile -c "$work/files/test-results.zip" ./*.log image.json)
cd "$work/files"
sha256sum "$image" keyboard-german-1.0.0.tar.gz BUILD.txt test-results.zip > SHA256SUMS.txt
sha256sum -c SHA256SUMS.txt
python3 -m zipfile -c /output/JC11S.zip ./*
