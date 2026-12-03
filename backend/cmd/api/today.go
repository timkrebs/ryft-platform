package main

import (
	"net/http"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

func (h *handler) withTodayRecommendation(r *http.Request, rows []model.DailyScore, lookback string, checkinsOn bool,
	loads map[string]scoring.TrainingLoadDay, firstSessionDay string) error {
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
	var checkins map[string]int
	if checkinsOn {
		checkins, err = h.st.CurrentCheckinRecoveries(ctx, user, from, to)
		if err != nil {
			return err
		}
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
		if d.AthleteStatus != nil {
			continue
		}
		recovery, source, ok := targetRecovery(*d, checkins)
		if !ok {
			continue
		}
		day, _ := time.Parse(dayLayout, d.Day) // validated stored date
		yesterday := scoring.TrainingLoadOn(day.AddDate(0, 0, -1).Format(dayLayout), loads, firstSessionDay)
		d.StrainTarget = ptr(scoring.StrainTarget(recovery, source, &yesterday))
	}
	return nil
}

func targetRecovery(day model.DailyScore, checkins map[string]int) (int, string, bool) {
	if day.WearableNight && day.Recovery != nil {
		if shortRecoveryHistory(day) {
			return 0, "", false
		}
		return *day.Recovery, model.RecoverySourceWearable, true
	}
	score, ok := checkins[day.Day]
	return score, model.RecoverySourceCheckin, ok
}

func shortRecoveryHistory(day model.DailyScore) bool {
	return day.Calibrating && (day.CalibratingReason == nil || *day.CalibratingReason == model.CalibratingShortHistory)
}
