package main

import (
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/insights"
	"github.com/timkrebs/ryft/internal/model"
)

// insightsTTL is how long computed insight cards are served from memory.
// Scores change at most every 15 minutes (scoring's timer) or after a sync.
const insightsTTL = 5 * time.Minute

// insightCacheMax bounds memory; past it, expired entries are evicted and,
// if that is not enough, the cache starts over.
const insightCacheMax = 10_000

// insightKey scopes a cache entry to one user and one local day.
type insightKey struct {
	user uuid.UUID
	day  string
}

type insightEntry struct {
	at    time.Time
	cards []model.Insight
}

// insightCache holds each user's cards for their current day, per pod.
type insightCache struct {
	mu      sync.Mutex
	entries map[insightKey]insightEntry
}

func newInsightCache() *insightCache {
	return &insightCache{entries: map[insightKey]insightEntry{}}
}

func (c *insightCache) get(k insightKey, now time.Time) ([]model.Insight, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || now.Sub(e.at) >= insightsTTL {
		return nil, false
	}
	return e.cards, true
}

func (c *insightCache) put(k insightKey, now time.Time, cards []model.Insight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= insightCacheMax {
		for key, e := range c.entries {
			if now.Sub(e.at) >= insightsTTL {
				delete(c.entries, key)
			}
		}
		if len(c.entries) >= insightCacheMax {
			clear(c.entries)
		}
	}
	c.entries[k] = insightEntry{at: now, cards: cards}
}

// forget drops a user's entries (their account was deleted).
func (c *insightCache) forget(user uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if k.user == user {
			delete(c.entries, k)
		}
	}
}

// todayIn is midnight of now's day in loc: the user's today, which is not UTC's
// for the hours around midnight (the cards' day, the cache key).
func todayIn(now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

// insights is the Insights screen: rule-based cards about today, computed from
// the last insights.Window days of scores on read.
func (h *handler) insights(w http.ResponseWriter, r *http.Request) {
	loc, err := h.location(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	now := time.Now()
	today := todayIn(now, loc)
	key := today.Format(dayLayout)
	ck := insightKey{user: userOf(r).ID, day: key}
	if cards, ok := h.cache.get(ck, now); ok {
		httpx.WriteJSON(w, 200, cards)
		return
	}

	from := today.AddDate(0, 0, -(insights.Window - 1)).Format(dayLayout)
	scores, err := h.st.DailyScores(r.Context(), userOf(r).ID, from, key)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	nights, err := h.st.SleepNights(r.Context(), userOf(r).ID, from, key)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	bedtimes := make(map[string]time.Time, len(nights))
	for _, n := range nights {
		if n.Start != nil {
			bedtimes[n.Day] = n.Start.In(loc)
		}
	}
	// Records of today and yesterday (the only ones a card is about).
	recent, err := h.st.PRsSince(r.Context(), userOf(r).ID, today.AddDate(0, 0, -1))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	prs := map[string][]insights.PR{}
	for _, p := range recent {
		d := p.AchievedAt.In(loc).Format(dayLayout)
		prs[d] = append(prs[d], insights.PR{Exercise: p.Exercise, Kind: p.Kind, Value: p.Value})
	}
	u := userOf(r)
	baseline := insights.Baseline{Source: u.SleepBaseSource, Min: u.SleepBaseMin}
	if u.SleepBaseLearnedAt != nil {
		at := u.SleepBaseLearnedAt.In(loc)
		baseline.LearnedAt = &at
	}
	signals, err := h.yesterdaysBehaviors(r, today)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	peaks, err := h.st.WorkoutPeakHR(r.Context(), u.ID, today.AddDate(0, 0, -(insights.MaxHRWindow-1)), u.TZ)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	sources, err := h.st.UserSources(r.Context(), u.ID, today.AddDate(0, 0, -(insights.SourceWindow-1)))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	kinds := map[string]bool{}
	for _, s := range sources {
		for _, k := range s.Kinds {
			kinds[k] = true
		}
	}
	cards := insights.Evaluate(insights.NewHistory(today, insights.Window, scores, bedtimes).WithPRs(prs).WithBaseline(baseline).
		WithBehaviors(signals).WithMaxHR(insights.MaxHR{Current: u.MaxHR, Peaks: peaks}).WithSourceKinds(kinds))
	h.cache.put(ck, now, cards)
	httpx.WriteJSON(w, 200, cards)
}

// yesterdaysBehaviors are the behaviors logged as done for yesterday, with
// their effect on the morning after (computed for those only).
func (h *handler) yesterdaysBehaviors(r *http.Request, today time.Time) ([]insights.BehaviorSignal, error) {
	yesterday := today.AddDate(0, 0, -1).Format(dayLayout)
	logged, err := h.st.JournalAnswers(r.Context(), userOf(r).ID, yesterday, yesterday)
	if err != nil || len(logged) == 0 {
		return nil, err
	}
	all, err := h.st.Behaviors(r.Context(), userOf(r).ID)
	if err != nil {
		return nil, err
	}
	var done []model.Behavior
	for _, b := range all {
		if a := logged[b.ID]; len(a) == 1 && a[0].Yes {
			b.Enabled = true // computed even if turned off since
			done = append(done, b)
		}
	}
	if len(done) == 0 {
		return nil, nil
	}
	impacts, err := h.impacts(r, today, done, "insight")
	if err != nil {
		return nil, err
	}
	out := make([]insights.BehaviorSignal, 0, len(impacts))
	for _, i := range impacts {
		out = append(out, insights.BehaviorSignal{Name: i.Name, Recovery: i.Recovery})
	}
	return out, nil
}
