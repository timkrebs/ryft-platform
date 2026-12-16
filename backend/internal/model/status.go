package model

import "time"

// FlagTodayRecommendation controls the daily brief, sleep regularity, social jetlag and the effects of athlete status.
const FlagTodayRecommendation = "today.recommendation"

// FlagTodayStrainTarget is D433: DailyScore.strain_target on its own gate.
const FlagTodayStrainTarget = "today.strain_target"

// Status values are closed on input and open in responses.
const (
	StatusNormal     = "normal"
	StatusSick       = "sick"
	StatusInjured    = "injured"
	StatusTravelling = "travelling"
	StatusOnBreak    = "on_break"
)

// ReasonStatusSick is appended to a protective live coaching briefing.
const ReasonStatusSick = "status_sick"

// StatusPeriod applies from From through Until, inclusive, on the account's calendar.
type StatusPeriod struct {
	Status    string    `json:"status"`
	From      string    `json:"from"`
	Until     *string   `json:"until"`
	UpdatedAt time.Time `json:"updated_at"`
}

// StatusOn finds the period that covers a local day. Periods do not overlap.
func StatusOn(periods []StatusPeriod, day string) *StatusPeriod {
	for i := range periods {
		p := &periods[i]
		if p.From <= day && (p.Until == nil || day <= *p.Until) {
			return p
		}
	}
	return nil
}

// StatusState is the account's current status and complete period history.
type StatusState struct {
	Status  string         `json:"status"`
	Current *StatusPeriod  `json:"current"`
	Periods []StatusPeriod `json:"periods"`
}

// StatusStateOn builds the status response for the supplied local day.
func StatusStateOn(periods []StatusPeriod, today string) StatusState {
	out := StatusState{Status: StatusNormal, Periods: periods, Current: StatusOn(periods, today)}
	if out.Current != nil {
		out.Status = out.Current.Status
	}
	return out
}

// StatusPut paints a date range. A nil From means today, a nil Until means open.
type StatusPut struct {
	Status string  `json:"status"`
	From   *string `json:"from"`
	Until  *string `json:"until"`
}
