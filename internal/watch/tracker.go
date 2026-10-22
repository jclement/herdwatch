package watch

import (
	"time"
)

// Tracker remembers, per pane, when its status last changed and when it last
// showed activity. herdr reports the current status but not its age, so ages
// are measured from what herdwatch has seen; the first time a pane is seen
// its age is a lower bound (Approx), seeded from the session log if there is one.
type Tracker struct {
	panes map[string]*track
	hot   map[string]time.Time
}

type track struct {
	status      string
	since       time.Time
	approx      bool
	fingerprint string
	activity    time.Time
	seen        bool

	group     string // the group the row is shown in
	pending   string // a different group it has been in since pendSince
	pendSince time.Time
}

func NewTracker() *Tracker {
	return &Tracker{panes: map[string]*track{}, hot: map[string]time.Time{}}
}

// Observation is what one refresh learned about a pane.
type Observation struct {
	Status      string
	Fingerprint string    // changes whenever the pane shows new output
	Hint        time.Time // last activity known from elsewhere (session log mtime)
}

// Result is the tracker's verdict for a pane.
type Result struct {
	Since    time.Time
	Approx   bool
	Activity time.Time
	Stalled  bool
}

// Observe records an observation at now and judges it.
func (t *Tracker) Observe(pane string, o Observation, now time.Time, stallAfter time.Duration) Result {
	tr, ok := t.panes[pane]
	if !ok {
		tr = &track{status: o.Status, fingerprint: o.Fingerprint, approx: true}
		tr.since = now
		tr.activity = now
		if !o.Hint.IsZero() && o.Hint.Before(now) {
			tr.activity = o.Hint
			// An idle agent has been idle since its last activity, at least.
			if o.Status != "working" {
				tr.since = o.Hint
			}
		}
		t.panes[pane] = tr
	}
	tr.seen = true
	if o.Status != tr.status {
		tr.status = o.Status
		tr.since = now
		tr.approx = false
		tr.activity = now
	}
	if o.Fingerprint != tr.fingerprint {
		tr.fingerprint = o.Fingerprint
		tr.activity = now
	}
	if o.Hint.After(tr.activity) {
		tr.activity = o.Hint
		if tr.activity.After(now) {
			tr.activity = now
		}
	}
	return Result{
		Since:    tr.since,
		Approx:   tr.approx,
		Activity: tr.activity,
		Stalled:  o.Status == "working" && stallAfter > 0 && now.Sub(tr.activity) >= stallAfter,
	}
}

// Settle returns the group to show a pane in. A pane changes group only once
// its new group has held for hold, so that a brief flicker of state does not
// move its row. Observe must have been called for the pane first.
func (t *Tracker) Settle(pane, group string, now time.Time, hold time.Duration) string {
	tr, ok := t.panes[pane]
	if !ok {
		return group
	}
	switch {
	case tr.group == "" || group == tr.group || hold <= 0:
		tr.group, tr.pending = group, ""
	case group != tr.pending:
		tr.pending, tr.pendSince = group, now
	case now.Sub(tr.pendSince) >= hold:
		tr.group, tr.pending = group, ""
	}
	return tr.group
}

// Hot records whether key is hot now and returns for how long it has been.
func (t *Tracker) Hot(key string, hot bool, now time.Time) time.Duration {
	if !hot {
		delete(t.hot, key)
		return 0
	}
	since, ok := t.hot[key]
	if !ok {
		t.hot[key] = now
		return 0
	}
	return now.Sub(since)
}

// Sweep forgets panes not observed since the last Sweep.
func (t *Tracker) Sweep() {
	for k, tr := range t.panes {
		if !tr.seen {
			delete(t.panes, k)
			continue
		}
		tr.seen = false
	}
}
