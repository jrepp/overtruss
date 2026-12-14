// Package outbox detaches cleanup persistence from caller cancellation.
package outbox

import (
	"context"
	"database/sql"
	"time"
)

// Run executes work and writes cleanup state with a bounded detached context.
func Run(ctx context.Context, db *sql.DB, id string) {
	defer func() {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = db.ExecContext(wctx, "UPDATE jobs SET status='DONE' WHERE id=$1", id)
	}()
}
