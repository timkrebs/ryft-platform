# Stichprobe im Supermarkt: `sample_check.py`

Ein Offline-Werkzeug für die Feldstichprobe von 300 Packungen in deutschen Supermärkten. Du erfasst die Packungen in
einer CSV-Datei, das Skript fragt den RYFT-Katalog nur lesend ab (Barcode, Suche, Detail; Markt `DE`, Sprache `de`)
und schreibt einen JSON-Bericht und eine kurze Zusammenfassung. Nur Python-Standardbibliothek, kein `pip install`.

## Im Laden erfassen

Pro Packung eine Zeile. Fotografiere bei Unsicherheit die Nährwerttabelle und den Barcode (die Fotos bleiben bei dir).

- **Barcode** (GTIN/EAN) Ziffer für Ziffer, **mit führenden Nullen**. Tabellenprogramme schneiden Nullen gern ab:
  die Spalte `gtin` als **Text** formatieren. Eine Zeile mit falscher Prüfziffer oder falscher Länge wird abgelehnt,
  nie aufgefüllt oder geraten.
- **Kette** und **Datum**.
- **Produktname** und **Marke** wie auf der Packung. Lose Ware ohne Marke (z. B. loser Brokkoli mit Waagen-Etikett):
  `brand` leer lassen.
- **Variante** genau wie gedruckt: Fettstufe, „zuckerfrei“, „light“, Packungsgröße.
- **Brennwert in kcal pro 100 g oder pro 100 ml** aus der Nährwerttabelle (nicht pro Portion, nicht kJ).

Keine personenbezogenen Daten: keine Namen, keine Fotos von Personen, keine Kassenbons, keine Kundenkarten- oder
Zahlungsdaten, keine Filialadressen über die Kette hinaus.

## Spalten

Erste Zeile ist genau dieser Kopf (Reihenfolge egal), UTF-8, Trennzeichen `,` (oder `--delimiter ";"` für eine
deutsche Excel-Ausgabe). Leere Zeilen und Zeilen, die mit `#` beginnen, werden übersprungen.

| Spalte | Inhalt | Regel |
| --- | --- | --- |
| `gtin` | Barcode als Text | 8, 12, 13 oder 14 Ziffern, GS1-Prüfziffer stimmt, nicht nur Nullen; führende Nullen zählen |
| `chain` | Kette | z. B. `Rewe`, `Edeka`, `Aldi Süd`, `Aldi Nord`, `Lidl`, `Kaufland`, `dm`; bekannte Ketten werden unabhängig von Groß-/Kleinschreibung einheitlich geschrieben, andere bleiben wie geschrieben (der Dry-Run listet sie zur Kontrolle) |
| `survey_date` | Erfassungsdatum | `YYYY-MM-DD`, nicht in der Zukunft |
| `product_name` | Produktname | Pflicht, bis 200 Zeichen |
| `brand` | Marke | leer für lose Ware ohne Marke; Marke + Name zusammen höchstens 100 Zeichen (Suchgrenze der API) |
| `variant` | Variante wie gedruckt | darf leer sein; mit Komma in Anführungszeichen: `"3,5 % Fett, 500 g"` |
| `kcal` | kcal laut Etikett | Zahl 0–900, Dezimalpunkt oder -komma, höchstens 2 Nachkommastellen |
| `reference_amount` | Bezugsmenge | immer `100` |
| `reference_unit` | Bezugseinheit | `g` oder `ml` |

Die Vorlage `sample_check.template.csv` enthält den Kopf und drei erfundene Beispielzeilen als `#`-Kommentar (sie
werden nie gelesen). Eine abgelehnte Zeile stoppt den echten Lauf, bevor eine Anfrage gesendet wird: korrigieren oder
löschen.

Taucht dieselbe GTIN mehrfach auf (andere Kette, anderer Tag), zählt sie einmal. Unterscheiden sich dabei `kcal`,
`reference_unit` oder `variant`, ist das ein **Erfassungskonflikt**: Er wird mit GTIN und Ketten gemeldet, nicht
abgefragt und nicht als Katalogfehler gezählt. Für Suche und Bericht gilt die erste Zeile einer GTIN.

## Ausführen

Die Datei mit echten Daten heißt `*.local.csv` und liegt außerhalb des Repositorys oder ist durch
`scripts/etl/.gitignore` (`*.local.csv`, `*.local.json`) ausgeschlossen. Nie committen. Das Skript verweigert
innerhalb eines Git-Repositorys jede Eingabe, die nicht auf `.local.csv` endet, und jeden Bericht, der nicht auf
`.local.json` endet (Ausnahme: die mitgelieferte Vorlage mit `--dry-run`).

```bash
cd scripts/etl
cp sample_check.template.csv ~/ryft-stichprobe/stichprobe-2027-01.local.csv   # ausfüllen

# 1. Nur prüfen, keine Netzwerkanfrage, kein Token nötig:
python3 sample_check.py ~/ryft-stichprobe/stichprobe-2027-01.local.csv --dry-run

# 2. Abfragen (Token nur über die Umgebung, nie als Argument):
read -rs RYFT_SAMPLE_TOKEN && export RYFT_SAMPLE_TOKEN
python3 sample_check.py ~/ryft-stichprobe/stichprobe-2027-01.local.csv \
  --api-url https://<API-Host> --out ~/ryft-stichprobe/bericht-2027-01.local.json
unset RYFT_SAMPLE_TOKEN
```

