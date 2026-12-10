package main

import (
	"net/http"
	"time"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

func (h *handler) withTodayRecommendation(r *http.Request, rows []model.DailyScore, lookback string) error {
	ctx, user := r.Context(), userOf(r).ID
	from, to := rows[0].Day, rows[len(rows)-1].Day
	stored, err := h.st.StoredNights(ctx, user, lookback, to)
	if err != nil {
		return err
	}
	nights := make(map[string]scoring.Night, len(stored))
	for _, n := range stored {
		if night, ok := scoring.ParseNight(n.Day, n.Start, n.End); ok {
			nights[n.Day] = night
		}
	}
	periods, err := h.effectiveStatusPeriods(r, from, to)
	if err != nil {
		return err
	}
	// Score rows are oldest first and periods newest first, so advance through
	// the periods in reverse once across the score rows.
	for i := range rows {
		d := &rows[i]
		d.SleepRegularity = scoring.SleepRegularity(d.Day, nights)
		d.SocialJetlagMin = scoring.SocialJetlag(d.Day, nights)
		for len(periods) > 0 {
			p := &periods[len(periods)-1]
			if p.Until != nil && *p.Until < d.Day {
				periods = periods[:len(periods)-1]
				continue
			}
			if p.From <= d.Day {
				d.AthleteStatus = &p.Status
			}
			break
		}
	}
	return nil
}

// withStrainTarget attaches today.strain_target's field (D433). A day with a status other than normal gets no
// target whatever today.recommendation says: with that flag on, withTodayRecommendation has set athlete_status;
// with it off, the consented periods are read here only to hide the target and athlete_status stays null, so turning
// the coach off never shows a target on a day the user marked as sick, injured, travelling or on a break.
func (h *handler) withStrainTarget(r *http.Request, rows []model.DailyScore, statusServed, checkinsOn bool,
	loads map[string]scoring.TrainingLoadDay, firstSessionDay string) error {
	ctx, user := r.Context(), userOf(r).ID
	from, to := rows[0].Day, rows[len(rows)-1].Day
	var checkins map[string]int
	if checkinsOn {
		var err error
		checkins, err = h.st.CurrentCheckinRecoveries(ctx, user, from, to, scoring.CheckinRecoveryWithoutN2R)
		if err != nil {
			return err
		}
	}
	var hidden []model.StatusPeriod
	if !statusServed {
		var err error
		if hidden, err = h.effectiveStatusPeriods(r, from, to); err != nil {
			return err
		}
	}
	for i := range rows {
		d := &rows[i]
		if d.AthleteStatus != nil {
			continue
		}
		if p := model.StatusOn(hidden, d.Day); p != nil && p.Status != model.StatusNormal {
			continue
		}
		recovery, source, ok := coach.TargetRecovery(*d, checkins)
		if !ok {
			continue
		}
		day, _ := time.Parse(dayLayout, d.Day) // validated stored date
		yesterday := scoring.TrainingLoadOn(day.AddDate(0, 0, -1).Format(dayLayout), loads, firstSessionDay)
		d.StrainTarget = ptr(scoring.StrainTarget(recovery, source, &yesterday))
	}
	return nil
}
