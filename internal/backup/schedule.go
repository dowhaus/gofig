package backup

import (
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
