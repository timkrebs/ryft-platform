package waitlistmail

import (
	"html/template"
	"strings"
)

// Review drafts. Keep this copy behind the waitlist gates until owner approval.
type copyText struct {
	Subject, Intro, Action, Note, Remove string
}

var confirmation = map[string]copyText{
	"en": {
		Subject: "Confirm your email for the RYFT beta",
		Intro:   "Confirm your address to get one email when the public beta opens. No newsletter.",
		Action:  "Confirm email",
		Note:    "The link expires in 24 hours. If you didn’t request this, you can ignore this email.",
		Remove:  "Leave the waitlist",
	},
	"de": {
		Subject: "Bestätige deine E-Mail-Adresse für die RYFT-Beta",
		Intro:   "Bestätige deine Adresse, damit wir dir einmal schreiben, wenn die öffentliche Beta startet. Kein Newsletter.",
		Action:  "E-Mail-Adresse bestätigen",
		Note:    "Der Link ist 24 Stunden gültig. Wenn du dich nicht angemeldet hast, kannst du diese E-Mail ignorieren.",
		Remove:  "Von der Warteliste abmelden",
	},
}

var launch = map[string]copyText{
	"en": {
		Subject: "The RYFT public beta is open",
		Intro:   "Open TestFlight on your iPhone to see if a place is available.",
		Action:  "Open in TestFlight",
		Note:    "You asked us to let you know when the beta opened. This is the only update we’ll send.",
	},
	"de": {
		Subject: "Die öffentliche RYFT-Beta ist da",
		Intro:   "Öffne TestFlight auf deinem iPhone, um zu sehen, ob noch ein Platz frei ist.",
		Action:  "In TestFlight öffnen",
		Note:    "Du wolltest zum Start der Beta Bescheid bekommen. Weitere E-Mails zur Warteliste bekommst du nicht.",
	},
}

type letter struct {
	copyText
	Lang, ActionURL, RemoveURL string
}

func (l letter) Signature() []string {
	director := "Managing director Tim Krebs"
	if l.Lang == "de" {
		director = "Geschäftsführer Tim Krebs"
	}
	return []string{
		"RYFT Lab UG (haftungsbeschränkt)",
		"Feldwieser Straße 52, 83236 Übersee",
		director,
		"Amtsgericht Traunstein · HRB 36005",
		"support@ryftlab.de",
	}
}

// Graph JSON takes a single body. Fall back before submission, never by resending.
func (l letter) body() (string, string) {
	var html strings.Builder
	if err := layout.Execute(&html, l); err != nil {
		return "Text", l.plain()
	}
	return "HTML", html.String()
}

func (l letter) plain() string {
	parts := []string{"RYFT", l.Subject, l.Intro, l.Action + "\n" + l.ActionURL, l.Note}
	if l.RemoveURL != "" {
		parts = append(parts, l.Remove+"\n"+l.RemoveURL)
	}
	parts = append(parts, strings.Join(l.Signature(), "\n"))
	return strings.Join(parts, "\n\n")
}

// Direction palette and live type. No remote assets, scripts or tracking.
var layout = template.Must(template.New("letter").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Subject}}</title>
</head>
<body style="margin:0;background:#f2f2f4;color:#151515">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" border="0" bgcolor="#f2f2f4">
<tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" border="0" style="max-width:560px;background:#ffffff;border-radius:24px">
<tr><td align="left" bgcolor="#151515" style="border-radius:24px 24px 0 0;padding:28px 7% 36px;color:#ffffff;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Arial,sans-serif">
<div style="font-size:21px;line-height:26px;font-weight:800;letter-spacing:-1px;color:#d1fa38">RYFT</div>
<h1 style="margin:40px 0 0;font-size:32px;line-height:1.13;font-weight:500;letter-spacing:-1px;overflow-wrap:anywhere">{{.Subject}}</h1>
</td></tr>
<tr><td align="left" style="padding:30px 7% 32px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Arial,sans-serif">
<p style="margin:0 0 24px;font-size:18px;line-height:1.5">{{.Intro}}</p>
<a href="{{.ActionURL}}" style="display:inline-block;background:#d1fa38;color:#151515;text-decoration:none;font-size:16px;font-weight:600;line-height:1.4;padding:15px 20px;border-radius:28px;text-align:center">{{.Action}}</a>
<p style="margin:32px 0 0;border-top:1px solid #e4e4e8;padding-top:20px;font-size:15px;line-height:1.5;color:#55555c">{{.Note}}</p>
{{if .RemoveURL}}<a href="{{.RemoveURL}}" style="display:inline-block;padding:16px 0 4px;color:#151515;font-size:15px;line-height:24px;text-decoration:underline">{{.Remove}}</a>{{end}}
<p style="margin:24px 0 0;font-size:13px;line-height:1.55;color:#55555c">{{range $i, $line := .Signature}}{{if $i}}<br>{{end}}{{$line}}{{end}}</p>
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>`))
