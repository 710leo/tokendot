package changes

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

const (
	// A day tells the default when the user worked enough in it and mostly
	// with one model and effort.
	dayRequests = 20
	dayShare    = 0.6
	// lead is how far before the period the days are read, to know what the
	// default was when it began.
	lead = 30 * dayMS
)

type choice struct{ model, effort string }

func (c choice) String() string {
	if c.effort == "" {
		return c.model
	}
	return c.model + "/" + c.effort
}

// agentDay is what the user asked one agent on one day.
type agentDay struct {
	count map[choice]int
	first map[choice]int64
}

// main is the model and effort most requests of the day used.
func (d *agentDay) main() (choice, bool) {
	var best choice
	total := 0
	for c, n := range d.count {
		total += n
		if cmp.Or(cmp.Compare(n, d.count[best]), cmp.Compare(best.String(), c.String())) > 0 {
			best = c
		}
	}
	return best, total >= dayRequests && float64(d.count[best]) >= dayShare*float64(total)
}

// defaults works out when the user went over to another model or effort. It
// goes by what they used, day by day, and not by the agents' settings: a model
// can be chosen in many places. A single day with another one is a trial; the
// switch counts once the next day shows the same.
func (e *Engine) defaults(ctx context.Context, q Query) ([]Change, error) {
	rows, err := e.o.Store.Reader().QueryContext(ctx, `SELECT s.agent, r.ts, r.model, COALESCE(r.effort, '')
		FROM requests r JOIN sessions s ON s.id = r.session_id
		WHERE r.ts >= ? AND r.ts < ? AND r.kind = ? AND r.origin = ? AND r.error_type IS NULL AND s.parent_id IS NULL AND (? = 0 OR s.project_id = ?)`,
		q.From-lead, q.To, model.KindMessage, model.OriginHuman, q.Project, q.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := map[string]map[int64]*agentDay{}
	for rows.Next() {
		var agent string
		var ts int64
		var c choice
		if err := rows.Scan(&agent, &ts, &c.model, &c.effort); err != nil {
			return nil, err
		}
		y, m, d := time.UnixMilli(ts).In(e.o.Zone).Date()
		day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()
		if agents[agent] == nil {
			agents[agent] = map[int64]*agentDay{}
		}
		a := agents[agent][day]
		if a == nil {
			a = &agentDay{count: map[choice]int{}, first: map[choice]int64{}}
			agents[agent][day] = a
		}
		a.count[c]++
		if t, ok := a.first[c]; !ok || ts < t {
			a.first[c] = ts
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Change
	for agent, days := range agents {
		var order []int64
		for d := range days {
			if _, ok := days[d].main(); ok {
				order = append(order, d)
			}
		}
		slices.Sort(order)
		var cur choice
		for i, d := range order {
			c, _ := days[d].main()
			if c == cur || i+1 >= len(order) {
				continue
			}
			if next, _ := days[order[i+1]].main(); next != c {
				continue
			}
			if cur != (choice{}) {
				out = append(out, Change{At: days[d].first[c], Kind: KindModel, Agent: agent, From: cur.String(), To: c.String()})
			}
			cur = c
		}
	}
	return out, nil
}
