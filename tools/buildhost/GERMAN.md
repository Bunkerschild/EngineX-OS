# EngineX German Edition auf GitHub Actions

Der manuelle Job baut ein unsigniertes Testpaket für **PRIME 4+ (JC11S) mit Engine OS 5.4.0**.
Er liest immer `feature/german-localization`. Den verwendeten Commit findest du im Job und in `BUILD.txt`.
Es gibt weder einen automatischen Release noch eine Installation.

## Start

1. Im Fork unter **Actions** die Workflows bei Bedarf aktivieren.
2. **Build EngineX German Edition → Run workflow** öffnen, den Workflow auf `main` und das Modell `PRIME4PLUS` wählen.
3. Für einen reinen Probelauf das Feld `recipient` leer lassen. Der Runner baut und prüft das Image und verwirft es danach.
4. Für einen Download nur den öffentlichen **age**-Empfänger eintragen. Das Feld ist öffentlich sichtbar. Niemals einen privaten Schlüssel eingeben.

Mit [age](https://github.com/FiloSottile/age) einmalig lokal ein Schlüsselpaar anlegen. Den privaten Schlüssel geschützt außerhalb des Git-Verzeichnisses aufbewahren. Die zweite Zeile gibt den öffentlichen Wert mit dem Präfix `age1` aus.

```sh
age-keygen -o jc11s.key
age-keygen -y jc11s.key
```

Nach erfolgreichem Lauf das Artefakt innerhalb von drei Tagen herunterladen. Zuerst das äußere GitHub-ZIP entpacken, dann die darin liegende Datei lokal entschlüsseln.

```sh
age -d -i jc11s.key -o JC11S.zip JC11S.zip.age
unzip JC11S.zip -d JC11S
cd JC11S
sha256sum -c SHA256SUMS.txt
```

Das innere ZIP enthält das Update-Image, die optionale QWERTZ-Mod, die Prüfsummen, die Buildkennung und `test-results.zip`.
Die Verschlüsselung schützt den Download. Sie ersetzt keine Release-Signatur.

## Was der Job prüft

- Er nutzt den ARM64-Buildcontainer des Projekts ohne privilegierten Modus. Er kompiliert die Go-Suite und beide armhf-Hooks neu.
- Wie der vollständige Build zieht er die gemeinsamen Bildschirmressourcen und den Startbildschirm aus dem offiziellen SC5000-Image 5.4.0. Der SHA-256-Wert stammt aus `firmware.sha256`. Das Ergebnis ist ausschließlich für JC11S.
- Aus dem anhand seines fest hinterlegten SHA-256-Werts geprüften PRIME-4+-Release `v5.4.0.5-r10` kommen sieben unveränderte Programme für Dateisysteme, Audio und Startvideo. Der Job übernimmt die englischen Seiten von r10 für die Mod-Kompatibilität. Die vollständige private Seitenhistorie früherer Versionen ist darin nicht enthalten.
- Der Testbuild behält die Versions- und Tagkennung der Basis für die Updateprüfung bei. Die Datei hat denselben Namen wie das Upstream-Image. Für den Vergleich separate Ordner benutzen. Ein späteres Upstream-Update kann die deutsche Version ersetzen.
- Die Prüfungen umfassen Go- und Sprachtests, das Entpacken aller fünf Sprachen samt Ultra-Varianten, Modell, Manifest, SHA-256, ARM-Binärdateien und Shell-Syntax. Bei einem Fehler wird kein Artefakt hochgeladen.
- Das Update ist ein Gen-2-Datenpaket. Bootverhalten, Audio, Grafik und reale Bedienung benötigen weitere [Sandbox- und Gerätetests](../../docs/PRIME4PLUS-DE.md). Die erste Installation auf einem Gerät mit Herstellerfirmware ist ein eigener Vorgang.

Bei einem Versionswechsel die Referenzdatei, Prüfsummen und Hilfsprogramme neu prüfen. Die Versionskontrolle im Skript stoppt den Job bei einer anderen EngineX-Version.
