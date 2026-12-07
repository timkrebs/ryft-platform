# Draft for the owner's privacy PR: meal recognition from a photo (D384; not published, lawyer to review)

Goes into the owner's privacy PR with a new `PRIVACY_POLICY_VERSION`, and that version into `model.NamesMealPhotoAI`.
Not in D2's PR.

## DE

**Mahlzeit per Foto erkennen (optional, nur mit Ihrer Einwilligung).** Wenn Sie diese Funktion nutzen und eingewilligt
haben, senden wir das Foto, das Sie aufnehmen oder auswählen, zusammen mit Ihrer Sprache und Ihrem Markt (z. B. „de“,
„DE“) an Anthropic PBC (USA). Anthropics Sprachmodell Claude schlägt vor, welche Lebensmittel und Getränke darauf zu
sehen sind und in welcher Menge. Vor dem Versand entfernen wir alle Metadaten des Fotos (z. B. Ort, Gerät, Zeitpunkt)
und verkleinern es. Ihr Name, Ihre E-Mail-Adresse, Ihre Konto-ID und andere RYFT-Daten werden nicht übermittelt. Wir
speichern das Foto nicht: Es wird nur im Arbeitsspeicher verarbeitet und ist nach der Antwort gelöscht. Der Vorschlag
(Lebensmittel, Mengen, Hinweise) wird höchstens 24 Stunden gespeichert, bis Sie ihn bestätigen oder verwerfen. Danach
bleibt für höchstens 7 Tage nur ein Eintrag ohne Inhalt. Erst Ihre Bestätigung legt eine Mahlzeit in Ihrem Tagebuch an.
Die Nährwerte berechnen wir dabei aus unserer Lebensmitteldatenbank, nie aus dem Modell.
Anthropic verarbeitet die Anfrage als unser Auftragsverarbeiter. Nach seinen Angaben speichert es Eingaben und Ausgaben
der API standardmäßig nicht und nutzt sie nicht zum Training. Inhalte, die gegen seine Nutzungsrichtlinien verstoßen
könnten, kann es bis zu 2 Jahre aufbewahren. Die Übermittlung in die USA stützt sich auf [Übermittlungsmechanismus, vom
Anwalt zu ergänzen]. Rechtsgrundlage ist Ihre ausdrückliche Einwilligung (Art. 9 Abs. 2 lit. a, Art. 6 Abs. 1 lit. a
DSGVO). Sie ist freiwillig, getrennt von der Einwilligung in die Verarbeitung Ihrer Gesundheitsdaten und vom KI-Coach,
und Sie können sie jederzeit unter Profil → Datenschutz widerrufen. Mit dem Widerruf löschen wir alle offenen Vorschläge.
Bereits bestätigte Mahlzeiten bleiben in Ihrem Tagebuch. Die Funktion steht nur Personen ab 18 Jahren zur Verfügung.
Fotografieren Sie bitte nur Ihr Essen, keine Personen oder Dokumente.

## EN

**Recognising a meal from a photo (optional, only with your consent).** If you use this feature and have consented, we
send the photo you take or choose, together with your language and market (for example "en", "DE"), to Anthropic PBC
(USA). Anthropic's language model Claude suggests which foods and drinks it shows and roughly how much. Before sending,
we remove all of the photo's metadata (such as location, device and time) and scale it down. Your name, e-mail address,
account ID and other RYFT data are not sent. We do not store the photo: it is processed in memory only and is gone once
the answer arrives. The suggestion (foods, amounts, hints) is stored for at most 24 hours, until you confirm or discard
it. After that, an entry without content remains for at most 7 days. Only your confirmation creates a meal in your
diary, and we calculate its nutrients from our food database, never from the model.
Anthropic processes the request as our processor. It states that by default it does not keep API inputs and outputs and
does not use them for training. It may keep content that could violate its usage policies for up to 2 years. The
transfer to the USA relies on [transfer mechanism, to be completed by counsel]. The legal basis is your explicit consent
(Art. 9(2)(a), Art. 6(1)(a) GDPR). It is voluntary and separate from your consent to processing your health data and
from the AI coach, and you can withdraw it at any time in Profile → Privacy. When you withdraw it, we delete every open
suggestion. Meals you already confirmed stay in your diary. The feature is available only to people aged 18 or over.
Please photograph only your food, not people or documents.
