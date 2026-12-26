package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/model"
)

// The tests of this file need no database: rescoreDays only reads the user's zone and publishes.

// A session's workout spans [StartedAt, scoring.SessionEnd], and active time counts it on every local date it
// overlaps, so an edit queues the dates the old and the new interval overlap, not only their start dates (Codex
// round 2 on #271, finding 4). The days are de-duplicated and sorted; a deletion (before nil) uses the same rule.
func TestRescoreDaysQueuesEveryDateTheSessionOverlaps(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d, h, min int) time.Time { return time.Date(2026, m, d, h, min, 0, 0, berlin) }
	session := func(start, end time.Time) model.Session {
		return model.Session{ID: uuid.New(), StartedAt: start, EndedAt: &end, Status: model.SessionCompleted}
	}
	cases := []struct {
		name   string
		s      model.Session
		before *model.Session
		want   []string
	}{
		{"inside one day", session(at(1, 12, 10, 0), at(1, 12, 11, 0)), nil, []string{"2026-01-12"}},
		{"a session ending after midnight", session(at(1, 12, 23, 20), at(1, 13, 0, 40)), nil, []string{"2026-01-12", "2026-01-13"}},
		{"an edit that moves a session across midnight",
			session(at(1, 12, 23, 30), at(1, 13, 1, 0)), ptr(session(at(1, 12, 18, 0), at(1, 12, 19, 0))),
			[]string{"2026-01-12", "2026-01-13"}},
		{"an edit that moves a session out of a night", session(at(1, 12, 18, 0), at(1, 12, 19, 0)),
			ptr(session(at(1, 12, 23, 30), at(1, 13, 1, 0))), []string{"2026-01-12", "2026-01-13"}},
		{"an edit to another day: both intervals, sorted and without repeats",
			session(at(1, 14, 10, 0), at(1, 14, 11, 0)), ptr(session(at(1, 12, 23, 0), at(1, 13, 0, 30))),
			[]string{"2026-01-12", "2026-01-13", "2026-01-14"}},
		{"a session covering the 23-hour day", session(at(3, 28, 23, 30), at(3, 30, 1, 0)), nil,
			[]string{"2026-03-28", "2026-03-29", "2026-03-30"}},
		{"ending at midnight adds no date", session(at(1, 12, 22, 0), at(1, 13, 0, 0)), nil, []string{"2026-01-12"}},
		{"the end is its last completed set when ended_at is not set", func() model.Session {
			s := session(at(1, 12, 23, 0), at(1, 12, 23, 0))
			s.EndedAt = nil
			last := at(1, 13, 0, 30)
			s.Exercises = []model.SessionExercise{{Sets: []model.Set{{CompletedAt: &last}}}}
			return s
		}(), nil, []string{"2026-01-12", "2026-01-13"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bus := &fakeBus{}
			h := &handler{bus: bus, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			r := httptest.NewRequest(http.MethodPut, "/v1/sessions/"+c.s.ID.String(), nil)
			r = r.WithContext(auth.WithUser(r.Context(), model.User{ID: uuid.New(), TZ: "Europe/Berlin"}))
			if err := h.rescoreDays(context.Background(), r, uuid.New(), c.s, c.before); err != nil {
				t.Fatal(err)
			}
			if len(bus.events) != 1 || !slices.Equal(bus.events[0].Days, c.want) || bus.events[0].Reason != reasonSessionChanged {
				t.Fatalf("published %+v, want one ingested event with days %v", bus.events, c.want)
			}
		})
	}
}

// D469: a deletion's rescore carries its own reason, so scoring scores it even while paused; an edit keeps "session".
func TestRescoreDaysOfADeletion(t *testing.T) {
	bus := &fakeBus{}
	h := &handler{bus: bus, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	start := time.Date(2026, 1, 12, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	s := model.Session{ID: uuid.New(), StartedAt: start, EndedAt: &end}
	r := httptest.NewRequest(http.MethodDelete, "/v1/sessions/"+s.ID.String(), nil)
	r = r.WithContext(auth.WithUser(r.Context(), model.User{ID: uuid.New(), TZ: "Europe/Berlin"}))
	if err := h.rescoreDaysAs(context.Background(), r, uuid.New(), s, nil, reasonSessionDeleted); err != nil {
		t.Fatal(err)
	}
	if len(bus.events) != 1 || bus.events[0].Reason != "session_deleted" || !slices.Equal(bus.events[0].Days, []string{"2026-01-12"}) {
		t.Fatalf("published %+v", bus.events)
	}
}
