# Extra boots of the two release gates, inside their private namespaces only.
# leave starts the installed version once more after boot2's updater tests so
# that the card, settings and playback do not interfere with the power-cut test.
wayback_phase() {
    [ "${GATE_BACK:-0}" = 1 ] && [[ $name = leave || $name = back || $name = forward ]]
}

wayback_data() {
    python3 -I "$REPO/tools/az01-packer/gate_wayback.py" "$W" "$@"
}

wayback_round_trip() {
    local data=$1 step cc=arm-linux-gnueabihf-gcc arch=arm
    if [ "${AZ04:-0}" = 1 ]; then cc=gcc; arch=arm64; fi
    "$cc" -O2 -Wall -Wextra -Werror -shared -fPIC -o "$W/bin/card.so" \
        "$REPO/tools/shadow-twin/alsa_null_fixture.c" -ldl -lpthread
    (cd "$REPO" && GOOS=linux GOARCH=$arch GOARM=7 CGO_ENABLED=0 go build -trimpath -o "$W/bin/parts" tools/az01-packer/stem-fx-parts.go)
    cp -a "$W/usb" "$W/stick"
    # Use the branch's own cue/loop encoder and verified snapshot writer.
    (cd "$REPO" && go run tools/az01-packer/gate-card.go "$W/drive" "$W") > "$W/card.log" 2>&1
    wayback_data prepare "$data"
    mkdir "$W/drives"
    ln -s "$W/drive" "$W/drives/SET"
    for step in leave back forward; do
        if [ "$step" != leave ]; then
            printf 'previous image\n' > "$data/enginex/ui/qml-cache/wayback.qmlc"
        fi
        unshare -m -p -f --kill-child "$SELF" --phase "$step" || { fail "$step phase aborted"; return; }
        wayback_data "$step" "$data" || fail "$step: data check aborted"
    done
}

wayback_install() {
    local img=$NEW_IMG p="$R/tmp/wayback" top
    [ "$name" != back ] || img=$OLD_IMG
    mkdir "$p" || return 1
    tail -c +129 "$img" | tar -xzf - -C "$p" || return 1
    top=$(ls "$p")
    if in_root /bin/sh "/tmp/wayback/$top/install.sh" > "$W/$name-install.log" 2>&1; then
        pass "$name: $(basename "$img") install.sh accepted"
    else
        fail "$name: install.sh refused or failed: $(tail -5 "$W/$name-install.log")"
        return 1
    fi
}

wayback_setup() {
    local bin=$1 card=$PRODUCT outs=8 ins=2
    case $PRODUCT in
        JP07|JP08|JP13|JP14) card=JP07; outs=4 ;;
        JC11|JC11S) card='PRIME 4 Audio' ;;
        JP24|RMZ2) ins=8 ;;
        NH08|NH08S) card=NH08; outs=4 ;;
        JP11S) card=JP11 ;;
    esac
    # The probe chooses Turn Off. Treat every shutdown command like reboot.
    local path target
    for path in /sbin/poweroff /sbin/halt /sbin/shutdown; do
        target=$(chroot "$R" /bin/readlink -f "$path") || continue
        if [ -f "$R$target" ] && ! mountpoint -q "$R$target"; then
            mount --bind "$R/run/gate/record" "$R$target"
        fi
    done
    cp "$W/bin/card.so" "$R/run/gate/card.so"
    engine_preload=/run/gate/card.so:$engine_preload
    engine_env+=(SBX_CARD="$card" SBX_OUT="$outs" SBX_IN="$ins" SBX_PCM=/tmp/wayback.raw SBX_HEADLESS_VSYNC=1)
    mkdir -p "$R/media/GATE"
    if [ "$name" = leave ]; then
        # Engine writes the real Stems file. Only its four-part processor is a fixture.
        cp "$W/bin/parts" "$R/run/gate/parts"
        printf '#!/bin/sh\nexec /run/gate/parts stems-processor "$@"\n' > "$R/run/gate/processor"
        chmod 755 "$R/run/gate/processor"
        mount --bind "$R/run/gate/processor" "$R$bin/stems-processor"
    fi
    mount --bind "$W/stick" "$R/media/GATE"
    # Announce the existing library on the sandbox bus so Engine must open it.
    umount "$R/media/az01-internal"
    /usr/bin/python3 -I "$REPO/tools/az01-packer/edisksd_fixture.py" "$R" "$W/drives" 8097 SET > "$W/$name-card.log" 2>&1 &
    check "$name: drive service on private bus" wait_for 10 grep -q ready "$W/$name-card.log"
    mkdir -p "$ui/packs/$LANG_PACK/Skins/Common/Items"
    sed -e "s/@PHASE@/$name/g" -e "s/@TRACK@/$(cat "$W/stream-id")/g" \
        "$REPO/tools/az01-packer/gate-wayback.qml" > "$ui/packs/$LANG_PACK/Skins/Common/Items/QmlWarnings.qml"
}

wayback_observe() {
    local guard=$1 log=$W/$name-engine.log
    check "$name: probe completed" wait_for "$ENGINE_START" grep -aq 'WAY done|' "$log"
    check "$name: guard acknowledged this boot without safe mode" bash -c \
        'test -s "$1/boot-ready" && cmp -s "$1/boot-ready" "$1/boot-token" && test ! -e "$1/safe-mode"' sh "$ui"
    check "$name: real Engine service alive" kill -0 "${pid[engine]}"
    if [ "$name" != leave ]; then
        check "$name: previous bytecode purged" test ! -e "$ui/qml-cache/wayback.qmlc"
        check "$name: fresh bytecode present" bash -c 'find "$1" -name "*.qmlc" -print -quit | grep -q .' sh "$ui/qml-cache"
    fi
    curl -fsS http://127.0.0.1:8080/v1/enginex/ui > "$W/$name-ui.json"
    check "$name: Engine exited for Turn Off" wait_for 60 grep -aqF 'quit reason Poweroff' "$log"
    wayback_data audio "$R/tmp/wayback.raw" "$name" || fail "$name: recording missing"
    in_root SERVICE_RESULT=success "$guard" stop >> "$W/$name-boot.log" 2>&1 || :
    check "$name: clean stop clears running-sentinel" test ! -e "$ui/running-sentinel"
}
