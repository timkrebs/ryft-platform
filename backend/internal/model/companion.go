package model

import "github.com/google/uuid"

// FlagCompanion controls the account preference pilot.
const FlagCompanion = "app.companion"

// CompanionPreference is the owner-visible selection, including the initial unchosen state.
type CompanionPreference struct {
	Kind     string `json:"kind"`
	Mode     string `json:"mode"`
	Motion   bool   `json:"motion"`
	Revision int64  `json:"revision"`
}

// CompanionPut requires a fresh request ID and the revision seen by the user.
type CompanionPut struct {
	Kind      *string   `json:"kind"`
	Mode      string    `json:"mode"`
	Motion    *bool     `json:"motion"`
	Revision  *int64    `json:"revision"`
	RequestID uuid.UUID `json:"request_id"`
}

// Valid rejects partial selections and animation outside illustrated mode.
func (p CompanionPut) Valid() bool {
	if p.Kind == nil || p.Motion == nil || p.Revision == nil || *p.Revision < 0 || p.RequestID == uuid.Nil || (*p.Motion && p.Mode != "illustrated") {
		return false
	}
	if p.Mode == "off" {
		return *p.Kind == ""
	}
	switch *p.Kind {
	case "zip", "pli", "loop", "bloc", "moa", "pip":
		return p.Mode == "text" || p.Mode == "illustrated"
	}
	return false
}
