package jobs

var All = []any{
	SweepExpiredHolds{},
	SyncATSFeeds{},
	SyncScrapeTargets{},
	ExpireStaleVacancies{},
}
