package migrations

import (
	"context"

	"go.laravel.com/queue"
)

func createQueueJobsTable(ctx context.Context) error {
	return queue.CreateTables(ctx)
}
