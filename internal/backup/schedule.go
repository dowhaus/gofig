package backup

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// NextRunUTC formats the next scheduled UTC run time for a cron expression.
// Simple daily schedules ("M H * * *") produce an exact timestamp; other
// expressions report the raw schedule.
func NextRunUTC(schedule string, now time.Time) string {
	schedule = strings.TrimSpace(schedule)
	if schedule == "" {
		return ""
	}
	fields := strings.Fields(schedule)
	if len(fields) == 5 && fields[2] == "*" && fields[3] == "*" && fields[4] == "*" {
		minute, errM := strconv.Atoi(fields[0])
		hour, errH := strconv.Atoi(fields[1])
		if errM == nil && errH == nil && minute >= 0 && minute <= 59 && hour >= 0 && hour <= 23 {
			u := now.UTC()
			target := time.Date(u.Year(), u.Month(), u.Day(), hour, minute, 0, 0, time.UTC)
			if !u.Before(target) {
				target = target.AddDate(0, 0, 1)
			}
			return fmt.Sprintf("%s UTC (cron: %s)", target.Format("2006-01-02 15:04"), schedule)
		}
	}
	return fmt.Sprintf("cron: %s (UTC)", schedule)
}

type cronExpr struct {
	minute [60]bool
	hour   [24]bool
	dom    [32]bool
	month  [13]bool
	dow    [7]bool
}

func parseCron(expr string) (cronExpr, error) {
	var c cronExpr
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return c, fmt.Errorf("expected 5 cron fields, got %d", len(fields))
	}
	if err := parseCronField(fields[0], 0, 59, c.minute[:], false); err != nil {
		return c, fmt.Errorf("minute field %q: %w", fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, c.hour[:], false); err != nil {
		return c, fmt.Errorf("hour field %q: %w", fields[1], err)
	}
	if err := parseCronField(fields[2], 1, 31, c.dom[:], false); err != nil {
		return c, fmt.Errorf("day-of-month field %q: %w", fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, c.month[:], false); err != nil {
		return c, fmt.Errorf("month field %q: %w", fields[3], err)
	}
	if err := parseCronField(fields[4], 0, 7, c.dow[:], true); err != nil {
		return c, fmt.Errorf("day-of-week field %q: %w", fields[4], err)
	}
	return c, nil
}

func parseCronField(field string, minVal, maxVal int, out []bool, isDOW bool) error {
	for part := range strings.SplitSeq(field, ",") {
		if part == "" {
			return errors.New("empty list item")
		}
		step := 1
		rangeStr := part
		if base, stepStr, hasStep := strings.Cut(part, "/"); hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid step %q", stepStr)
			}
			step = n
			rangeStr = base
		}
		lo, hi := minVal, maxVal
		if rangeStr != "*" {
			if loStr, hiStr, hasDash := strings.Cut(rangeStr, "-"); hasDash {
				var err error
				lo, err = strconv.Atoi(loStr)
				if err != nil {
					return fmt.Errorf("invalid range start %q", loStr)
				}
				hi, err = strconv.Atoi(hiStr)
				if err != nil {
					return fmt.Errorf("invalid range end %q", hiStr)
				}
			} else {
				v, err := strconv.Atoi(rangeStr)
				if err != nil {
					return fmt.Errorf("invalid value %q", rangeStr)
				}
				lo, hi = v, v
			}
		}
		if lo < minVal || hi > maxVal || lo > hi {
			return fmt.Errorf("value out of range [%d..%d]", minVal, maxVal)
		}
		for v := lo; v <= hi; v += step {
			idx := v
			if isDOW && idx == 7 {
				idx = 0
			}
			out[idx] = true
		}
	}
	return nil
}

func (c cronExpr) lastScheduledUTC(now time.Time) (time.Time, bool) {
	t := now.UTC().Truncate(time.Minute)
	limit := t.AddDate(-1, 0, -1)
	for !t.Before(limit) {
		if !c.month[int(t.Month())] || !c.dom[t.Day()] || !c.dow[int(t.Weekday())] {
			t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Add(-time.Minute)
			continue
		}
		if !c.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC).Add(-time.Minute)
			continue
		}
		if !c.minute[t.Minute()] {
			t = t.Add(-time.Minute)
			continue
		}
		return t, true
	}
	return time.Time{}, false
}