- `--api-url`: nur `https`; `http` nur für `localhost`, `127.0.0.1` und `[::1]` (lokaler Stack). Weiterleitungen werden
  abgelehnt, damit das Token nie an eine andere Adresse geht.
- `RYFT_SAMPLE_TOKEN`: das Bearer-Token eines Testkontos mit freigeschaltetem Nutrition-Katalog. Es wird nur im
  `Authorization`-Header gesendet, nie ausgegeben, nie in Fehlermeldungen oder im Bericht. Ein **frisches Konto ohne
  Tagebuch und Favoriten** nehmen: die Suche ordnet Favoriten und zuletzt genutzte Lebensmittel nach vorn, das würde
  die Top-5-Prüfung verfälschen.
- `--kcal-tolerance-pct` (Standard `5`): siehe Toleranz.
- Höflich zur API: höchstens 5 Anfragen pro Sekunde; bei `429`/`503` bis zu 4 Versuche, `Retry-After` wird
  eingehalten (über 60 s bricht der Lauf ab, statt kürzer zu warten). Pro GTIN 1 Barcode-, bis zu 1 Detail- und
  1 Suchanfrage, bei loser Ware bis zu 5 Detailanfragen: 300 Packungen dauern einige Minuten.
- Exit-Code `0` Bericht geschrieben, `2` Eingabe- oder Konfigurationsfehler (nichts gesendet), `3` API-Fehler
  (kein Bericht).

## Klassen

Pro GTIN genau eine:

- **`correct`**: genau ein Treffer, und sein Brennwert pro 100 g bzw. 100 ml (gleiche Bezugsmenge und -einheit) liegt
  innerhalb der Toleranz zum Etikett.
- **`ambiguous`**: mehr als ein Treffer (`conflicted`, ggf. `truncated`).
- **`unknown`**: kein Treffer.
- **`wrong`**: genau ein Treffer, aber der Brennwert liegt außerhalb der Toleranz (`kcal_out_of_tolerance`), die
  Bezugseinheit weicht ab, z. B. g statt ml (`reference_unit_mismatch`), der Katalog hat den Wert nur für eine andere
  Bezugsmenge (`reference_amount_differs`) oder gar keinen Brennwert (`no_energy`). **Jeder `wrong`-Treffer steht mit
  GTIN, Katalog-ID, Etikett- und Katalogwert in `wrong` im Bericht und als `WRONG`-Zeile in der Ausgabe**, nie nur als
  Zahl.

**Toleranz:** |Katalog − Etikett| ≤ max(5 % des Etikettwerts, 2 kcal). Das ist eine Prüfheuristik für diese
Stichprobe, **nicht die gesetzliche EU-Toleranz** für Nährwertangaben.

**Energie-Quote:** von den GTINs mit genau einem Treffer, deren Katalog einen Wert bei gleicher Bezugsmenge und
-einheit hat, der Anteil innerhalb der Toleranz.

**Name + Marke:** Das Skript sucht `Marke Produktname` (lose Ware: nur den Produktnamen). Markenware: Ist die
Katalog-ID des Barcodes (bei genau einem Treffer) unter den ersten 5? Lose Ware: Ist unter den ersten 5 ein
generisches Lebensmittel mit Brennwert innerhalb der Toleranz? Sonst `not_applicable`.

Alles gibt es gesamt und je Kette, nach GTIN dedupliziert: gesamt zählt eine GTIN einmal, je Kette einmal pro Kette,
in der sie erfasst wurde.

## Ziele

Die Ausgabe druckt sie als `TARGET … -> PASS/FAIL`, getrennt von den Messwerten; sie sind Ziele, keine Messung:

- mindestens 95 % `correct` gesamt,
- mindestens 90 % `correct` je Kette,
- 0 stille Falschtreffer: kein `wrong` (ein einzelner Treffer ohne Konflikthinweis, den die App so zeigen würde, mit
  falschem Brennwert).

## Datenschutz

- Die Stichprobe enthält keine personenbezogenen Daten (siehe oben). Die CSV mit echten Daten und der Bericht bleiben
  auf deinem Rechner (`*.local.csv`, `*.local.json`) und kommen nie ins Repository.
- Der Bericht enthält GTINs, Ketten, Datum (erstes/letztes), Klassen, Gründe, kcal-Werte und Katalog-IDs. Er enthält
  **nie** den gesendeten Suchtext (Produktname, Marke), das Token oder eine Konto-ID; die Ausgabe ebenso. Der Suchtext
  wird nirgends protokolliert, auch nicht als Hash.
- Fehlermeldungen nennen nur Methode, Route, HTTP-Status und die `code`/`request_id` der API.

## Tests

`tests/test_sample_check.py` läuft mit den übrigen ETL-Tests (`python -m unittest discover -s tests`) gegen einen
lokalen HTTP-Mock der drei Routen.
