# Deutsch auf dem PRIME 4+ testen und ein lokales Image bauen

Dieser Branch zielt auf EngineX OS 5.4.0.5 mit der Herstellerbasis Engine OS 5.4.0.
Das PRIME 4+ ist **PRIME4PLUS / JC11S**, Generation 2, ARMv7 (armhf).
Das normale PRIME 4 (JC11) und das PRIME 4 G2 (JP24) verwenden andere Images.
Die folgenden Schritte sind für ein isoliertes Testsystem gedacht. Die Kompatibilität mit Engine OS 6 ist ungeprüft.

Für den manuellen Build auf GitHub gibt es die [Anleitung zu GitHub Actions](../tools/buildhost/GERMAN.md).

## Hardwaretest vom 29.12.2026

Ein lokaler Build aus einer Debian-13-VM mit Docker lief auf einem PRIME 4+ mit Engine OS 5.4.0.
Beim Gerätetest bestanden Start, Persistenz, UI, WebUI, Tastaturwechsel, Zeichensatz, alle Leistungsmodi und Audiobetrieb.
In der Suche war „Abbrechen“ als „Abbrech“ zu sehen. Die neue Kurzform „Abbr.“ ist beim nächsten Gerätetest zu prüfen, auch nach einem Sprachwechsel.
Der genaue Commit des getesteten Builds ist unbekannt. Die Ergebnisse beziehen sich auf dieses Gerät.

## 1. Testumgebung

Im Wurzelverzeichnis eines frischen Checkouts von `feature/german-localization` arbeiten.
Für die vollständigen Tests eignet sich ein Linux-ARM64-Rechner, der 32-Bit-ARM-Programme nativ ausführt (AArch32 EL0).
Die [Build-Umgebung](../tools/buildhost/README.md) nutzt Debian trixie, Go, ARM-Crosscompiler, Python, Node und QEMU.
Der Docker-Wrapper läuft privilegiert und bindet den Checkout schreibbar ein. Dafür eine separate Maschine oder VM verwenden.
Auf x86-64 müssen ARM64 und ARMv7 emuliert werden. Dabei sind unter anderem Dateisystemtests und Zeitmessungen eingeschränkt.
Das Firmware-Labor belegt laut Projekt etwa 14 GB. Für Images, Compiler, temporäre Dateien und Caches zusätzlichen Platz einplanen.

```bash
sh tools/buildhost/run.sh 'bash tools/buildhost/fetch-lab.sh'
sh tools/buildhost/run.sh 'go test ./pkg/webui ./pkg/bridge'
sh tools/buildhost/run.sh 'cd tools/ui-mod && python3 -m unittest test_german test_pack_delta'
sh tools/buildhost/run.sh 'cd tools/az01-packer && python3 -m unittest test_german_console test_german_sandbox test_lang_switch_compare'
```

Der erste Aufruf lädt Originalimages, prüft die SHA-256-Werte und extrahiert die QML-Ressourcen.
Im Container liegt das Labor unter `/work/lab` im Docker-Volume `enginex-buildhost-work`.
Der Prüfschritt in `tests/test_rootfs_overlay.sh` vergleicht auch die eingecheckten ARM-Bibliotheken mit einem Neubau.
Die beiden vorgebauten Kopien von `libengine-ui-hook.so` entsprechen noch dem Upstream-Stand.
Für die folgenden JC11S-Tests und den vollständigen Build wird der Hook aus dem Quellcode neu gebaut.

## 2. Oberfläche ohne Gerät prüfen

Für den ersten Durchlauf braucht man kein selbst gebautes Update. Die Sandbox startet die originale Engine aus dem Labor
mit simulierten Eingaben. Sie läuft als root mit eigenen Linux-Namespaces und braucht Zugriff auf Loop-Geräte.
Auf dem ARM-Testhost mit vorbereitetem Labor im Container ausführen.

```bash
sh tools/buildhost/run.sh 'bash tools/az01-packer/ui-monkey.sh /work/jc11s-$(date +%s) JC11S enginex-text enginex-lang'
```

Der erste Test sucht nach abgeschnittenen, überlappenden und unübersetzten Texten. Der zweite wechselt die Sprache 40-mal.
Für Bildschirmaufnahmen benötigt [doc-shots.sh](../tools/az01-packer/doc-shots.sh) zusätzlich ein funktionierendes DRM/KMS-Gerät
wie `/dev/dri/card0`. Bei einem anderen Gerät im Container `DOC_SHOT_DRM_CARD` passend setzen.

