package detect

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// maxHabitWindows bounds a habits query, so a careless range cannot run the
// detectors thousands of times: ten years of weeks.
const maxHabitWindows = 520

// Habits returns, window by window, the metrics of the four detectors the
// statistics page shows (§16.12). They are computed by the findings code:
// with no filter, a window that is the findings page's current window has
// exactly its numbers.
func (e *Engine) Habits(ctx context.Context, q HabitQuery) (Habits, error) {
	loc, err := location(q.TZ)
	if err != nil {
		return Habits{}, err
	}
	if q.From <= 0 || q.To <= q.From {
		return Habits{}, fmt.Errorf("%w: habits need from < to", ErrBadRequest)
	}
	ws := habitWindows(q.From, q.To, loc)
	if len(ws) > maxHabitWindows {
		return Habits{}, fmt.Errorf("%w: period has more than %d windows", ErrBadRequest, maxHabitWindows)
	}
	p, err := e.newPass(ctx, ws, loc, sessionFilter{agent: q.Agent, project: q.ProjectID})
	if err != nil {
		return Habits{}, err
	}
	out := Habits{Windows: make([]HabitWindow, 0, len(ws))}
	for _, w := range ws {
		r, err := e.computeWindow(ctx, p, w, loc, habitSteps, false)
		if err != nil {
			return Habits{}, err
		}
		edits, openers := r.det[UnverifiedEdits], r.det[OpenerWithoutAnchor]
		pressure, long := r.det[ContextPressure], r.det[LongSessions]
		out.Windows = append(out.Windows, HabitWindow{
			From:             w.from,
			To:               w.to,
			EditSessions:     int64(edits.params["total"]),
			UnverifiedEdits:  int64(edits.params["count"]),
			UnverifiedShare:  clonePtr(edits.metric),
			Openers:          int64(openers.params["total"]),
			Unanchored:       int64(openers.params["count"]),
			UnanchoredShare:  clonePtr(openers.metric),
			Sessions:         p.started(w),
			PressureSessions: int64(pressure.params["count"]),
			LongSessions:     int64(long.params["count"]),
			LongThreshold:    int64(long.params["threshold"]),
		})
	}
	return out, nil
}

// habitWindows cuts [from, to) as HabitQuery says, oldest first: a period
// that holds at least two 7-local-day windows into as many whole ones as fit,
// stepped back from to; a shorter period is one window. Days are counted on
// the calendar, as gridWindows counts them, so a period ending at tomorrow's
// local midnight ends with the findings page's current window.
func habitWindows(from, to int64, loc *time.Location) []window {
	end := time.UnixMilli(to).In(loc)
	back := func(weeks int) int64 { return end.AddDate(0, 0, -7*weeks).UnixMilli() }
	if back(2) < from {
		return []window{{from: from, to: to}}
	}
	var ws []window
	for k := 1; back(k) >= from && k <= maxHabitWindows+1; k++ {
		ws = append(ws, window{from: back(k), to: back(k - 1)})
	}
	slices.Reverse(ws)
	return ws
}
