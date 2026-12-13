package billing

import (
	"fmt"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// ResolveLocation converts a system timezone setting ("system" or IANA name) to *time.Location.
func ResolveLocation(tzName string) (*time.Location, error) {
	tzName = strings.TrimSpace(tzName)
	if tzName == "" || strings.EqualFold(tzName, "system") {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, fmt.Errorf("load timezone %q: %w", tzName, err)
	}
	return loc, nil
}

// ComputePeriodWindow computes the canonical UTC [start, end) billing cycle window containing now.
// For reset_cycle = "never", start is Unix epoch (1970-01-01T00:00:00Z) and end is nil.
func ComputePeriodWindow(now time.Time, userCreatedAt time.Time, group domain.PolicyGroup, tzName string) (time.Time, *time.Time, error) {
	loc, err := ResolveLocation(tzName)
	if err != nil {
		return time.Time{}, nil, err
	}

	nowLoc := now.In(loc)

	switch group.ResetCycle {
	case domain.ResetCycleNever, "":
		start := time.Unix(0, 0).UTC()
		return start, nil, nil

	case domain.ResetCycleDaily:
		start := time.Date(nowLoc.Year(), nowLoc.Month(), nowLoc.Day(), 0, 0, 0, 0, loc)
		end := start.AddDate(0, 0, 1).UTC()
		return start.UTC(), &end, nil

	case domain.ResetCycleMonthlyDay:
		resetDay := group.ResetDay
		if resetDay < 1 {
			resetDay = 1
		}
		if resetDay > 31 {
			resetDay = 31
		}
		curAnchor := clampedMonthDay(nowLoc.Year(), nowLoc.Month(), resetDay, loc)
		if !nowLoc.Before(curAnchor) {
			nextMonth := time.Date(nowLoc.Year(), nowLoc.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, 1, 0)
			end := clampedMonthDay(nextMonth.Year(), nextMonth.Month(), resetDay, loc).UTC()
			return curAnchor.UTC(), &end, nil
		}
		prevMonth := time.Date(nowLoc.Year(), nowLoc.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, -1, 0)
		start := clampedMonthDay(prevMonth.Year(), prevMonth.Month(), resetDay, loc).UTC()
		end := curAnchor.UTC()
		return start, &end, nil

	case domain.ResetCycleSignupInterval:
		interval := group.ResetIntervalDays
		if interval < 1 {
			interval = 30
		}
		createdLoc := userCreatedAt.In(loc)
		anchor := time.Date(createdLoc.Year(), createdLoc.Month(), createdLoc.Day(), 0, 0, 0, 0, loc)
		todayDate := time.Date(nowLoc.Year(), nowLoc.Month(), nowLoc.Day(), 0, 0, 0, 0, time.UTC)
		anchorDate := time.Date(createdLoc.Year(), createdLoc.Month(), createdLoc.Day(), 0, 0, 0, 0, time.UTC)
		days := int(todayDate.Sub(anchorDate).Hours() / 24)
		if days < 0 {
			days = 0
		}
		k := days / interval
		start := anchor.AddDate(0, 0, k*interval)
		end := start.AddDate(0, 0, interval).UTC()
		return start.UTC(), &end, nil

	default:
		return time.Time{}, nil, fmt.Errorf("unknown reset_cycle %q", group.ResetCycle)
	}
}

func clampedMonthDay(year int, month time.Month, day int, loc *time.Location) time.Time {
	dim := daysInMonth(year, month)
	if day > dim {
		day = dim
	}
	return time.Date(year, month, day, 0, 0, 0, 0, loc)
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
