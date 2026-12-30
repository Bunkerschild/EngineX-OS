#!/usr/bin/env bash
# Run at /src inside the project's buildhost container with /output mounted.
set -euo pipefail
version=$(cat rootfs-overlay/etc/enginex/version.txt)
[[ $version == 5.4.0.6 && ${SOURCE_COMMIT:?} =~ ^[0-9a-f]{40}$ ]]
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export ENGINEX_LAB="$work/lab"
qrc="$ENGINEX_LAB/5.4.0/qrc"
mkdir -p "$(dirname "$qrc")" "$work/reports" "$work/files"
ui=tools/ui-mod
packer=tools/az01-packer
tag=v5.4.0.6
models=tools/buildhost/german_models.py
images=tools/buildhost/german_images.py
plan=$(python3 "$models" plan "${MODEL:-PRIME4PLUS}" "${GROUP:-single}")
family=${plan%% *}
read -ra targets <<< "${plan#* }"
echo "Build group $family for ${targets[*]}"
stock=SC5000-5.4.0-Update.img
get() { curl --fail --location --silent --show-error --retry 3 --max-time 600 --proto '=https' -o "$2" "$1"; }
report() {
    local name=$1
    shift
    "$@" 2>&1 | tee "$work/reports/$name.log"
}

echo 'Checking German UI, login, language selectors and Gen-2 packer'
report on-air go test -buildvcs=false -count=1 -v -run '^Test(DeckStateTracksOnlyExternalAudio|UIBroadcastSetting)$' ./pkg/broadcast ./pkg/webui
report go go test -buildvcs=false -count=1 -v -run '^Test(ConsoleIsFullyTranslated|ConsoleDeckLanguageSwitchesLive|DeckNoticesFollowTheDecksLanguage|EveryPhoneTextHasEveryLanguage|PhonePagesDefaultToEnglishAndSwitchLanguage|ConsoleLoginScriptShowsTheMessageForEachRefusal|OwnListNamesFollowTheLanguage|SignInRowFollowsTheLanguage|BootNoticePollerOnceAndWordingShared|ConsoleBroadcastCardOffersIcecastWAVAndShoutcastAAC|ConsolePerformanceModeConfirmAndPausedHints|ConsoleSongsWithoutStems_549|WebConsoleSingleProlinkSwitch|ConsoleStemsBulk_546|ConsoleSafeModeAndStorageFullNotices|GermanKeyboardJC11S|ViewLayouts)$' ./pkg/webui ./pkg/bridge ./pkg/mods
(cd "$packer" && report console python3 -m unittest -v test_german_console test_german_sandbox test_lang_switch_compare test_gen2_gate_tool.ImageTests)
(cd tools/buildhost && report bundle python3 -m unittest -v test_german_images)

# The two Gen-2 architectures share one helper set each, as in build-release.sh.
arch=arm
cross=arm-linux-gnueabihf-
reference=PRIME4PLUS
case "$family" in
    AZ04) arch=arm64; cross=""; reference=${targets[0]} ;;
    GEN2) reference=${targets[0]} ;;
esac
release_url=https://github.com/Cd1s/EngineX-OS/releases/download/$tag
ref=$(python3 "$models" file "$reference")
get "$release_url/${ref%% *}" "$work/reference.img"
python3 "$images" prepare "$work/reference.img" "$work" "$reference"
python3 "$ui/page_history.py" add "$work/history.tar.xz" "$tag" "$work/previous.tar"
CROSS="$cross" OUT="$work/libengine-ui-hook.so" sh "$ui/build.sh"
CROSS="$cross" OUT="$work/libedisksd-hook.so" sh tools/edisksd-hook/build.sh
if [[ $family == GEN2 || $family == AZ04 ]]; then
    GOOS=linux GOARCH="$arch" GOARM=7 CGO_ENABLED=0 go build -buildvcs=false -trimpath \
        -ldflags="-s -w -X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1" -o "$work/enginex-suite" ./cmd/enginex-suite
fi

