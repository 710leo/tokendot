package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// offPeak is a lower price for requests sent at set hours. DeepSeek charges
// about half outside its busy weekday hours. Prices it does not lower (cache
// writes) stay at the standard price.
type offPeak struct {
	input, output, cacheRead float64
	windows                  []offPeakWindow
}

// offPeakWindow is a set of weekdays and the UTC minute ranges [from, to)
// of the off-peak hours on each of them.
type offPeakWindow struct {
	days  uint8 // bit d is ISO weekday d: 1 is Monday, 7 is Sunday
	spans [][2]int
}

// newOffPeak builds an off-peak price from LiteLLM's off_peak_pricing.
// Prices it leaves out are the standard ones. windows is a list of
// {"hours_utc": "HH:MM-HH:MM" or a list of them, "weekdays": [1..7]}; an end
// of 00:00 is the end of the day.
func newOffPeak(std Price, input, output, cacheRead *float64, windows json.RawMessage) (*offPeak, error) {
	o := &offPeak{input: std.Input, output: std.Output, cacheRead: std.CacheRead}
	if input != nil {
		o.input = *input
	}
	if output != nil {
		o.output = *output
	}
	if cacheRead != nil {
		o.cacheRead = *cacheRead
	}
	var raw []struct {
		Hours    json.RawMessage `json:"hours_utc"`
		Weekdays []int           `json:"weekdays"`
	}
	if err := json.Unmarshal(windows, &raw); err != nil {
		return nil, fmt.Errorf("off-peak windows: %w", err)
	}
	for _, r := range raw {
		var w offPeakWindow
		for _, d := range r.Weekdays {
			if d < 1 || d > 7 {
				return nil, fmt.Errorf("off-peak weekday %d", d)
			}
			w.days |= 1 << d
		}
		var hours []string
		if err := json.Unmarshal(r.Hours, &hours); err != nil {
			var one string
			if err := json.Unmarshal(r.Hours, &one); err != nil {
				return nil, fmt.Errorf("off-peak hours: %s", r.Hours)
			}
			hours = []string{one}
		}
		for _, h := range hours {
			from, to, err := hourRange(h)
			if err != nil {
				return nil, err
			}
			if to > from {
				w.spans = append(w.spans, [2]int{from, to})
			} else {
				// Past midnight: the rest of the day and its start.
				w.spans = append(w.spans, [2]int{from, 24 * 60})
				if to > 0 {
					w.spans = append(w.spans, [2]int{0, to})
				}
			}
		}
		if w.days != 0 && len(w.spans) > 0 {
			o.windows = append(o.windows, w)
		}
	}
	if len(o.windows) == 0 {
		return nil, errors.New("off-peak price without hours")
	}
	return o, nil
}

// hourRange parses "HH:MM-HH:MM" into minutes from midnight.
func hourRange(s string) (from, to int, err error) {
	a, b, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, fmt.Errorf("off-peak hours %q", s)
	}
	if from, err = minutes(a); err == nil {
		to, err = minutes(b)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("off-peak hours %q", s)
	}
	return from, to, nil
}

func minutes(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, errors.New("no colon")
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 24 || mm < 0 || mm > 59 || hh*60+mm > 24*60 {
		return 0, errors.New("out of range")
	}
	return hh*60 + mm, nil
}

// String describes the prices and hours, for the table's fingerprint.
func (o *offPeak) String() string {
	return fmt.Sprintf("%v %v %v %v", o.input, o.output, o.cacheRead, o.windows)
}

// at reports whether a unix-millisecond time falls in the off-peak hours.
// Public holidays, which DeepSeek also bills off-peak, are not known here.
func (o *offPeak) at(ts int64) bool {
	t := time.UnixMilli(ts).UTC()
	day := int(t.Weekday())
	if day == 0 {
		day = 7
	}
	m := t.Hour()*60 + t.Minute()
	for _, w := range o.windows {
		if w.days&(1<<day) == 0 {
			continue
		}
		for _, s := range w.spans {
			if m >= s[0] && m < s[1] {
				return true
			}
		}
	}
	return false
}
