# EngineX German Edition für 16 Modelle

Basis ist Engine OS 5.4.0 mit EngineX OS 5.4.0.5-r10. Die Sprache und die optionale QWERTZ-Tastatur sind unabhängig voneinander wählbar.
Die Suchschaltfläche zeigt auf Deutsch „Abbr.“. In anderen Dialogen bleibt „Abbrechen“ erhalten.

## Modell auswählen

| Gerät | Auswahl in GitHub Actions | Board | Image |
|---|---|---|---|
| Denon DJ PRIME 4+ | `PRIME4PLUS` | JC11S | Gen 2, ARMv7 |
| Numark Mixstream Pro Go | `MIXSTREAMPROGO` | NH10 | Gen 2, ARMv7 |
| Numark Mixstream Pro+ | `MIXSTREAMPROPLUS` | NH08S | Gen 2, ARMv7 |
| Denon DJ PRIME GO+ | `PRIMEGOPLUS` | JP11S | Gen 2, ARMv7 |
| Denon DJ SC LIVE 2 | `SCLIVE2` | JP20 | Gen 2, ARMv7 |
| Denon DJ SC LIVE 4 | `SCLIVE4` | JP21 | Gen 2, ARMv7 |
| Denon DJ PRIME 4 G2 | `PRIME4G2` | JP24 | Gen 2, ARM64 |
| Rane SYSTEM ONE | `SYSTEMONE` | RMZ2 | Gen 2, ARM64 |
| Denon DJ SC5000 Prime | `SC5000` | JP07 | Gen 1, AZ01 |
| Denon DJ SC5000M Prime | `SC5000M` | JP08 | Gen 1, AZ01 |
| Denon DJ PRIME GO | `PRIMEGO` | JP11 | Gen 1, AZ01 |
| Denon DJ SC6000 Prime | `SC6000` | JP13 | Gen 1, AZ01 |
| Denon DJ SC6000M Prime | `SC6000M` | JP14 | Gen 1, AZ01 |
| Denon DJ PRIME 4 | `PRIME4` | JC11 | Gen 1, AZ01 |
| Denon DJ PRIME 2 | `PRIME2` | JC16 | Gen 1, AZ01 |
| Numark Mixstream Pro | `MIXSTREAMPRO` | NH08 | Gen 1, AZ01 |

## Start über GitHub Actions

1. Im Fork [Build EngineX German Edition](https://github.com/Bunkerschild/EngineX-OS/actions/workflows/german-edition.yml) öffnen und **Run workflow** auf `main` wählen. Der Workflow liest die Quellen aus `feature/german-localization`. Der Commit steht im Job und in `BUILD.txt`.
2. Das genaue Modell wählen oder mit `ALL` alle 16 Images in fünf Gruppen bauen und prüfen. `ALL` ist ein reiner Testlauf ohne Download.
3. Das Feld `recipient` leer lassen, um die Images nach der Prüfung zu verwerfen. Für einen einzigen Download ein konkretes Modell und nur einen öffentlichen [age](https://github.com/FiloSottile/age)-Empfänger angeben. Das Feld ist öffentlich sichtbar. Niemals einen privaten Schlüssel eingeben.

Ein Schlüsselpaar einmalig lokal außerhalb des Git-Verzeichnisses erzeugen und nur den öffentlichen Wert mit dem Präfix `age1` verwenden.

```sh
age-keygen -o enginex.key
age-keygen -y enginex.key
```

Das GitHub-Artefakt innerhalb von drei Tagen herunterladen und das äußere ZIP entpacken. Beispiel für den Mixstream Pro Go, beim PRIME 4+ stattdessen `JC11S` verwenden.

```sh
age -d -i enginex.key -o NH10.zip NH10.zip.age
unzip NH10.zip -d NH10
cd NH10
sha256sum -c SHA256SUMS.txt
```

Das innere ZIP enthält ein unsigniertes Testimage, die [QWERTZ-Mod](../../docs/mods/src/keyboard-german/README.md), Prüfsummen, Buildkennung und Testprotokolle. Die Verschlüsselung schützt den Download. Sie ersetzt keine Release-Signatur. Es gibt keine automatische Veröffentlichung oder Installation.

## Einzelnes Modell lokal mit Docker bauen

In einem sauberen Checkout von `feature/german-localization` ausführen. Der Container braucht ARM64, auf x86-64 eine funktionierende ARM64-Emulation. Der erste Build lädt die Referenzimages herunter. Den Ausgabeordner außerhalb des Checkouts anlegen. Er enthält das unverschlüsselte ZIP.

```bash
set -eu
model=MIXSTREAMPROGO
out=$(mktemp -d)
docker build --platform linux/arm64 -t enginex-de tools/buildhost
docker run --rm --platform linux/arm64 --security-opt=no-new-privileges \
  -v "$PWD:/src:ro" -v "$out:/output" \
  -e MODEL="$model" -e GROUP=single -e SOURCE_COMMIT="$(git rev-parse HEAD)" \
  -e PYTHONDONTWRITEBYTECODE=1 enginex-de bash tools/buildhost/german-edition.sh
ls -lh "$out"
```

## Umfang der Prüfung

- Der Job baut die Go-Suite und beide Hooks für die Zielarchitektur. Die gemeinsamen QML-Ressourcen stammen wie im Upstream-Build aus dem offiziellen SC5000-Image. Für die Herstellerimages gelten die SHA-256-Werte aus `firmware.sha256`.
- Die erste Generation nutzt den AZ01-Release-Packer des Projekts ohne zusätzlichen SSH-Schlüssel. Die Gruppen SC5000, SC6000 und PRIME4 erhalten ihren eigenen Startbildschirm. Der Job prüft Modellkompatibilität, unveränderte übrige Partitionen, Version, Hooks und Sprachdateien im eingebauten Dateisystem.
- Die zweite Generation erhält ein modellgebundenes Datenpaket. Geprüft werden Kopfzeile, Manifest, SHA-256, ELF-Architektur, Skripte und Startvideo. SYSTEM ONE verwendet Hochformat.
- Als Referenz dienen die in `german-models.json` festgelegten r10-Images. Der Build übernimmt unveränderte Hilfsprogramme der jeweiligen Architektur und für Gen 1 das passende HFS+-Kernelmodul. Die englischen r10-Seiten dienen der Mod-Kompatibilität. Die vollständige private Seitenhistorie früherer Versionen fehlt.
- Der Job entpackt alle fünf Sprachen einschließlich Ultra, vergleicht sie mit den erzeugten Dateien und prüft die beiden Suchschaltflächen. Versionskennung und Dateiname entsprechen der Upstream-Basis. Getrennte Ausgabeordner verhindern Verwechslungen. Ein späteres Upstream-Update kann die deutsche Version ersetzen.
- Gen-2-Erstinstallation, Boot, Audio, Grafik, Touch und echte Bildschirmbreiten benötigen ein geeignetes Gerät. Der [Hardwaretest auf dem PRIME 4+](../../docs/PRIME4PLUS-DE.md) bezieht sich auf einen lokalen Build. Andere Modelle sind bislang nur für automatisierte Tests erfasst.
