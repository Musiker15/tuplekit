// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"time"

	"github.com/Musiker15/tuplekit/internal/data"
)

// Next returns when a schedule is due after its last run. A schedule that
// never ran is due at its first slot after it was created.
func Next(sc *data.Schedule) time.Time {
	from := sc.LastRunAt
	if from.IsZero() {
		from = sc.CreatedAt
	}
	from = from.UTC()
	if sc.EveryHours > 0 {
		if sc.LastRunAt.IsZero() {
			return from
		}
		return from.Add(time.Duration(sc.EveryHours) * time.Hour)
	}
	day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	for i := 0; i <= 8; i++ {
		at := day.AddDate(0, 0, i).Add(time.Duration(sc.AtMinute) * time.Minute)
		if !at.After(from) {
			continue
		}
		if sc.Weekday >= 0 && int(at.Weekday()) != sc.Weekday {
			continue
		}
		return at
	}
	return from.AddDate(0, 0, 7)
}

// Schedule starts due backups once a minute until ctx ends. start runs one
// backup; it is called with the schedule and should look up the
// connection's stored account itself.
func (r *Runner) Schedule(ctx context.Context, start func(ctx context.Context, sc *data.Schedule) error) {
	r.init()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		r.runDue(ctx, time.Now(), start)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *Runner) runDue(ctx context.Context, now time.Time, start func(ctx context.Context, sc *data.Schedule) error) {
	list, err := r.Store.Schedules(ctx)
	if err != nil {
		r.Log.Error("backup: reading schedules", "err", err)
		return
	}
	for _, sc := range list {
		if Next(sc).After(now) {
			continue
		}
		// A backup of the schedule that still runs is not started twice.
		if r.scheduleBusy(ctx, sc.ID) {
			continue
		}
		// Mark the run first, so a failing start does not repeat every
		// minute; the failure is in the log and in the backup's row.
		if err := r.Store.MarkScheduleRun(ctx, sc.ID, now); err != nil {
			r.Log.Error("backup: marking a schedule", "schedule", sc.ID, "err", err)
			continue
		}
		if err := start(ctx, sc); err != nil {
			r.Log.Error("backup: scheduled backup did not start", "schedule", sc.ID, "err", err)
		}
	}
}

func (r *Runner) scheduleBusy(ctx context.Context, scheduleID string) bool {
	running, err := r.Store.RunningBackups(ctx)
	if err != nil {
		return false
	}
	for _, b := range running {
		if b.ScheduleID == scheduleID {
			return true
		}
	}
	return false
}
