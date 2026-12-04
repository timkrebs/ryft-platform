package model

import "time"

// The coach's daily note (D366, D367, D368; docs/COACH.md; docs/API.md -> Coach, the note, not served yet).
// Wire types only: no handler, store or rule uses them yet. Every field is always present on the wire (a nullable
// one is null, a list is []), so no tag has omitempty. Every string enum is open: a value a later server adds must
// not fail a client. The model writes, RYFT calculates: a segment is text or a reference, and a reference carries
// the platform's number.

// CoachPlus is CoachBrief.plus, the only part of the brief that depends on RYFT Plus (D366). The brief holds
// null while coach.enabled is off for the account and from every server before C2.
type CoachPlus struct {
	NoteState         string     `json:"note_state"`         // ready, pending, none, outdated, discarded, unavailable (open)
	UnavailableReason *string    `json:"unavailable_reason"` // non-null exactly when note_state is unavailable (open)
	Note              *CoachNote `json:"note"`               // non-null exactly when note_state is ready
}

// CoachNotePost is the optional body of POST /v1/coach/note (D366): the language to write in. A closed request enum
// (en, de); absent or null leaves the choice to the server (the newest device's locale, docs/COACH.md section 7).
type CoachNotePost struct {
	Language *string `json:"language"`
}

// CoachNote is one stored, resolved note: GET /v1/coach/notes and CoachPlus.note.
type CoachNote struct {
	ID          string             `json:"id"`           // uuid
	Day         string             `json:"day"`          // the local day it was written for, YYYY-MM-DD
	Kind        string             `json:"kind"`         // daily (open)
	Language    string             `json:"language"`     // en, de (open)
	Stance      string             `json:"stance"`       // the brief's stance the note was written for
	Segments    []CoachNoteSegment `json:"segments"`     // in order; concatenated they are the note
	GeneratedBy string             `json:"generated_by"` // ai (open; ryft is reserved for fixed standard texts)
	Model       *string            `json:"model"`        // the model whose text was kept; null unless generated_by is ai
	WrittenAt   time.Time          `json:"written_at"`
}

// CoachNoteSegment is a piece of a note: exactly one of Text and Ref is non-null; Value and Unit are non-null
// exactly when Ref is. A text segment never holds a digit.
type CoachNoteSegment struct {
	Text  *string  `json:"text"`
	Ref   *string  `json:"ref"`   // an opaque path into the model's input; the app never parses it
	Value *float64 `json:"value"` // the platform's number, in Unit
	Unit  *string  `json:"unit"`  // score, load_weekly, kcal_per_day, kcal_per_kg_ffm, strain, kcal, g, days, min (open)
}