```bash
sh tools/buildhost/run.sh '
  set -eu
  export DOC_SHOT_BOARD=JC11S DOC_SHOT_RAW_DIR=/work/jc11s-shots-$(date +%s)
  mkdir "$DOC_SHOT_RAW_DIR"
  export DOC_SHOT_SUITE="$DOC_SHOT_RAW_DIR/enginex-suite"
  GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$DOC_SHOT_SUITE" ./cmd/enginex-suite
  img="$ENGINEX_LAB/fw-5.4.0-gen2/PRIME4PLUS-5.4.0-Update.img"
  DOC_SHOT_LANG_SWITCH=en:de bash tools/az01-packer/doc-shots.sh "$img"
  DOC_SHOT_LANG_SWITCH=de:en bash tools/az01-packer/doc-shots.sh "$img"
  DOC_SHOT_OVERLAP=1 DOC_SHOT_PACKS=de bash tools/az01-packer/doc-shots.sh "$img"
  DOC_SHOT_KEYBOARD=1 bash tools/az01-packer/doc-shots.sh "$img"
'
```

Der Sprachtest vergleicht die sichtbaren Texte nach dem Umschalten mit denen eines Neustarts in der Zielsprache.
Beim [QWERTZ-Mod](mods/src/keyboard-german/README.md) die Aufnahme von `de_DE` auf Z/Y, Umlaute und ß prüfen.
Das Rendering allein prüft keine Tasteneingabe. Audio, Touch, Jogwheels und Latenz am echten Gerät separat prüfen.

## 3. Privates Testimage

Der [Build](../tools/az01-packer/build-release.sh) erzeugt alle 16 Images. `ONLY_GROUP=PRIME4` würde nur die Gruppe der ersten
Generation bauen und das PRIME 4+ auslassen. Für ein einzelnes Gen-2-Image gibt es
[build-data-bundle.py](../tools/az01-packer/build-data-bundle.py) mit `--prefix PRIME4PLUS`, das die kompilierten Komponenten bereits voraussetzt.

Der öffentliche Modus mit `none` verlangt zusätzlich `/work/lab/page-history.tar.xz`. Das Archiv fehlt im öffentlichen
Repository und wird durch `fetch-lab.sh` nicht erzeugt. [page_history.py](../tools/ui-mod/page_history.py) kann es aus
den englischen UI-Paketen früherer Releases aufbauen. Ohne Archiv können ältere Mods neuere Bildschirmänderungen überdecken.

Für den privaten Modus im Docker-Volume unter `/work/lab/build.pub` genau einen eigenen **öffentlichen** SSH-Schlüssel
hinterlegen. Der Packer übernimmt ihn in die mitgebauten Gen-1-Images. Diese Images privat halten.
Der Schritt ist unabhängig von der Signatur öffentlicher Releases. Keine privaten Schlüssel in den Container kopieren.
Beispiel mit dem Standardvolume und dem bereits gebauten Container-Image. Der Import bricht ab, falls die Zieldatei existiert.

```bash
docker run --rm -i -v enginex-buildhost-work:/work enginex-buildhost \
  sh -ec 'set -C && cat > /work/lab/build.pub' < "$HOME/.ssh/id_ed25519.pub"
```

Danach den Build starten.

```bash
sh tools/buildhost/run.sh '
  set -eu
  test -s "$ENGINEX_LAB/build.pub"
  version=$(cat rootfs-overlay/etc/enginex/version.txt)
  out=/work/prime4plus-de-$(date +%s)
  unset ONLY_GROUP
  sh tools/az01-packer/build-release.sh "$version" "$ENGINEX_LAB/fw-5.4.0" \
      "$ENGINEX_LAB/build.pub" "$ENGINEX_LAB/sbin/fsck.hfsplus" "$out"
  cd "$out"
  sha256sum -c SHA256SUMS.txt
  ls -l PRIME4PLUS-*-JC11S-Update.img
'
```

Das Gen-2-Image enthält ein EngineX-Paket für `/data`. Das offizielle Root-Dateisystem bleibt erhalten.
Für einen Boot-Test im isolierten ARM-Labor verwendet [gen2-start-sandbox.sh](../tools/az01-packer/gen2-start-sandbox.sh)
das eigene Update mit `prepare JC11S` und anschließend `boot`. Das [Gen-2-Release-Gate](../tools/az01-packer/release-gate-gen2.sh)
benötigt zusätzlich ein vorheriges EngineX-Image desselben Modells und eine passende Versions- und Tagfolge.
Für den ersten Updatevergleich eine Sprache nutzen, die beide Builds unterstützen.
Ein lokal gebautes Paket ist keine signierte Veröffentlichung. Diese Anleitung endet vor der Installation auf Hardware.
