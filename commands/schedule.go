package commands

import (
	"context"

	"go.laravel.com/schedule"

	"app/jobs"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("inspire").Hourly()
	s.Job(jobs.SweepExpiredHolds{}).EveryFiveMinutes()
	s.Job(jobs.ExpireSubscriptions{}).Daily()
	s.Job(jobs.SyncATSFeeds{}).EverySixHours()
	s.Job(jobs.SyncScrapeTargets{}).EveryTwoHours()
	s.Job(jobs.ExpireStaleVacancies{}).Daily()
}