# All models share the stock library UI. The Gen-1 release packer also renders a group-specific splash.
mkdir "$work/fw"
stock_image() {
    local file="$1-5.4.0-Update.img" sum
    sum=$(awk -v path="fw-5.4.0/$file" '$2 == path {print $1}' tools/buildhost/firmware.sha256)
    [[ $sum =~ ^[a-f0-9]{64}$ ]]
    if [[ ! -f "$work/fw/$file" ]]; then
        get "https://public.inmusiccdn.com/Engine/5.4.0/RELEASE/dfc200413d8b1d63/$file" "$work/fw/$file"
    fi
    printf '%s  %s\n' "$sum" "$work/fw/$file" | sha256sum -c -
}
stock_image SC5000
arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o "$work/qrc_dump.so" "$ui/qrc_dump.c" -ldl
python3 -I "$ui/extract_qrc.py" --image "$work/fw/$stock" --preload "$work/qrc_dump.so" --out "$qrc"
test -s "$qrc/Skins/Embedded/EmbeddedMain.qml"
python3 -I - "$work/fw/$stock" "$work/splash.bin" <<'PY'
import sys
from pathlib import Path
sys.path.insert(0, "tools/az01-packer")
import az01_packer
Path(sys.argv[2]).write_bytes(az01_packer.Image(Path(sys.argv[1]).read_bytes()).payload("splash"))
PY
python3 -I tools/splash/splash_tool.py render --preset enginex-logo --stock "$work/splash.bin" --version "$version" \
    --png "$work/splash.png" --portrait-png "$work/portrait.png" --version-png "$work/version.png" \
    --prologue-version-png "$work/prologue.png"
(cd "$ui" && report languages python3 -m unittest -v test_on_air_controls test_german test_pack_delta test_layout_notes)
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

if [[ $family != GEN2 && $family != AZ04 ]]; then
    # ONLY_GROUP builds every alias in its group, even when exporting just one model.
    # Hard-link stock aliases only after checking all their separately recorded SHA-256 values.
    stock_image "$family"
    members=$(python3 "$models" plan ALL "$family")
    for member in ${members#* }; do
        if [[ $member != "$family" ]]; then
            ln "$work/fw/$family-5.4.0-Update.img" "$work/fw/$member-5.4.0-Update.img"
            stock_image "$member"
        fi
    done
    ref=$(python3 "$models" file SC5000)
    get "$release_url/${ref%% *}" "$work/gen1.img"
    python3 "$images" module "$work/gen1.img" "$work" SC5000
    chmod +x "$work/apfs-fuse" "$work/enginex-bootvid"
    # ONLY_GROUP uses the hooks in rootfs-overlay. Replace both prebuilt copies in a disposable tree.
    mkdir "$work/src"
    tar --exclude=.git -cf - . | tar -xf - -C "$work/src"
    (
        cd "$work/src"
        for dir in rootfs-overlay/etc/enginex rootfs-overlay/usr/local/lib/enginex; do
            install -D -m 0755 "$work/libengine-ui-hook.so" "$dir/libengine-ui-hook.so"
        done
        install -m 0755 "$work/libedisksd-hook.so" rootfs-overlay/etc/enginex/libedisksd-hook.so
        RELEASE_TAG="$tag" ONLY_GROUP="$family" QRC="$qrc" PAGE_HISTORY="$work/history.tar.xz" \
            BOOTVID="$work/enginex-bootvid" APFS_FUSE="$work/apfs-fuse" HFSPLUSX_KO="$work/hfsplusx.ko" \
            sh "$packer/build-release.sh" "$version" "$work/fw" none "$work/fsck.hfsplus" "$work/bundle"
    )
    (cd "$work/bundle" && sha256sum -c SHA256SUMS.txt)
fi

for target in "${targets[@]}"; do
    entry=$(python3 "$models" file "$target")
    read -r image board _ <<< "$entry"
    echo "Packaging $target ($board)"
    if [[ $family == GEN2 || $family == AZ04 ]]; then
        # The packer discovers the verified sibling helpers beside the rebuilt hook.
        python3 "$packer/build-data-bundle.py" "$version" --prefix "$target" --release-tag "$tag" \
            --suite "$work/enginex-suite" --hook "$work/libengine-ui-hook.so" --fsck-hfsplus "$work/fsck.hfsplus" \
            --require-lklfuse --ui-packs "$work/packs.tar.gz" --out "$work/bundle-$target"
        input="$work/bundle-$target/$image"
    else
        input="$work/bundle/$image"
    fi
    python3 "$images" verify "$input" "$work/packs" "$target" | tee "$work/reports/image.json"
    files="$work/files/$board"
    mkdir "$files"
    cp "$input" "$files/"
    sh docs/mods/src/keyboard-german/pack.sh "$files/keyboard-german-1.0.0.tar.gz"
    printf 'Unsigned %s (%s) test build, Engine OS 5.4.0 only. No hardware boot test.\nSource: %s\nUpstream base: %s\n' \
        "$target" "$board" "$SOURCE_COMMIT" "$tag" > "$files/BUILD.txt"
    (cd "$work/reports" && python3 -m zipfile -c "$files/test-results.zip" ./*.log image.json)
    (
        cd "$files"
        sha256sum "$image" keyboard-german-1.0.0.tar.gz BUILD.txt test-results.zip > SHA256SUMS.txt
        sha256sum -c SHA256SUMS.txt
        python3 -m zipfile -c "/output/$board.zip" ./*
        python3 -m zipfile -t "/output/$board.zip"
    )
done
