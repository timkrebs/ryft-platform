package main

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
)

// The fragment never enters an HTTP request. Opening a link, including a
// scanner executing this script, only enables a manual POST.
const listScript = `(()=>{const t=location.hash.slice(1);history.replaceState(null,"",location.pathname+location.search);if(/^[A-Za-z0-9_-]{43}$/.test(t)){document.querySelector("input").value=t;document.querySelector("button").disabled=false;document.querySelector("small").hidden=true}})()`

const listStyle = `*{box-sizing:border-box}body{margin:0;background:#111412;color:#f7f8f6;font:1rem/1.55 system-ui,sans-serif}main{width:min(90%,40rem);margin:auto;min-height:100svh;display:flex;flex-direction:column;justify-content:center;padding:3rem 0}header{font-weight:750;letter-spacing:.16em;color:#d4ff42}h1{font-size:clamp(2rem,7vw,4rem);line-height:1.04;font-weight:450;letter-spacing:-.04em;margin:3rem 0 .4rem;text-wrap:balance;overflow-wrap:anywhere}p,small{max-width:34rem;color:#cdd3cd}button{margin:1rem 0;border:0;border-radius:2rem;padding:1rem 1.6rem;background:#d4ff42;color:#111412;font:inherit;font-weight:650;cursor:pointer}button:disabled{opacity:.55;cursor:default}button:focus-visible{outline:3px solid white;outline-offset:5px}small{display:block}small[hidden]{display:none}`

var listHTML = template.Must(template.New("waitlist").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · RYFT</title><style>` + listStyle + `</style></head>
<body><main><header>RYFT</header><h1>{{.Title}}</h1><p>{{.Text}}</p>
{{if .Button}}<form method="post" action="/waitlist/{{.Action}}?lang={{.Lang}}" autocomplete="off">
<input type="hidden" name="token"><button disabled type="submit">{{.Button}}</button>
<small>{{if eq .Lang "de"}}Öffne den vollständigen Link aus deiner E-Mail mit aktiviertem JavaScript.{{else}}Open the complete link from your email with JavaScript enabled.{{end}}</small></form>
<script>` + listScript + `</script>{{end}}</main></body></html>`))

type listCopy struct{ Title, Text, Button string }

var listMessages = map[string]map[string]listCopy{
	"en": {
		"confirm":   {"One last step", "Confirm your email address to receive one message when the public iPhone beta opens.", "Confirm email"},
		"remove":    {"Leave the waitlist?", "We’ll delete your entry and stop the launch email if it hasn’t already been sent.", "Unsubscribe"},
		"confirmed": {"You’re on the list", "We’ll email you once when the public iPhone beta opens. Keep your confirmation email to unsubscribe.", ""},
		"removed":   {"Unsubscribed", "Any matching entry has been removed from the waitlist.", ""},
		"check":     {"Check your inbox", "Check your inbox and spam folder. Use the link in your first email within 24 hours. Already confirmed? You’re all set. If no email arrives, try signing up again in 24 hours and 15 minutes or contact support@ryftlab.de.", ""},
		"invalid":   {"Check your details", "Please use the form on the RYFT website or the complete link from your email.", ""},
		"expired":   {"Link no longer active", "This link has expired or has already been used. If you already confirmed, no further action is needed.", ""},
		"retry":     {"Please try again", "Wait a minute, then return to the form or reopen the link in your email.", ""},
		"closed":    {"The waitlist is closed", "Check the RYFT beta page for current availability.", ""},
	},
	"de": {
		"confirm":   {"Ein letzter Schritt", "Bestätige deine E-Mail-Adresse, damit wir dir einmalig zum Start der öffentlichen iPhone-Beta schreiben können.", "E-Mail bestätigen"},
		"remove":    {"Warteliste verlassen?", "Wir löschen deinen Eintrag. Falls die Startmail noch nicht unterwegs ist, erhältst du sie nicht mehr.", "Abmelden"},
		"confirmed": {"Du bist dabei", "Wir schreiben dir einmal zum Start der öffentlichen iPhone-Beta. Bewahre die Bestätigungsmail auf, damit du dich abmelden kannst.", ""},
		"removed":   {"Abgemeldet", "Ein passender Eintrag wurde aus der Warteliste entfernt.", ""},
		"check":     {"Schau in dein Postfach", "Prüfe auch den Spamordner. Bestätige deine Adresse innerhalb von 24 Stunden über den Link in der ersten E-Mail. Schon bestätigt? Dann ist alles erledigt. Falls keine E-Mail ankommt, melde dich in 24 Stunden und 15 Minuten erneut an oder schreibe an support@ryftlab.de.", ""},
		"invalid":   {"Prüfe deine Angaben", "Nutze bitte das Formular auf der RYFT-Website oder den vollständigen Link aus deiner E-Mail.", ""},
		"expired":   {"Link nicht mehr gültig", "Der Link ist abgelaufen oder wurde schon verwendet. Hast du bereits bestätigt, musst du nichts weiter tun.", ""},
		"retry":     {"Versuche es erneut", "Warte eine Minute und öffne dann das Formular oder den Link in deiner E-Mail erneut.", ""},
		"closed":    {"Die Warteliste ist geschlossen", "Auf der Beta-Seite von RYFT findest du den aktuellen Stand.", ""},
	},
}

func listHash(content string) string {
	digest := sha256.Sum256([]byte(content))
	return "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
}

func listPage(out http.ResponseWriter, lang, action string, status int) {
	msg := listMessages[lang][action]
	h := out.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	policy := "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; style-src " + listHash(listStyle)
	if msg.Button != "" {
		// no-referrer can produce a null Origin on a native POST.
		h.Set("Referrer-Policy", "strict-origin")
		policy += "; form-action 'self'; script-src " + listHash(listScript)
	} else {
		policy += "; form-action 'none'"
	}
	h.Set("Content-Security-Policy", policy)
	out.WriteHeader(status)
	_ = listHTML.Execute(out, struct {
		Lang, Action string
		listCopy
	}{lang, action, msg})
}
