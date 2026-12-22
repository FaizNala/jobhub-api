package jobs

var All = []any{
	SweepExpiredHolds{},
	ExpireSubscriptions{},
	SyncATSFeeds{},
	SyncScrapeTargets{},
	ExpireStaleVacancies{},
}
