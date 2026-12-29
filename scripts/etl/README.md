# RYFT Nutrition ETL

Die Pipeline importiert Open Food Facts, USDA FoodData Central und drei kuratierte Datensätze des Bundeslebensmittelschlüssels in den bestehenden Nutrition-Katalog. Ohne `--write` gibt die CLI nur Statistiken aus. Sie verbindet sich dabei mit keiner Datenbank.

## Lokal testen

Im Repository `plattform` ausführen. Die Tests erzeugen kleine Parquet- und ZIP-Fixtures und verwenden für externe API-Antworten lokale HTTP-Mocks.

```bash
cd scripts/etl
python3.11 -m venv /tmp/ryft-nutrition-etl-venv
source /tmp/ryft-nutrition-etl-venv/bin/activate
python -m pip install -r requirements.txt
python -m unittest discover -s tests -v
```

Für den PostgreSQL-Integrationstest `DATABASE_URL` auf eine leere, entbehrliche lokale Datenbank mit Migrationsrechten setzen. Der Test schreibt synthetische Katalogzeilen und wechselt zur ETL-Rolle.

```bash
(cd ../../backend && go run ./cmd/migrate)
RYFT_ETL_TEST_DATABASE_URL="$DATABASE_URL" python -m unittest discover -s tests -v
```

## Import starten

Der folgende Dry-Run liest die veröffentlichten Quellen. `--limit` begrenzt die Zahl der extrahierten Zeilen je Release nach den SQL-Quellfiltern und vor der Validierung. Kuratierte USDA-IDs kommen bei begrenzten Läufen zuerst. `--source` akzeptiert `all`, `off`, `usda`, `foundation`, `sr-legacy` und `bls`. Die drei Pfadargumente erlauben einen vollständig lokalen Testlauf. `--source bls` liest ausschließlich die mitgelieferten Datensätze (die drei Staples und, wenn eingecheckt, `data/bls_4_0.csv`).

```bash
python run_etl.py --source all --limit 10000
python run_etl.py --source all --limit 10000 \
  --off-parquet /tmp/food.parquet \
  --foundation-zip /tmp/foundation.zip \
  --sr-legacy-zip /tmp/sr-legacy.zip
```

Für Schreibläufe die regulären Go-Migrationen bis einschließlich `0059_rank_nutrition_catalog.sql` anwenden (der Import braucht `0055` bis `0058`). Als DB-Admin einen Datenbank-Login für den Job anlegen und ihm `ryft_nutrition_etl` zuweisen. Diese Rolle sieht nur den öffentlichen Katalog und hat keine Rechte auf Mahlzeiten oder CGM. Für temporäre COPY-Tabellen braucht der Login `TEMP` auf der Datenbank. Die Transaktion bleibt jeweils bei einer DB-Session. Für `DATABASE_URL` eine direkte Verbindung oder einen Session-Pooler verwenden und TLS entsprechend der Datenbankkonfiguration erzwingen.

USDA-Haushaltsmaße kommen aus `food_portion.csv` mit dokumentiertem Grammgewicht und stabiler USDA-Portions-ID. Der Import verknüpft `measure_unit.csv` und ignoriert Platzhalter wie `undetermined` in der Anzeige. Open Food Facts liefert Portionsgrößen, wenn auf dem Produkt ein eindeutiger Gramm- oder Milliliterwert steht und der Bezugswert dieselbe Einheit verwendet. Eine Aktualisierung ersetzt nur veraltete Portionen des Python-Imports. Bei einer schon importierten USDA-Portion übernimmt die Aktualisierung ihre bestehende RYFT-ID, wenn der alte Messwert und das alte Label übereinstimmen. Spätere Korrekturen von Label oder Anzeige behalten diese ID. Ändert die Quelle das Gewicht, das Volumen oder die Einheit, bekommt die Portion eine neue ID (sie enthält den Messwert) und die alte wird entfernt; eine gespeicherte Auswahl mit der alten ID wird dann abgelehnt, statt still die neue Menge zu buchen. Pro Lebensmittel ist höchstens eine Portion Standard. Gespeicherte Mahlzeiten behalten ihre Portions- und Nährwert-Snapshots.

**Portionslabels (G1).** Jede nicht kuratierte USDA-Portion bekommt ein sauberes Label statt des Rohtexts (`1 medium (3" dia)`). `transform.py` entfernt Platzhalter wie `undetermined`, streicht Klammern mit imperialen Maßen (`(3" dia)`, `(8 fl oz)`, `(1 oz)`) sowie Zollangaben außerhalb von Klammern (`1/2"`, `dia`) und zerlegt den Rest in Menge, Kopf und Qualifier. Die Tabellen `SIZES`, `UNITS` und `QUALIFIERS` liefern das englische Label, das deutsche Label, die Kurzlabels und die Sortierung (Größen 5 bis 38, Haushaltsmaße ab 40; unbekannte Köpfe behalten `100 + Reihenfolge`). `oz`, `lb` und `fl oz` erscheinen als Gramm bzw. Milliliter. Ist ein Qualifier nicht in der Tabelle, bleibt das deutsche Label ganz weg und die App fällt auf das englische zurück; es gibt nie gemischte Labels. Ein unbekannter Kopf behält den bereinigten englischen Text ohne deutsches Label. Haben zwei Portionen eines Lebensmittels dasselbe Label bei unterschiedlichem Gewicht, hängt der Import ` (<g> g)` an. Das ändert weder die Menge der Portionen noch ihre IDs: Der Roh-Dedupe-Schlüssel und `legacy_label` (der Text, aus dem die ID einer Portion ohne USDA-ID entsteht) bleiben unverändert. `legacy_label` geht jetzt zusätzlich in die Staging-Zeile, damit der Merge handgepflegte Portionen des Go-Importers (Label = Rohtext) weiter als Zwilling erkennt und keine Dubletten anlegt. Ein Standard entsteht nie aus einer Heuristik, nur aus den kuratierten Einträgen.

Seit D313 kennt `UNITS` auch die SR-Legacy-Zählwörter, die bis dahin englisch blieben (`fruit`, `item`, `wedge`, `stalk`, `spear`, `stick`, `leaf`, `clove`, `head`, `bunch`, `sprig`, `pod`, `strip`, `ring`, `pat`, `steak`, `chop`, `drumstick`, `thigh`, `wing`, `leg`, `roll`, `bun`, `bagel`, `muffin`, `cookie`, `cracker`, `tortilla`, `loaf`, `package`, `bag`, `jar`, `envelope`, `tablet`, `frank`, `frankfurter`, `sausage`, `pinch`, `glass`, `sandwich`, `order`) samt Plural und deutscher Einzahl und Mehrzahl (`leaf` → `Blatt`/`Blätter`). Ihre Sortierung liegt in den Lücken zwischen 41 und 99, unterhalb der unbekannten Köpfe. `cubic inch` ist wie `oz` ein Maß und erscheint in Gramm (seine Wortlabels werden nie ausgegeben). `bunch` heißt im Plural `Bund` (`2 Bund`), `stick` `Stange`, `thigh` `Oberkeule` (Geflügel). `QUALIFIERS` kennt zusätzlich `peeled`, `unpeeled`, `pitted`, `crushed`, `fresh`, `frozen` (`tiefgekühlt`), `dried`, `canned`, `toasted`, `with bone` und `with skin`. Teilen zwei Köpfe dasselbe deutsche Wort (`Stück`, `Glas`, `Stange`, `Brötchen`), hängt die Kollisionsregel oben bei verschiedenem Gewicht ` (<g> g)` an.

Seit D325 kommen aus den `unmapped_heads` des Laufs vom 2026-11-29 hinzu: `ear` → `Kolben` (nur bei Mais: die Beschreibung des Lebensmittels enthält das Wort `corn`; ein Schweineohr behält sein englisches Quelllabel und zählt als unbekannter Kopf), `roast` → `Braten`, `quart` → `US-Quart` (englisch `US quart`), jeweils mit Plural. `quart` wird benannt, nicht in Milliliter umgerechnet: SR Legacy misst damit Flüssigkeiten (946 ml) und Beeren (US-Trockenquart, 1.101 ml), und der Text sagt nicht, welches gemeint ist. `inch` (`1 inch cube`, `1 inch slice`) ist wie `cubic inch` ein Maß und erscheint in Gramm, weil eine Länge keine Menge ist. Die USDA-Version enthält seither die Version der Labeltabellen: `py-etl4:staples3:<Art>:usda2:<sha256>`. Die Labels stehen in der Prüfsumme, und eine neue Prüfsumme unter derselben Version wäre im Merge ein `conflict`. Jede Änderung an `SIZES`, `UNITS`, `QUALIFIERS` oder `clean_portion`, die Labels ändert, erhöht deshalb `USDA_TRANSFORM_VERSION` in `transform.py`.

Der Dry-Run meldet je USDA-Release `portions` (`total`, `relabelled`, `localized_de`, `unmapped_head`, `raw_marker`, erwartet 0), `unmapped_heads` und `staples` (`applied`, `description_mismatch`, `unmatched`). `unmapped_heads` ist eine Liste der 25 häufigsten Kopfwörter, die noch keine Tabelle kennt, absteigend nach Anzahl, bei Gleichstand alphabetisch: `[{"head": "dollop", "count": 12}, …]`. Gezählt wird das erste Wort des bereinigten Rests je nicht kuratierter Portion, kleingeschrieben. Die Liste ist die Grundlage für die nächste Erweiterung der Tabellen. Das Zählen ändert nichts am Geschriebenen.

### Kuratierte Grundnahrungsmittel und Quellen

`staples.v1.json` versioniert RYFT-Anzeigenamen, Suchaliase, Untertitel, Zubereitung und Portionsauswahl. Es führt ungesüßten Apfelsaft als eigenen Eintrag neben dem ganzen Apfel. USDA-Nährwerte bleiben im Originaldatensatz. Eine kuratierte Portionsanzeige wird nur übernommen, wenn die Rohlieferung dieselbe USDA-Portions-ID und dasselbe Gewicht enthält. Die US-Portionsgrößen von Eiern sind als solche gekennzeichnet. Das Auflösen von Quell- und Portions-IDs ändert die bestehenden IDs im Ernährungstagebuch nicht. [USDA FoodData Central, SR Legacy](https://fdc.nal.usda.gov/download-datasets/)

Neue Einträge (Kartoffeln gekocht, Avocado, Tomate, Karotte, Salatgurke, rote Paprika, Zwiebel, Naturjoghurt) tragen `source_description`: Das Grundnahrungsmittel gilt nur, wenn die normalisierte USDA-Beschreibung der Zeile genau diesem Text entspricht. Sonst importiert das Lebensmittel als normales USDA-Lebensmittel und der Dry-Run nennt die FDC-ID unter `description_mismatch`. Ihre Portionen sind nicht an eine USDA-Portions-ID gebunden. Ein Eintrag mit `match` (`key` aus dem bereinigten Label wie `small` oder `medium`, `text` als Präfix des bereinigten Rests, `grams`) gilt nur, wenn genau eine Rohzeile passt. Er übernimmt deren Gewicht und USDA-Portions-ID, also die normale ID, und setzt `portion_key`, Labels, Reihenfolge und Standard. `half_of` leitet daraus eine halbe Portion ab (Avocado: ½ ist der Standard); sie hat keine USDA-ID, ihre ID entsteht aus `portion_key` und Gewicht. Gewichte der Quelle stehen nie in der JSON-Datei. Was nicht eindeutig passt, erscheint unter `unmatched` und bleibt eine normale Portion.

Ein Eintrag mit `preset_grams` (D313) ist ein kuratiertes Gewicht, das keine Rohzeile braucht: Salatgurke (FDC 168409) und Naturjoghurt (FDC 171284) haben in SR Legacy keine passende Zeile (US-Packungsgrößen von 4, 6 und 8 oz, eine amerikanische Schlangengurke). Er hat wie `half_of` keine USDA-Portions-ID, die ID entsteht aus `portion_key` und Gewicht. Ist `preset_grams` keine echte endliche Zahl größer 0 (kein String, kein Boolean, nicht NaN), oder hat ein Eintrag zwei Quellen (`preset_grams` mit `match` oder `half_of`, oder `match` mit `half_of`), erscheint er unter `unmatched` und keine der Quellen wird angewendet. Die Voreinstellung hat die Reihenfolge 1 und steht damit vor jeder USDA-Größe (5 bis 38). Die zwei Voreinstellungen sind Richtwerte, keine Messung: `half_200_g` = ½ Salatgurke (200 g), die Hälfte einer üblichen Salatgurke von etwa 400 g, und `pot_150_g` = 1 Becher Naturjoghurt (150 g), der übliche deutsche Einzelbecher. Beide sind der Standard ihres Lebensmittels. Die Werte sind kuratierte Richtwerte (übliche Größe in Deutschland), nicht aus USDA. Wie bei den 25-, 150- und 250-g-Einträgen für Magerquark gelten sie nur als voreingestellte Gewichte.

`staples.v1.json` trägt jetzt `"version": 3` (der Dateiname bleibt; 2 bis D312, 3 seit D313 mit den zwei Voreinstellungen). Das ist nötig: Der Merge wertet eine geänderte Prüfsumme bei gleicher `dataset_version` als Konflikt, und die USDA- und BLS-Version enthält `staples<version>`. Die Regel: jede Änderung an `staples.v1.json`, die ein Lebensmittel, einen Namen, ein Alias oder eine Portion ändert, erhöht die Version um 1. Die Prüfsumme eines Lebensmittels enthält die Version nicht. Nach der Erhöhung schreibt der erste Lauf deshalb nur für Lebensmittel `updated`, deren Inhalt sich ändert (kuratierte Portionen, Labels, Namen oder Aliase); alle übrigen Zeilen bleiben `unchanged`, und ein weiterer identischer Lauf meldet überall `unchanged`. Portions-IDs anderer Lebensmittel ändern sich dabei nicht.

Vollmilch 3,5 % (M111300), fettarme Milch 1,5 % (M111200) und Magerquark (M713100) verwenden pro 100 g die ausgewählten Nährwerte aus **Max Rubner-Institut (2025), Bundeslebensmittelschlüssel (BLS), Version 4.0 — Deutsche Nährstoffdatenbank, Karlsruhe**. Der Import normalisiert diese Auswahl in das RYFT-Nährstoffregister. Die Originaldateien sind im Job nicht erforderlich. Quelle unter [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). [Bundeslebensmittelschlüssel und DOI](https://doi.org/10.25826/Data20251217-134202-0)

Das Milchglas misst 200 ml. Die Gramm-Äquivalente für 30, 200 und 300 ml verwenden den Referenzwert 1,030 g/ml für Vollmilch bzw. 1,034 g/ml für teilentrahmte Milch. Das Gewicht einzelner Produkte kann davon abweichen. Die 25-, 150- und 250-g-Einträge für Magerquark sind voreingestellte Gewichte. [BZfE zum 200-ml-Milchglas](https://www.bzfe.de/presse/pressemeldungen-archiv/weniger-milch-mehr-kaese-und-butter) · [FAO/INFOODS Density Database 2.0, S. 10](https://www.fao.org/fileadmin/templates/food_composition/documents/density_DB_v2_0_01.pdf)

### Vollständiger BLS-Import (G4, D296)

Der BLS 4.0 (7.140 Lebensmittel) kommt als geprüfter, eingecheckter Auszug in den Katalog. Der Job lädt nichts herunter, braucht kein DuckDB und keine neue Abhängigkeit.

**Konverter.** `bls_convert.py` ist ein Offline-Werkzeug (nur Standardbibliothek, nicht im Image) und macht aus der offiziellen Arbeitsmappe `data/bls_4_0.csv` und `data/bls_4_0.manifest.json`.

```bash
cd scripts/etl
python3 bls_convert.py BLS_4_0_Daten_2025_DE.xlsx [--sheet NAME] [--unit CODE=Einheit ...] [--out-dir data]
```

Der Konverter liest das Blatt zeilenweise (`iterparse`, jede Zeile wird danach freigegeben), der Speicherbedarf wächst also nicht mit der Tabelle. Er behandelt Shared Strings, Inline-Strings, Formelstrings, Zahlen, dünn besetzte Zeilen (über die Zellreferenz) und deutsche Dezimalkommas. Die BLS-Marker gelten genau so, wie die Datei sie schreibt: `TR` (Spuren), `<LOD`, `<LOQ` und `<LOD or <LOQ` (unter der Nachweis- oder Bestimmungsgrenze) werden 0, `-` (keine Daten) bleibt unbekannt; das Manifest zählt sie je Komponente (`markers`). Leere Zellen und `-` bleiben leer, auch in einer Pflichtkomponente; die ETL lehnt eine solche Zeile später ab (`missing_or_invalid_macro`). Andere Platzhalter wie `n.b.` und negative Werte sind unbekannt und brechen in einer Pflichtkomponente den Lauf ab. Das Archiv ist begrenzt (Mitglieder und Gesamtgröße), doppelte Mitglieder werden abgelehnt. Die Kopfzeile ist die erste Zeile (in den ersten 100), in der mindestens drei der Pflichtcodes (`ENERCC`, `ENERCJ`, `PROT625`, `FAT`, `CHO`) als erstes Wort einer Zelle stehen. Die Tabelle `BLS_COMPONENTS` ordnet je RYFT-Nährstoffcode die BLS-Codes zu (bevorzugter zuerst). `CHO` ist der verfügbare Kohlenhydratanteil und wird `carbohydrates`, nie `carbohydrates_total`. Die Einheit liest der Konverter aus der Kopfzelle (`[mg/100g]`, `[µg/100g]`, `[kcal/100g]`, `[kJ/100g]`, auch `[g]`) und rechnet auf die Registereinheit um. Nennt die Kopfzelle keine (oder zwei) Einheiten, bricht er ab, bis `--unit` sie vorgibt (BLS- oder RYFT-Code, z. B. `--unit SE=ug`). Er bricht ebenfalls ab, wenn eine Pflichtkomponente fehlt (energy kcal oder kJ, protein, fat, carbohydrates), ein Code in mehreren Kopfzellen steht, ein BLS-Code doppelt vorkommt oder kein Blatt eine Kopfzeile hat. Die Meldung nennt dann die gefundenen Kopfzellen, und es entsteht keine Ausgabe. Zeilen, deren Code nicht auf `^[A-Z][0-9][0-9A-Z]{2}[0-9]{3}$` passt (BLS 4.0 hat Codes wie `M5B1600`; dasselbe Muster prüfen `transform.BLS_ID` und die Constraint `nutrition_bls_attribution`, Migration 0062) (Fußzeilen, Zwischenüberschriften), werden übersprungen und gezählt. Ein zweiter Lauf erzeugt byte-identische Dateien. Der Konverter braucht Python 3.11 oder neuer und meldet sich sonst mit einer klaren Fehlermeldung.

Zellen eines zugeordneten Nährstoffs, die keine Zahl sind (`-`, `n.b.`, Text), zählt der Konverter je Komponente (`unparsed`) und nennt bis zu fünf Beispielwerte (`unparsed_samples`) im Manifest. Hat eine Pflichtkomponente (protein, fat, carbohydrates und jede zugeordnete Energie) auch nur eine solche Zelle, bricht er ab. Ein Textfeld wie `1.234` oder `1.234,5`, das wie ein deutsches Tausendertrennzeichen aussieht, bricht ab, sobald in den zugeordneten Spalten Dezimalkomma-Text vorkommt (`1.234,5` immer); echte Zahlenzellen sind nie betroffen. Die Spalten 1 bis 3 (Code, deutscher, englischer Name) prüft er lose an ihren Kopfzellen (Code: `code|schlüssel|sbls|bls`; deutsch: `bezeichnung|name|deutsch`, aber nicht `engl`; englisch: `engl|english|food name|name en|(en)`). Weichen sie ab, bricht er mit den drei Kopfzellen ab, bis `--name-columns CODE,DE,EN` (1-basiert) die Spalten vorgibt; die Option schaltet die Prüfung ab. `*.xlsx` unter `scripts/etl` ist git-ignoriert: Die Arbeitsmappe wird nie eingecheckt.

Das Manifest trägt `csv_sha256`. CSV und Manifest werden als Paar geschrieben: erst beide Temp-Dateien, dann ersetzt der Konverter die CSV und zuletzt das Manifest. Bricht ein Lauf dazwischen ab, passt die CSV nicht zum Manifest, und der Import verweigert das Paar.

Die CSV hat die Spalten `bls_code,name_de,name_en` gefolgt von den 36 Registercodes in dieser Reihenfolge: `energy_kcal, energy_kj, protein, fat, carbohydrates, fiber, total_sugar, saturated_fat, monounsaturated_fat, polyunsaturated_fat, trans_fat, epa, dha, sodium, potassium, calcium, magnesium, iron, zinc, phosphorus, selenium, vitamin_a, vitamin_c, vitamin_d, vitamin_e, vitamin_k, vitamin_b1, vitamin_b2, vitamin_b3, vitamin_b6, vitamin_b12, folate, caffeine, alcohol, water, cholesterol`. Werte gelten je 100 g in den Registereinheiten, ein leeres Feld ist unbekannt, die Zeilen sind nach BLS-Code sortiert. Das Manifest hält je Nährstoff BLS-Code, Kopfzelle, Spalte, Einheit (und ob sie aus Kopfzelle oder `--unit` kam), Faktor und Zahl der Werte fest, dazu Quelldatei, SHA-256, Blatt, Kopfzeile, geschriebene und übersprungene Zeilen und die Konverterversion. Der Hinweis nach CC BY 4.0 steht in `data/README.md`.

**Kuratierung.** `bls_curation.v1.json` (`{"version": 1, "synonyms": [...], "twins": {...}}`) wird beim Laden geprüft und gehört zum Image.

- `synonyms`: Gruppen gleichwertiger Schreibweisen (Möhre, Karotte, Mohrrübe, Rüebli). Jedes Mitglied, das als ganzes Wort (Unicode-Wortgrenzen, Groß- und Kleinschreibung beachtet) im deutschen BLS-Namen steht, wird durch jedes andere Mitglied seiner Gruppe ersetzt. Das ergibt je einen deutschen Alias (`alias = true`), also Ersetzung und keine Übersetzung. `Lauchzwiebel`, `Sauerrahm` und das Adjektiv `orange` treffen nie. Doppelte Aliase und solche, deren normalisierte Form schon ein Name des Lebensmittels ist, entfallen. Es gibt höchstens 6 pro Lebensmittel, in der Reihenfolge der Datei. Kuratierte Grundnahrungsmittel behalten ihre eigenen Aliase.
- `twins`: `{"<BLS-Code>": {"staple": "usda:<fdc_id>", "name_de": "<erwarteter deutscher BLS-Name>"}}` für BLS-Lebensmittel, die dasselbe Lebensmittel wie ein kuratiertes USDA-Grundnahrungsmittel sind. Ein Zwilling, dessen normalisierter Name noch passt, wird nicht importiert (`skipped_twin`), das Grundnahrungsmittel und seine Portionen bedienen ihn. Passt der Name nicht mehr, importiert die Zeile normal und steht unter `twin_mismatch`. Geprüft mit dem Datenstand vom 2026-11-27: 20 Zwillinge, je der rohe oder genau passend zubereitete Zustand des Grundnahrungsmittels (Liste und Begründung in D296). `twin_candidates` schlägt vor, wenn der erste Kommaabschnitt, der ganze Name, der Name ohne Zustandswörter (`roh`, `gekocht`, …) oder dieser ohne Leerzeichen einem Namen oder Alias eines Grundnahrungsmittels gleicht. Ein Zwilling muss auf ein kuratiertes USDA-Grundnahrungsmittel zeigen und darf kein kuratierter BLS-Code sein.

**Import.** `--source bls` und `--source all` lesen `data/bls_4_0.csv` neben dem Skript, wenn die Datei existiert (`--bls-csv PFAD` wählt eine andere, `--no-bls-csv` erzwingt den Weg ohne CSV). Vor dem Lauf prüft der Import, dass das Manifest neben der CSV (`bls_4_0.manifest.json`) existiert und sein `csv_sha256` zur CSV passt, und liest die ganze CSV (Spalten, Feldzahl, BLS-Codes, doppelte Codes, Zahlen) vor dem ersten Batch. Eine fehlerhafte Datei stoppt den Lauf, bevor etwas verarbeitet oder geschrieben wird. Die Version ist `py-etl4:bls_4_0:staples<Version>:<Digest>`. Der Digest deckt CSV, Kuratierungsdatei, `staples.v1.json` und die Konstante `BLS_TRANSFORM_VERSION` in `transform.py` ab (`bls2` seit D313, vorher `bls1`; erhöhen, wenn `bls_row_food`, die Formen, die Hauptgruppen, die Alias-Logik oder die Kategorien für BLS sich ändern). Eine geänderte Eingabe gibt daher `updated` und nie `conflict`, ein identischer Lauf `unchanged`. Quelle `bls`, externe ID ist der BLS-Code, Lizenz `CC-BY-4.0`, Markt `DE`. Jede Zeile läuft durch dieselbe Validierung wie USDA (Alkohol ist die Ausnahme der Atwater-Prüfung), mit der BLS-Energieregel (D313, `bls2`) als zusätzlichem Weg durch die Atwater-Prüfung, siehe unten. Der Name ist der deutsche, der englische kommt als zweiter Name dazu. Fehlt `energy_kcal`, wird es aus kJ abgeleitet (`bls:kcal_from_kj`). Die Kategorie ist `classify(Name, [BLS-Hauptgruppe nach dem ersten Buchstaben des Codes], provider="bls")`, nur für die Suche, es gibt kein `ryft_nutrition`-Profil. `food_form` kommt aus ganzen deutschen Zustandswörtern (roh, gekocht, gegart, gebraten, gebacken, getrocknet, tiefgefroren/tiefgekühlt, das erste Treffer-Wort in dieser Reihenfolge), sonst bleibt es leer. Es gibt keine Portionen (nur 100 g und die g/ml-Eingabe der App), keinen `canonical_group_key` und kein Grundnahrungsmittel-Flag. Die drei kuratierten Staples (M111300, M111200, M713100) behalten Namen, Aliase, Portionen, Gruppe, Form, Untertitel und Dichte exakt, ihre Nährwerte stammen aber aus der CSV-Zeile.

**Ohne CSV** (solange keine Datei eingecheckt ist) importiert `--source bls` die drei Staples wie bisher, mit der Version `py-etl4:bls_4_0:staples3` (seit D313; bis dahin `staples2`) und `"bls_full": false`. `data/README.md` liegt immer im Image, damit `COPY data/ data/` funktioniert.

**Dry-Run.** Die Zeile `bls` enthält zusätzlich zu den üblichen Zählern `bls_full` (`true`), `aliases_added`, `skipped_twin`, `twin_mismatch` (BLS-Code → erwarteter und gefundener Name), `twin_candidates` (BLS-Code → Name und `usda:<fdc_id>`, nach der Regel unter `twins` oben (`transform.twin_keys`), nur zur Prüfung), `stale_twins` (Zwillingscodes der Kuratierung, die in der CSV vorkommen; mit Datenbankverbindung (`--write`) zusätzlich `imported`, ob schon eine `bls`-Quelle für den Code existiert, sonst `null`; nur lesend: Ein nach einem Schreiblauf ergänzter Zwilling lässt den früheren Import stehen und wird von Hand zurückgezogen), `staple_nutrient_drift` (Staple-Code → Nährstoff → `[kuratiert, CSV]`, wenn beide um mehr als 1 % abweichen oder die CSV den Wert nicht hat) und `staples_missing` (kuratierte BLS-Codes, die in der CSV nicht vorkamen, bei `--limit` erwartbar). Übersprungene Zwillinge stehen in `counts.skipped` und zählen weder als akzeptiert noch als abgelehnt.

**Energieprüfung (D313, `bls2`).** Der BLS-Kohlenhydratwert `CHO` ist die verfügbare Kohlenhydratmenge ohne Ballaststoffe, und der BLS-Brennwert `ENERCC` rechnet Ballaststoffe mit 2 kcal/g (Verordnung (EU) Nr. 1169/2011, Anhang XIV). Die Atwater-Summe `Protein × 4 + CHO × 4 + Fett × 9` lässt sie aus und verfehlte bei ballaststoffreichem Gemüse, Obst und Pilzen den Brennwert um mehr als 30 %. Für BLS-Zeilen (und nur für sie: USDAs `carbohydrates_total` enthält die Ballaststoffe schon, OFF bleibt unverändert) gilt deshalb zusätzlich: Die Zeile besteht die Atwater-Prüfung, wenn `|Summe + Ballaststoffe × 2 − Brennwert|` höchstens 30 % des Brennwerts **oder** höchstens 2 kcal beträgt (BLS rundet kcal auf ganze Zahlen; bei Kaffee und Tee mit 0 bis 2 kcal ist 30 % von fast nichts kleiner als die Rundung). Die Regel kommt erst nach den bisherigen Wegen (30 % ohne Ballaststoffe, Alkohol, Ballaststoffe ab 15 g), keine bisher angenommene Zeile wird anders entschieden und trägt dieselben Warnungen. Nicht aufgeweicht sind organische Säuren (3 kcal/g, keine Spalte im Auszug), Polyole und Süßstoffe (in `CHO`, aber 2,4 kcal/g) und fehlende Fettwerte (`-`, `missing_or_invalid_macro`). Mit dem Datenstand vom 2026-11-27: von 7.140 Zeilen vorher 7.026 angenommen, 94 abgelehnt (91 `atwater_deviation`, 3 `missing_or_invalid_macro`), 20 übersprungen; mit D313 7.105 angenommen, 15 abgelehnt (12 `atwater_deviation`, 3 `missing_or_invalid_macro`), 20 übersprungen. Seit die Massenprüfung für BLS die Ballaststoffe mitzählt (`validate`, `bls=True`), gilt: 7.104 angenommen, 16 abgelehnt (12 `atwater_deviation`, 3 `missing_or_invalid_macro`, 1 `macro_mass_exceeds_105_g`: H764400), 20 übersprungen; `tests/test_bls_precheck.py` und `tests/test_followups.py` pinnen diese Zahlen. Die 79 zurückgewonnenen Zeilen, so wie die Regel sie entscheidet (die 2-kcal-Grenze gilt auch mit dem Ballaststoffterm): 72 liegen mit dem Ballaststoffterm innerhalb der 30 % (20 nur dort, 52 zusätzlich innerhalb von 2 kcal), 7 bestehen nur durch die 2-kcal-Grenze (Kaffee, Tee und andere Getränke nahe 0 kcal). Bleiben: 6 organische Säuren (Rhabarbersaft, Zitronen- und Limettensaft-Konzentrat, Milch-, Citronen-, Essigsäure), 6 Polyole und Süßstoffe, 3 Zusatzstoffe ohne Fettwert.

**Tests.** `tests/test_followups.py` braucht nur die Standardbibliothek: Es prüft die Energieregel (Einheitenfälle und die eingecheckte CSV mit den Zahlen oben, keine vorher angenommene Zeile wird abgelehnt), die Voreinstellungen, die neuen Köpfe und die Form von `unmapped_heads`. `tests/test_bls.py` baut die Arbeitsmappen zur Laufzeit mit `zipfile`. Er prüft Konverter, Fail-closed-Fälle, Umrechnung und Byte-Identität, den Transform (Aliase, Formen, Zwillinge, Staples), die CLI und, mit `RYFT_ETL_TEST_DATABASE_URL`, den Import samt Wiederholung gegen PostgreSQL. Ein Speichertest erzeugt ein Blatt in Originalgröße (7.140 Zeilen, 418 Spalten) und verlangt, dass der Konverter in einem Unterprozess unter 512 MiB bleibt.

**Betriebsschritte (D296).**

1. `BLS_4_0_Daten_2025_DE.xlsx` von https://blsdb.de/download nach `scripts/etl/` laden. `*.xlsx` ist dort git-ignoriert.
2. In `scripts/etl` mit Python 3.11+ `python3 bls_convert.py BLS_4_0_Daten_2025_DE.xlsx` ausführen. Bricht der Konverter ab, nennt er die gefundenen Kopfzellen. Die Abhilfe ist dann `--unit` oder `--name-columns`, nie ein Eingriff in die CSV.
3. Lokal `python3 run_etl.py --source bls` ausführen, ohne Datenbank. Dabei prüfen:
   - `twin_candidates`: die geprüften Paare mit dem erwarteten deutschen Namen in `bls_curation.v1.json` → `twins` eintragen, **vor dem ersten Schreiblauf**.
   - `staple_nutrient_drift` und `staples_missing`.
   - die Ablehnungen.
   - `unparsed` im Manifest.
4. CSV, Manifest und `twins` in einem Commit per PR einchecken.
5. Nach dem Merge das Image veröffentlichen: `gh workflow run deploy.yml --ref main -f publish_nutrition_etl=true`.
6. Den Digest in der lokalen `infra/gcp/terraform.tfvars` setzen (nicht in HCP). Dann `terraform -chdir=infra/gcp plan -out=bls-full.tfplan` und `apply bls-full.tfplan` ausführen.
7. Dry-Run: `gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --args=--source,bls,--full --wait`.
8. Schreiblauf: dasselbe mit `--args=--source,bls,--full,--write`. Ein zweiter Lauf meldet `unchanged`.

Ein nachträglich eingetragener Zwilling bleibt aktiv (`stale_twins`), bis er von Hand über `status` stillgelegt wird. Der Merge löscht oder deaktiviert nie.

```sql
GRANT ryft_nutrition_etl TO nutrition_etl_login;
```

Mit konfigurierter `DATABASE_URL` je Quelle schreiben. `--source all` schreibt nie: Es enthält OFF, und OFF wird nur als Katalog-Release eines Markts geschrieben (`--source off --market <M> --full --write`, unten und in `docs/OPERATIONS.md`). Ein OFF-Schreiblauf ohne `--market` wird vor allem anderen verweigert (D474, CB1).

```bash
python run_etl.py --source bls --full --write
python run_etl.py --source usda --full --write --foundation-sha256 <sha256> --sr-legacy-sha256 <sha256>
```

Für Cloud SQL alternativ `INSTANCE_CONNECTION_NAME`, `PGUSER`, `PGDATABASE` und `PGPASSWORD` setzen. Der Client nutzt dann `/cloudsql/$INSTANCE_CONNECTION_NAME`. Auf Cloud Run muss der Job diese Instanz eingebunden haben und sein Konto `roles/cloudsql.client` besitzen. Eine Cloud-SQL-Instanz mit ausschließlich privater IP braucht einen passenden Netzwerkpfad, auch wenn der Client einen lokalen Socket verwendet. [Cloud SQL und Cloud Run](https://docs.cloud.google.com/sql/docs/postgres/connect-instance-cloud-run)

Für Supabase auf Cloud Run muss `DATABASE_URL` den freigegebenen Session-Pooler, Port `5432`, Datenbank `postgres`, den Login mit Projekt-Suffix und `sslmode=verify-full` verwenden. Das Image enthält die von der Go-API verwendete Supabase-CA. Falls der DSN `sslrootcert` enthält, muss der Wert `/etc/ryft/supabase-ca.crt` sein. Prüfe den geheimen DSN und das konkrete Image vor der Freigabe. [Produktions-Preflight](../../infra/gcp/README.md#nutrition-on-cloud-run)

## Verarbeitung und Wiederholung

- DuckDB liest den offiziellen OFF-Parquet-Export über HTTP-Range-Requests von einer festen Revision. Es filtert DACH- und EU-Zeilen und projiziert die benötigten Spalten. Der Import verwirft ungültige GTIN-Prüfziffern und behält führende Nullen. Das Image enthält `httpfs` bereits. DuckDB bricht ab, wenn der Server keine Teilabfragen unterstützt. [Offizieller OFF-Datensatz](https://huggingface.co/datasets/openfoodfacts/product-database)
- USDA Foundation Foods und SR Legacy werden anhand der USDA-Downloadseite aufgelöst. Die Pipeline nimmt immer die neueste Ausgabe und fällt nie auf eine ältere zurück (D313). USDA liefert unter der URL einer Ausgabe zeitweise ein veraltetes ZIP ohne `food.csv` und `food_nutrient.csv` aus, ein Dry-Run und ein Schreiblauf könnten sonst verschiedene Ausgaben lesen (2026-10-29 mit 498 gegen 2026-04-30 mit 469 gelesenen Foundation-Zeilen; 498 ist `processed`, angenommen werden davon 419). Fehlen Pflicht-CSV-Dateien, wiederholt die Pipeline den Abruf der neuesten Ausgabe bis zu dreimal insgesamt, jedes Mal mit einem frischen Query-Parameter (`ryft_retry`) und den Headern `Cache-Control: no-cache` und `Pragma: no-cache` (alle Abrufe eines USDA-Archivs senden sie). Fehlen sie nach dem dritten Versuch noch, bricht der Lauf mit `ETL failed: USDA release <Version>: missing USDA CSV tables: …; still incomplete after 3 attempts, not falling back to an older release` ab. Ein späterer Lauf holt die Ausgabe dann nach. Dasselbe gilt für ein vollständiges ZIP einer älteren Ausgabe unter der URL der neuesten: Liegen die Pflichttabellen in einem Ordner `FoodData_Central_<Art>_csv_<Datum>` und sortiert das Datum strikt vor dem der Ausgabe, die gestaged wird, gilt das ZIP als veraltet (gleicher Wiederholungsweg). Ist eines der beiden Daten ein Präfix des anderen (die SR-Legacy-URL sagt `2018-04`, der Ordner `2018-04-02`), ist es dieselbe Ausgabe; ein späteres Datum ist eine Neuveröffentlichung. Beides gilt nicht als veraltet. Nach dem dritten Versuch bricht der Lauf mit `ETL failed: USDA release <Version>: stale (folder names <Datum>) after 3 attempts, not falling back to an older release` ab. Ohne einen solchen Ordnernamen gibt es keinen Hinweis, der Lauf geht weiter; nur ein belegter Widerspruch bricht ab. Dry-Run und Schreiblauf gehen durch dieselbe Funktion (`stage_usda`). Der Digest unten bindet den Schreiblauf an das geprüfte ZIP.

**Staging vor dem Schreiben.** `run_etl.py` arbeitet in zwei Phasen. In der Staging-Phase, vor dem ersten `load_batch`, passiert nacheinander: die Prüfung `refuse_staples_over_full_bls`, die unveränderliche OFF-Revision, `verify_bls_extract` (wenn ein BLS-Auszug gewählt ist), je gewählter USDA-Art Download (oder Kopie des lokalen ZIP), Digest-Prüfung, Entpacken und Ordnerprüfung in einem eigenen temporären Verzeichnis, dann bei OFF die Prüfung des Parquet-Schemas (`off_projection`: Pflichtspalten und ihre Typen; die DuckDB-Verbindung bleibt bis zum Ende des Laufs offen, `off_rows` liest später über dieselbe geprüfte Projektion) und zuletzt das vollständige Lesen der USDA-Arten und von BLS (`prepare`: CSV-Spalten, Zeilen normalisieren und zählen, die angenommenen Lebensmittel bleiben im Arbeitsspeicher; beide Quellen sind lokal und klein). Das `release.zip` wird nach Digest-Prüfung und Entpacken gelöscht (`/tmp` liegt auf Cloud Run im Arbeitsspeicher), die entpackten Tabellen beider USDA-Arten liegen dagegen bis zum Ende des Laufs gleichzeitig in `/tmp` (also im Arbeitsspeicher des Jobs; bis 192 MiB je Art). Erst danach folgt das Schreiben in der Reihenfolge USDA-Arten, dann BLS (`write`: ein `load_batch` je vorbereitetem Batch; die Ausgabezeilen sind unverändert, ihre Reihenfolge folgt dem Schreiben). OFF wird in diesem Pfad nur gezählt (Dry-Run, Batch für Batch gestreamt): Geschrieben wird OFF ausschließlich als Katalog-Release eines Markts (unten, D474). Scheitert eine gewählte Quelle in der Staging-Phase (Digest, Archiv, fehlende CSV-Spalte, fehlerhafte BLS-Zeile, fehlende OFF-Spalte), hat der Lauf nichts geschrieben. Übrig bleibt das Restrisiko, dass ein Datenbankfehler schon geschriebene Batches einer früheren Quelle stehen lässt. Sie sind idempotent, der erneute Lauf meldet sie `unchanged` und holt den Rest nach.

**Schreiben nur gegen das geprüfte ZIP.** `--foundation-sha256` und `--sr-legacy-sha256` (genau 64 Kleinbuchstaben-Hexzeichen) nehmen den `sha256` aus der Zeile des Dry-Runs. Das gestagte Archiv, ob offizieller Download oder lokales `--foundation-zip`/`--sr-legacy-zip`, muss ihn erreichen: beim offiziellen Download wird der Digest vor dem Entpacken geprüft, beim lokalen ZIP, bevor es geöffnet wird: Das lokale ZIP wird zuerst in das Staging-Verzeichnis des Laufs kopiert, Hash, Digest-Prüfung und Entpacken lesen dieselbe Kopie (sie wird danach gelöscht), eine Änderung der Quelldatei nach dem Kopieren ändert also nichts. Sonst bricht der Lauf ohne Wiederholung ab (`ValueError`: Art, beide Digests, „rerun the dry run“). Mit `--write` verweigert der Lauf jede gewählte USDA-Art ohne ihr Flag, ob offizieller Download oder lokales ZIP, bevor etwas geschrieben (oder verbunden) wird (`pass --foundation-sha256 <sha256 from the dry run>`). Ein Dry-Run braucht kein Flag und gibt weiter `sha256` aus. Ablauf: Dry-Run, `sha256` je Art notieren, Schreiblauf mit denselben Digests.

```bash
python run_etl.py --source usda --full
python run_etl.py --source usda --full --write \
  --foundation-sha256 <sha256 der Zeile foundation_food> --sr-legacy-sha256 <sha256 der Zeile sr_legacy_food>
```

Ersetzt USDA die FDC-ID eines Foundation-Lebensmittels, bleiben die alte und die neue ID `active` nebeneinander, bis eine spätere, geprüfte Änderung das regelt (D323).

**Schreiblauf auf Cloud Run.**

```bash
gcloud run jobs execute nutrition-etl-job --project=ryftlab-prod --region=europe-west1 --wait \
  --args=--source,foundation,--full,--write,--foundation-sha256,<sha256 aus dem Dry-Run>
```

Das Protokoll nennt die verarbeitete Ausgabe (`source_release`). DuckDB filtert auf den gewählten USDA-Datentyp, bevor das Zeilenlimit greift, und verknüpft Lebensmittel mit den Nährwerten, Einheiten und Kategorien. Fehlt in einer älteren Ausgabe die Kategorietabelle, greift der Klassifikator auf den Namen zurück. ZIP und CSVs liegen pro Release ausschließlich in einem temporären Verzeichnis unter `/tmp`, das die CLI beim Verlassen entfernt. Der entpackte CSV-Umfang ist auf 192 MiB je Release begrenzt. [USDA-Releases](https://fdc.nal.usda.gov/download-datasets/)
- Die Validierung verlangt einen Namen und vollständige Makros. Für belegbar volumetrisch deklarierte OFF-Getränke bleibt die Bezugsmenge bei 100 mL. Der Import berechnet Ethanolgramm aus ABV mit 0,789 g/mL Ethanol. Angaben ohne eindeutige Bezugsmenge werden verworfen. Massensumme, Energiedeckel und Atwater-Abweichung werden geprüft (für BLS-Zeilen mit der Energieregel aus dem BLS-Abschnitt). Bekannter Alkohol und ein Ballaststoffanteil ab 15 g je Bezugsmenge können die Atwater-Prüfung mit Warnung passieren. Natrium und Koffein werden in Milligramm gespeichert. EPA, DHA, `omega_3` und zugesetzter Zucker verwenden die registrierte Einheit Gramm. Fehlende Nährwerte bleiben unbekannt. [OFF-Nährwertschema](https://openfoodfacts.github.io/documentation/docs/Product-Opener/schemas/schemas/product_nutrition/)
- Die AHEI-Kategorie wird pro Quelle in `nutrition.classifications` unter `ahei_category` gespeichert. Für geeignete einfache USDA-Grundnahrungsmittel und klar erkennbare Getränke ergänzt der Import `ryft_nutrition`-Werte für die Scoring-Engine. Die Anteile unbekannter Mischgerichte bleiben offen. Manuelle Klassifikationen behalten Vorrang.
- COPY schreibt in transaktionslokale, unprotokollierte PostgreSQL-TEMP-Tabellen. Der Merge verwaltet die Quellidentität über `(provider,external_id)`, behält bestehende Lebensmittel-UUIDs und bewahrt Mahlzeiten-Snapshots. Normalisierte Barcodes stehen für die Suche zur Verfügung. Mehrdeutige Produkte werden anhand der jeweiligen Quelle unterschieden. Ein Abbruch lässt abgeschlossene Batches stehen. Der erneute Lauf überspringt unveränderte Daten. Je Release meldet die CLI akzeptierte, abgelehnte, eingefügte, aktualisierte und unveränderte Zeilen sowie Konflikte, Dubletten und die Kategorieverteilung. Die Anzahl durch SQL-Quellfilter ausgeschlossener Zeilen ist in den Ablehnungszahlen nicht enthalten.
- Die Quellen behalten ihren Lizenznachweis. Für die Weitergabe des OFF-Bestands gelten die OFF-Lizenzanforderungen. USDA FDC veröffentlicht seine Daten unter CC0. [OFF-Lizenz](https://world.openfoodfacts.org/terms-of-use) · [USDA-Lizenz](https://fdc.nal.usda.gov/data-documentation.html)

## Optionale Embeddings

`embeddings.sql` als Schema-Admin nach den Go-Migrationen anwenden. Die Datenbank muss die pgvector-Erweiterung mit HNSW bereitstellen. Die Tabelle speichert 768-dimensionale Vektoren im Cosine-Index. Der Worker verarbeitet öffentliche, aktive Katalogeinträge und sendet den Namen und gegebenenfalls die Marke an die Embedding-API. Geänderte Namen oder Marken werden erneut verarbeitet. Unterbrochene Läufe setzen bei den fehlenden oder veralteten Vektoren fort. Die Go-API erhält Leserechte für aktuelle Vektoren. Eine Vektorsuche im Go-Endpunkt ist separat zu integrieren. [pgvector](https://github.com/pgvector/pgvector) · [Embedding-Modell](https://developers.openai.com/api/docs/models/text-embedding-3-small)

```bash
# DATABASE_URL vor dem DDL-Aufruf auf die gewünschte Datenbank mit Schema-Admin-Rechten setzen.
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f embeddings.sql
# DATABASE_URL danach auf den ETL-Login setzen.
python generate_embeddings.py
# OPENAI_API_KEY vor dem folgenden Aufruf sicher in der Shell-Umgebung setzen.
python generate_embeddings.py --limit 1000 --batch-size 500 --write
```

Der erste Python-Aufruf zählt ausstehende Einträge. Der zweite darf kostenpflichtige API-Anfragen senden. Mit `--all --write` wird der gesamte Rückstand verarbeitet. Der monatliche Cloud-Job führt den Worker nicht aus.

## Cloud Run Job

Für `ryftlab-prod` gilt die [Terraform-Rollout-Anleitung](../../infra/gcp/README.md#nutrition-on-cloud-run). **`deploy_job.sh` ist veraltet und nur für lokale bzw. separate Testprojekte gedacht (D474): kein zweiter Weg in die Produktion.** Es verweigert `ryftlab-prod`; der Produktionsjob gehört Terraform (`infra/gcp/nutrition.tf`), sein Image kommt aus `deploy.yml`.

Artifact Registry, Cloud Build, Cloud Run, Cloud Scheduler und Secret Manager müssen im Zielprojekt eingerichtet sein. Für den Socket-Pfad kommt die Cloud SQL Admin API hinzu. Das Cloud-Build-Konto benötigt Schreibrechte im Artifact-Registry-Repository. Das Jobkonto benötigt Zugriff auf das konfigurierte Secret. Das Deploy-Konto muss die beiden Service Accounts verwenden sowie den Job und seinen Scheduler-Eintrag verwalten können. Das Skript weist dem Scheduler-Konto `roles/run.invoker` am Job zu. [Cloud Run Jobs zeitgesteuert starten](https://docs.cloud.google.com/run/docs/execute/jobs-on-schedule)

Für Supabase `SUPABASE_POOLER_HOST` und `SUPABASE_PROJECT_REF` aus dem freigegebenen Testprojekt exportieren. Der Build liest die öffentliche CA aus `backend/certs/supabase-ca.crt`.

```bash
export GCP_PROJECT=my-staging-project GCP_REGION=europe-west1
export ARTIFACT_REPOSITORY=nutrition IMAGE_TAG="$(git rev-parse --short HEAD)-$(date -u +%Y%m%d%H%M%S)"
export JOB_SERVICE_ACCOUNT="nutrition-etl@$GCP_PROJECT.iam.gserviceaccount.com"
export SCHEDULER_SERVICE_ACCOUNT="nutrition-scheduler@$GCP_PROJECT.iam.gserviceaccount.com"
export DATABASE_URL_SECRET=nutrition-db-url:1
: "${SUPABASE_POOLER_HOST:?Test-Pooler exportieren}" "${SUPABASE_PROJECT_REF:?Testprojekt-Ref exportieren}"
bash deploy_job.sh --plan
```

Für Cloud SQL anstelle von `DATABASE_URL_SECRET` folgenden Block verwenden.

```bash
unset DATABASE_URL_SECRET
export INSTANCE_CONNECTION_NAME="$GCP_PROJECT:$GCP_REGION:my-instance"
export PGUSER=nutrition_etl_login PGDATABASE=ryft
export PGPASSWORD_SECRET=nutrition-db-password:1
bash deploy_job.sh --plan
```

Nach Prüfung von Zielprojekt, Datenbank und Secret-Version mit `bash deploy_job.sh --apply` bereitstellen. Das Skript konfiguriert `nutrition-etl-job` mit zwei vCPUs, 4 GiB RAM, einem Task, einem Retry und 1800 Sekunden Timeout je Versuch. Cloud Scheduler startet den Job standardmäßig am ersten Tag jedes Monats um 04:00 UTC mit den Standardargumenten `--source all --limit 10000` ohne `--write` (D318; begrenzt wie `nutrition.tf`, nie `--full`, D474): Der geplante Lauf ist ein Dry-Run, gibt je USDA-Art `sha256` und Zähler aus und schreibt nichts. Ein Schreiblauf ist immer ausdrücklich, je Quelle, mit `gcloud run jobs execute … --args=…` (ersetzt die Standardargumente) und den Digest-Flags des Dry-Runs (siehe „Schreiben nur gegen das geprüfte ZIP“); ohne `--foundation-sha256` bzw. `--sr-legacy-sha256` verweigert jeder USDA-Schreiblauf den Start, auch mit lokalem ZIP (D323). OFF wird damit nicht mehr monatlich geschrieben: Den OFF-Schreiblauf startet der Betreiber nach einem vollständigen Markt-Dry-Run ausdrücklich, als Katalog-Release mit der Revision und dem Input-Digest, die der Dry-Run unter `revision` und `input_sha256` ausgab (`--args=--source,off,--market,DE,--full,--off-revision,<sha>,--input-sha256,<input_sha256>,--write,--stage-only`; ohne `--off-revision` oder `--input-sha256` verweigert der Lauf den Start, D474; siehe `docs/OPERATIONS.md`, Nutrition catalog). `SCHEDULE`, `SCHEDULE_TIME_ZONE` und `SCHEDULER_REGION` sind optional. `--plan` gibt die Kommandos aus, ohne GCP zu kontaktieren.

Der Job benötigt kein persistentes Volume. Der DuckDB-Speicherpuffer ist standardmäßig auf 768 MB begrenzt. Python-Prozess, HTTP-Puffer, `/tmp` und DuckDB-Spills benötigen zusätzlichen Container-Speicher. Ein vollständiger Import kann erhebliche Datenbank- und Netzwerkressourcen belegen. Cloud Build, Registry, Scheduler, Job und Datenbank können Kosten verursachen. Dauer und Ressourcenbedarf eines vollständigen Laufs sollten in Staging gemessen werden. [Cloud Run Preise](https://cloud.google.com/run/pricing) · [Cloud Scheduler Preise](https://cloud.google.com/scheduler/pricing)

## OFF Deutschland: Bericht und Messung

`off_de_report.py` beantwortet vor einem OFF-Import für Deutschland zwei Fragen: Was käme an, und was kostet es an Platz und Antwortzeit? Das Skript importiert nichts in einen echten Katalog. Es nutzt die Module der Pipeline (`off_projection`, `transform.off_food`, `transform.gtin`, `import_pg.load_batch`) und weicht damit nicht von ihr ab.

**Deutschland heißt Verkaufsland.** Gezählt werden Zeilen, deren `countries_tags` `en:germany` enthält, nicht Barcodes mit dem GS1-Präfix 400 bis 440. Das Präfix nennt nur den Ort der GTIN-Vergabe. Zur Information zählt der Bericht, wie viele deutsche Zeilen ein solches Präfix tragen (`german_prefix_400_440`). Über die ganze Datei zählt er unter `whole_file` außerdem, wie viele Präfix-Zeilen nicht in Deutschland verkauft werden und wie viele deutsche Zeilen kein deutsches Präfix haben.

**Feste Revision.** `--revision <sha>` (40 Hexzeichen) liest `resolve/<sha>/food.parquet`. Ohne die Option löst `download.resolve_off` die unveränderliche Revision einmal auf und gibt sie auf stderr aus, alle Lesezugriffe nutzen dann diese URL. Die Revision steht im JSON (`revision`). `measure` übernimmt sie aus dem Bericht und bricht ab, wenn es eine andere Quelle lesen würde. `--off-parquet` liest eine lokale Datei (Tests), ohne Netzwerk.

```bash
cd scripts/etl
python off_de_report.py report --limit 20000              # Stichprobe: die ersten 20.000 deutschen Zeilen
python off_de_report.py report --full --out /tmp/de.json  # alle deutschen Zeilen (HTTP-Range-Requests)
```

**Der Bericht** (ein JSON-Objekt) enthält:
- `rows_in`, `accepted`, `rejected` und `reject_reasons`. Das sind die Codes des Transforms (`invalid_barcode_checksum`, `unverified_100g_basis`, …) und die Zeilen, die der SQL-Vorfilter von `off_rows` verwirft: `prefilter_no_code`, `prefilter_bad_length` (nicht 8 bis 14 Zeichen), `prefilter_non_digit`, `prefilter_obsolete`. Es gilt `accepted + rejected = rows_in`. `invalid_barcode_checksum_detail` teilt die Prüfziffernfehler auf (`check_digit`, `not_a_gtin_length` für 9 bis 11 Ziffern, `all_zeros`).
- `duplicate_gtins`: Wie viele normalisierte GTIN-14 mehrere Zeilen oder mehrere Codes haben (mehrere Codes ergeben beim Barcode-Lookup mehrere Treffer). Dazu kommen die 20 häufigsten mit ihrer Zeilenzahl.
- `private_label`: Anzahl und Anteil der angenommenen Zeilen, bei denen eine der Marken in `PRIVATE_LABELS` steht (Handelsmarken von REWE, EDEKA, Lidl, Kaufland, ALDI, dm und anderen). Die Liste ist eine Heuristik, sie steht mit Begründung in der Datei. Alnatura zählt bewusst nicht dazu.
- `variants`: Produktgruppen mit derselben normalisierten Marke und demselben Namensstamm, die sich nur durch Fettstufe (`3,5 % Fett`, `light`, `fettarm`, `Halbfett`), Zuckerfreiheit (`zuckerfrei`, `ohne Zucker`, `zero`) oder Packungsgröße (`product_quantity` mit Einheit, sonst `quantity`, sonst eine Menge im Namen) unterscheiden. Gezählt wird je Dimension. Auch das ist eine Heuristik.
- `leading_zeros`: der Parquet-Typ von `code` (`VARCHAR`, also Text), die Zahl der Codes mit führender Null, die Zahl der Codes, die als Ganzzahl Stellen verlören, und die Prüfung, dass `transform.gtin` jeden Code unverändert als Ende der GTIN-14 behält (`gtin_violations` muss 0 sein).

Ausgegeben werden nur Zahlen und GTINs, keine Produktnamen. `measure` nennt zusätzlich das häufige Suchwort, das es für die Latenzprobe nutzt.

**Messung** (`measure`) läuft nur gegen eine entbehrliche Datenbank auf `localhost`. Ohne `--throwaway-db`, mit einem entfernten Host oder auf Cloud Run bricht sie ab. Sie schreibt die ersten `--rows` deutschen Zeilen über `load_batch` als `ryft_nutrition_etl`, also über denselben Weg wie `run_etl.py --write`. Davor und danach misst sie `pg_total_relation_size` und `pg_indexes_size` je Tabelle in `nutrition`, `pg_database_size`, die erzeugten WAL-Bytes (Differenz von `pg_current_wal_lsn()`) und die Temp-Bytes (Differenz von `pg_stat_database.temp_bytes`). Daraus rechnet sie die Bytes je geschriebenem Lebensmittel und projiziert sie auf `accepted` des Berichts. Dem Spitzenbedarf (WAL plus Temp je Batch plus Staging-Tabelle) stellt sie 8 GiB Datenbankplatte gegenüber, die Rechnung steht unter `projection.arithmetic`. WAL zählt dabei voll, so als würde kein Segment während des Imports wiederverwendet. `pg_stat_database.temp_bytes` zählt nur Spill-Dateien von Sortierungen und Hashes, nicht den Speicher der TEMP-Tabelle `etl_batch`, in die COPY je Batch schreibt (sie entfällt beim Commit). Diesen Anteil schätzt die Messung als Bytes je Lebensmittel mal die Zahl der Lebensmittel im größten Batch (`staging_table_bytes_estimate`) und rechnet ihn zum Spitzenbedarf. Danach misst sie mit `EXPLAIN (ANALYZE, FORMAT JSON)` p50 und p95 über 40 Läufe (ein Aufwärmlauf wird verworfen) für den Barcode-Lookup des Stores (eine GTIN aus dem Batch und eine unbekannte) und für `nutrition.search_foods_v2` mit einer selektiven und einer breiten Anfrage. Gemessen wird wie in `nutrition_performance_test.go`: mit einem Testkonto in `users` und `ryft.nutrition_user`, als `ryft_api` und für die innere Abfrage der Funktion als Owner. Das JSON nennt die verwendeten Indizes.

```bash
python off_de_report.py measure --report /tmp/de.json --rows 20000 --throwaway-db \
  --dsn postgres://postgres:pw@localhost:5432/postgres
```

**Workflow.** `.github/workflows/nutrition-de-report.yml` läuft bei Pull Requests, die das Skript, seinen Test, den Importpfad (`extract.py`, `transform.py`, `import_pg.py`, `merge_catalog.sql`, `requirements.txt`) oder die Migrationen ändern, und manuell (`gh workflow run nutrition-de-report.yml -f revision=<sha> -f limit=20000`). Er migriert zwei frische Datenbanken im Postgres-17-Service des Jobs, eine für den Fixture-Test von `tests/test_off_de_report.py` (ein übersprungener Test lässt den Schritt scheitern; in `ci.yml` wird die Messung mangels `RYFT_DE_REPORT_TEST_DSN` übersprungen) und eine für die Messung. Ein Pull Request führt nur diese Tests aus, ohne Netzwerk. Nur der manuelle Lauf führt den vollständigen deutschen Dry-Run (höchstens 60 Minuten) und den gemessenen Batch aus. Beide JSON-Dateien landen in der Job-Zusammenfassung und im Artefakt `off-de-report`. Der Workflow braucht keine Secrets und erreicht keine Produktion.

## OFF market runs, retirement, review queue and provenance (D474, migration 0129)

*This section is in English.*

**Selecting a market.** `--source off --market DE` reads the rows whose `countries_tags` contain `en:germany`
(`off_market.MARKET_TAGS`: DE, AT, CH, EU). The GS1 prefix of a barcode is never used: it names where the GTIN was
issued, not where the product is sold. This is the same selection that `off_de_report.py` counts, and the shared
helpers live in `off_market.py`. DuckDB reads only the projected columns (`extract.OFF_REQUIRED` + `OFF_OPTIONAL`,
built by `extract.off_select`). A missing optional column is selected as `NULL`, never `*`. Without `--market` an OFF
run selects every market in `MARKET_TAGS`, as it did before.

**A pinned revision.** `--off-revision <40 hex>` reads `resolve/<sha>/food.parquet` and asks nothing about the latest
revision. An OFF `--write` is refused before anything connects unless it names `--off-revision` (or a local
`--off-parquet`, whose version is its sha256). The usual flow is a dry run, then noting `revision`, then the write
with `--off-revision <that sha>`. `--off-revision` and `--off-parquet` are exclusive. The dataset version is
`py-etl4:off:off2:<revision>`. `off2` is the transform version of this change, so every OFF row is `updated` once
when it ships (the new fields change the checksum). After that a rerun reports `unchanged`.

```bash
python run_etl.py --source off --market DE --limit 5000            # bounded dry run, prints revision
python run_etl.py --source off --market DE --off-revision <sha> --full   # complete dry run, prints input_sha256
python run_etl.py --source off --market DE --off-revision <sha> --input-sha256 <input_sha256> --full --write
```

**The dry-run summary.** The `off` line adds `revision`, `market`, `scope` (`complete` without `--limit`, else
`partial`), `retirement` (what was retired, or why nothing was, always with the share guard: `max_share`,
`share_of` and `rejected_in_input`), `rejected_present` (rows read in the market but rejected), `review_queue` (rows
queued for review),
`reject_reasons` (counts per reason code) and `accepted_split`. That last one is a heuristic split of the accepted rows into
`private_label` (any brand on `PRIVATE_LABELS`), `brand`, `no_brand`, and `drinks` (a 100 ml reference; it overlaps
the other three), plus `by_private_label`. A write also prints `run_id`.

**Market-scoped retirement.** It happens only after a complete (`--full`), written market run that accepted rows.
Each batch tells the database which OFF rows it accepted (`nutrition.etl_mark_seen`) and which it read but rejected
(`nutrition.etl_mark_rejected`). Then `nutrition.etl_retire_unseen` takes the market away from every public, active
food whose sources are all OFF and that this run did not accept, and deletes that market's barcode rows. Each
retirement records its reason: `rejected` (the run read the product but its label was contradictory or incomplete:
such data never stays in the catalog) or `not_sold` (the run did not read it). A food left with no market becomes
`inactive`. Nothing is deleted: the food, its
sources, names and nutrients stay, and meal items keep their `food_id` and stored copies. Other providers, foods
with any non-OFF source and custom foods are outside the functions' predicates. The ETL role has no UPDATE on
`foods.status`: only these SECURITY DEFINER functions change it. A partial (`--limit`) run, a dry run and a run
without `--market` retire nothing. The share guard (`--max-retire-share`, default 0.2, at most 0.5; the function
refuses a larger share whoever calls it) makes the function refuse, changing nothing, when more than that share of
the market's in-scope foods would go, rejected and not sold together. The run then fails with `retirement refused`
and the message names both counts. A dry run prints the guard and the rejected rows of its input. With
`DATABASE_URL` set, the dry run's comparison (below) also reads the catalog and lists the foods not sold as
`deactivated`, or as `held_back` with `retire_refused` when the guard would refuse. The write reports
`rejected_foods` and `not_sold_foods` from the database. Every retirement is
recorded (`nutrition.market_retirements`), so a product that appears again in any later run of that market gets the
market and its barcode rows back (`restored` in the summary). It becomes active again only if it is OFF-only, has a
market again and a retirement (of any market: DE, then AT, then DE again) is what made it inactive. A food made
inactive any other way, for example by hand, stays inactive. Unscoped OFF runs (no `--market`) neither retire nor
restore.

**Markets on update.** An update never takes a market away: the food keeps its stored markets and the source keeps
its barcode rows' markets; only the retirement above removes one. A market run adds its own market only, so a DE
run (partial or complete) neither adds nor removes AT or CH, whatever the country tags say. A run without a market
(BLS, USDA, OFF without `--market`) adds the tagged markets, except one a retirement took from that source.

**Barcode conflicts.** The same GTIN from two OFF codes (for example a UPC-12 and its EAN-13) is two foods, never
merged. After each merge, `nutrition.etl_refresh_barcode_conflicts` marks every public barcode row of a GTIN with
more than one active food in the same market as `validation_status='conflict'` (else `valid`). The same GTIN on one
product in DE and another in AT is no conflict. The API's lookup returns every match with
`conflicted=true`. GTIN-8/12/13/14 rules are the same in Python (`transform.gtin_check`) and Go
(`nutrition.CheckGTIN`), and both read `tests/gtin_cases.json`.

**Quality rules for OFF.** These are pure functions in `transform.py`, tested in `tests/test_quality.py`.
- Captured: name, brand, variant (`fat_3.5`, `light`, `reduced_fat`, `half_fat`, `sugar_free`), pack size
  (`package_quantity` in g or ml), nutrients, reference amount and unit.
- Forms stay apart (`food_form` from whole words of the name: raw, cooked, dried, prepared, frozen, fried, baked;
  the brand's words in the name are not read).
- An unknown nutrient stays absent: a missing fat gives no row and is never stored as 0.
- g and ml convert only with evidence, and only for drinks (a 100 ml basis or a drink tag): a label that states both
  mass and volume of the pack, density 0.2 to 3.0 g/ml. A quantity text naming what a pack makes or is for
  (`ergibt`, `für`, `makes`, `zubereitet`) or a multipack (`6 x 1 l`) is no evidence. For an OFF-only food the merge
  takes each release's value, so a wrong density is replaced or cleared; any other food keeps a density it has.
- `nutrition_data_per=100ml` means `reference_unit=ml` unless the pack is sold by mass. `100g` on a pack sold by
  volume counts as ml only for a known drink.

Contradictions go to the review queue with a reason code: `atwater_deviation`, `macro_mass_exceeds_105_g`,
`energy_exceeds_950_kcal`, `conflicting_macros`, `unverified_100g_basis`, `sugars_exceed_carbohydrates`,
`saturated_fat_exceeds_fat` or `energy_kj_kcal_mismatch`. Rows that are only incomplete (for example
`missing_or_invalid_macro`, or `no_nutrition_data` for a product without any values) are counted and not queued.

**Review queue.** `nutrition.import_review` holds one row per (provider, external ID, reason) with the revision, the
run, first and last seen, and the label's minimal fields (name, brand, basis columns, key values per 100 g/ml). It
holds catalog data only and no account data. The ETL writes it, and `ryft_api` has no privilege on it. A later
revision with the same reason updates the row. Each OFF promote purges the provider's rows not seen for 90 days
(`nutrition.etl_purge_reviews`, 0130; it refuses a window under 30 days).

**Catalog releases (D474, 0130).** An OFF market write (`--source off --market <M> --full --off-revision <rev>
--input-sha256 <sha> --write`) stages its rows by release in `nutrition.catalog_release_rows` (the codes it read but
rejected in `catalog_release_rejected`, so the promotion's `etl_mark_rejected` retires them as `rejected`), validates
every batch, and promotes the release in one transaction (`release.py`). It is the only OFF write: an OFF `--write`
without `--market`, and any `--source all --write`, is refused. A market's first promotion needs
`--first-release-backup <backup ID or PITR timestamp>` (there is no release to roll back to yet). `--stage-only`,
`--incremental` (an incremental release: only new and changed products reach the catalog, nothing is retired; with a
market write and with `--promote` of such a release), `--new-release`, `--promote`, `--rollback`, `--status`, resume,
the lock and the optional extract storage (`catalog_storage.py`,
`RYFT_ETL_STORAGE`, off by default) are in
[OPERATIONS.md → Nutrition catalog: import, release, rollback](../../docs/OPERATIONS.md#nutrition-catalog-import-release-rollback).

**Provenance.** Each `food_sources` row records `provider`, `external_id`, `revision` (the OFF commit, the USDA
ZIP's digest or the BLS input digest), `license_identifier`, `attribution` and `modifications`, our changes from a
closed vocabulary (`transform.MODIFICATIONS`): `units_normalized`, `energy_kcal_from_kj`, `sodium_from_salt`,
`ethanol_from_abv`, `curated_staple`, `curated_aliases`, `portion_labels`, `bls_energy_rule`, `form_from_name`,
`variant_from_name`, `density_from_label`. Rows written before 0129 get `revision` from their dataset version the
next time a run meets them.

**Public export.** `nutrition.public_catalog_export` is the supported export path. As the ETL role:

```sql
COPY (SELECT * FROM nutrition.public_catalog_export WHERE provider = 'off') TO STDOUT WITH (FORMAT csv, HEADER);
```

It holds one row per public food and source: names, nutrients, GTINs, markets, pack, variant and the provenance
above. It excludes by construction: custom and recipe foods (any `owner_user_id`), user and operator sources,
inactive foods, rows without an `attribution`, sources without a redistribution licence (only `ODbL-1.0`, `CC0-1.0`
and `CC-BY-4.0` pass), any food that also has a source which is not exportable (its food-level fields would not be
the exported source's alone), and every table it does not name (meals, favorites, submissions, accounts, the review
queue). The view runs with the caller's rights (`security_invoker`, `security_barrier`), so the ETL role's own
row-level security applies as well. Only `ryft_nutrition_etl` may read it. An OFF export is under ODbL (attribution, share-alike) and a BLS export needs the BLS citation. Both are in
the rows' `attribution`.

## Quality metrics

*This section is in English.*

`catalog_metrics.py report` writes the catalog's quality metrics as one JSON (`ryft.catalog_metrics.v1`) and a
Markdown summary. It reads one snapshot in a `REPEATABLE READ, READ ONLY` transaction with a statement timeout, as
`ryft_nutrition_etl` (`--role`; the session switches to it, so the ETL role's grants and row-level security apply),
and writes nothing.

```bash
python catalog_metrics.py report --market DE --json metrics.json --markdown metrics.md \
  [--with-latency] [--previous last-month.json]     # --dsn or RYFT_CATALOG_METRICS_DSN
```

| Metric | Source | When it is not measured |
| --- | --- | --- |
| Active foods, per provider | active public foods; per `food_sources.provider` (a food with two providers counts under each) | – |
| Unique barcodes | distinct GTIN of active public foods, all markets and the market | – |
| Products in the market | active public foods whose `markets` contain it | – |
| New / updated in the last release | `catalog_releases.counts` of the market's active OFF release (`merge.inserted`, `merge.updated`) | n/a without the table (before 0130) or an active release |
| Complete core nutrients | share of active foods with a value for energy (kcal), protein, fat and carbohydrate (`carbohydrates` or `carbohydrates_total`); also per nutrient. An unknown value has no row and never counts as 0 | – |
| Ambiguous barcodes | share of GTINs with a `validation_status = 'conflict'` row; open conflicts as GTIN × market | – |
| Unknown barcode lookups (share) | none: 0131 stores misses only, no total lookup count | always "not measured" |
| Unknown barcodes (catalog gaps) | only `nutrition.etl_catalog_gaps(5)` (0131; the ETL role's one read, k ≥ 5, the last three calendar months, all markets): the number of GTINs it lists per accounts bucket (`5-9` … `500+`), aggregated in the statement, never a GTIN; never the table `nutrition.catalog_gaps`. 0 listed: the counter is off or no GTIN reached k | n/a without the function (before 0131) or not readable |
| Open review rows | `nutrition.import_review` rows without a released accept or reject in `nutrition.review_decisions` for their kind (`nutrition.etl_review_kind(reason)`), product and revision: the predicate of `nutrition.food_open_issues`, word for word (a held or unreleased decision leaves a row open). Open and all rows per provider, kind and reason, aggregated in the statement, never an external ID (stale rows are purged by each OFF promote, 0130) | n/a without `import_review`, `review_decisions` or `etl_review_kind` (before 0129) or not readable |
| Search speed | `--with-latency`: warm mean and p95 of `nutrition.search_foods_v2` over 4 fixed terms × 20 runs, as `ryft_api` in the store's transaction (`catalog_probe.timed`) | without the flag, or when the session cannot become `ryft_api` (an ETL login cannot) |
| Storage | `pg_total_relation_size` of every `nutrition` table, `pg_database_size` | a refused size is named, never 0 |
| Growth | per month from the promoted releases (new, updated, retired, net); per 30 days against `--previous` (an earlier report of this tool, same market) | no history; reports less than a day apart |

A query the role may not run is reported as not readable (with its SQLSTATE) and the other metrics still run; a
statement timeout fails the report. Output holds counts, shares, sizes, times, reason codes and release IDs: no
product name, no GTIN, no account data.

**The job.** `.github/workflows/nutrition-de-report.yml` runs it in two places, never on a schedule and never
against production: at the end of `catalog-at-size` (the catalog at full size, with `--with-latency`; `metrics.json`
and `metrics.md` in the `catalog-at-size` artifact and the job summary), and in the job `metrics` (dispatch with
`mode=metrics`, or a pull request that changes the workflow or the script): a throwaway database with BLS written,
one report with latency and one against it with `--previous` (artifact `catalog-metrics`).

```bash
gh workflow run nutrition-de-report.yml -f mode=metrics
```

Tests: `tests/test_catalog_metrics.py` (standard library, a fake row source; no database).

## Import comparison, change history and review (D474, migration 0129)

*This section is in English.*

**The comparison.** Every write, and every dry run with `DATABASE_URL` set, compares the source with the catalog
before anything is written (`comparison.py`). It only reads: a dry run uses a session whose transactions are all
read-only, and a write reads inside read-only transactions before each batch's merge. Each food falls into one class:

| Class | Meaning |
|---|---|
| `added` | not in the catalog: the merge inserts it under its stable ID (`identity.food_uuid`) |
| `updated` | other content: `parts` says what changed (`nutrients`, `pack_size`, `variant`, `form`, `name`, `brand`, `markets`, or `other`; `formulation` is reserved) |
| `unchanged` | same checksum: nothing is written, except a provenance backfill (`provenance_backfill`) or a market restore (`restore_market`) |
| `held_back` | read but not applied: `rejected:<reason>` or `skipped` from the transform, `review_rejected` (a released reject), `needs_review:<kcal\|basis\|pack_size\|variant\|form>`, `stale_revision`, `id_occupied`, `retire_refused`, and for BLS and USDA `not_in_source` |
| `deactivated` | an OFF food of the market that a complete market run did not accept: the retirement takes the market (`not_sold` or `rejected:<reason>`) |

BLS and USDA never deactivate. A row that is missing from the source, or rejected by today's rules, is `held_back`
and stays as it is (H764400 is the example: `docs/work/2026-12-28-food-catalog-de/report-phase2.md`). A GTIN shared
with another active product is flagged `gtin_conflict` on its `added` or `updated` item and written anyway, since
D474 point 5 keeps both products and marks the barcode rows. An OFF update of the same transform is held for review
(`needs_review:…`, reason `change_needs_review` in `nutrition.import_review`) in these cases: kcal per 100 moves by
more than 30 % and more than 20 kcal, the basis moves between g and ml, or a pack size, variant or form that both
sides state differs. It is not merged until a released `accept` names that revision.

Each source line of the report gains `comparison`, one JSON summary per source and market:

```json
{"provider": "off", "market": "DE", "complete": true,
 "counts": {"added": 812, "updated": 1904, "unchanged": 161220, "held_back": 37, "deactivated": 41},
 "duplicates": 3,
 "reasons": {"added": {"gtin_conflict": 2}, "held_back": {"needs_review:kcal": 9, "rejected:atwater_deviation": 21,
             "review_rejected": 1, "stale_revision": 6}, "deactivated": {"not_sold": 38, "rejected:atwater_deviation": 3}},
 "parts": {"nutrients": 1210, "pack_size": 402, "name": 388, "brand": 97, "markets": 64},
 "new_brands": 57, "new_private_labels": 1, "new_private_label_keys": ["k-classic"],
 "retirement": {"active_foods": 163150, "unseen_foods": 41, "max_share": 0.2, "refused": false}}
```

`--compare-out <file.jsonl>` writes one line per food after each source's line: `provider`, `market`,
`external_id`, `stable_id`, `class`, `parts`, `reasons`, `in_catalog`. The keys are sorted, and the lines are sorted
by external ID, so two runs against the same catalog give identical files (`tests/test_comparison.py`). A run
without a database refuses `--compare-out`. The entry point for a release path is
`comparison.compare_release(conn, provider, market, foods, complete) -> Comparison`, which offers `summary()`,
`lines()`, `write_jsonl()` and `changed()`.

**Change history.** The merge writes `nutrition.food_changes`: one row per updated source and dataset version, with
the food, the market of the run, the revision before and after, the parts, and old and new values for pack size,
variant and kcal per 100 (each only when that part changed). A rerun adds nothing. The table holds catalog data only.
The ETL role may read and insert, and the API role has no privilege.

**Review.** `review.py` is the review process, run as the ETL role:

```bash
python review.py list [--kind KIND ...] [--limit 50] [--all] [--releases 3]
python review.py show off 4001234567890
python review.py decide off 4001234567890 [--kind KIND] --decision accept|reject|hold --note "label photo checked"
python review.py release            # dry run: what would be released
python review.py release --apply    # one transaction under the import lock
```

The kinds are:
- `contradictory`: a queued contradiction.
- `gtin_conflict`: barcode rows in `conflict`.
- `implausible_kcal`: over 900 kcal per 100, or a queued `energy_exceeds_950_kcal`.
- `reference_amount`: no 100 g or ml basis, a basis against the pack unit, or `unverified_100g_basis`.
- `changed_product`: a held change.
- `outdated`: not seen in the provider's newest N revisions.
- `missing_variant`: same brand and base name, where one member lacks the variant or pack size the others state.
- `duplicate`: same brand, name, variant and pack under several sources.

Decisions are stored in `nutrition.review_decisions`, one per kind and product. Each holds the revision, the
decision, a note (1 to 500 characters, no `@`, no personal data) and the time it was decided and released. No
operator identity is stored. `decide` changes no catalog row. `release --apply` works as follows:
- A reject inactivates a public food whose sources are all OFF, USDA or BLS, and refreshes its GTINs. A later run
  holds the product back (`review_rejected`), and a returning product never reactivates it.
- An accept of a `changed_product` lets the next run apply that revision.
- `hold` stays open.

**Never verified while unresolved.** A food (or a nutrient value) cannot be set to `quality='verified'` while it has
an open barcode conflict, a review row without a released decision for its revision, or a held or unreleased
decision. Triggers refuse it (SQLSTATE 23514), whoever writes. A conflict or review row that opens later sets a
verified food back to `source_reported`. `nutrition.food_open_issues(food)` is the one definition.

**New brands and private labels.** For OFF, the summary counts the brands among `added` foods that no public OFF
food has yet (`new_brands`), and the private labels among them (`new_private_labels`, keys from
`off_market.PRIVATE_LABELS`).

**Conditions, tested against PostgreSQL** (`tests/test_conditions.py`, CI's ETL step):
- Stable food IDs across a re-import.
- Favourites, saved portions and meal-item nutrient snapshots survive an update and a retirement.
- Private foods are untouched and never matched.
- A DE partial run leaves AT as it is.
- Every changed catalog row is in the comparison (a before and after snapshot).
- The review release and the verified guard.
