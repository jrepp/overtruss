// Package outbox writes terminal status on a potentially canceled context.
package outbox

import (
	"context"
	"database/sql"
)

// Run executes work and writes cleanup state using the caller's context.
func Run(ctx context.Context, db *sql.DB, id string) {
	defer func() {
		_, _ = db.ExecContext(ctx, "UPDATE jobs SET status='DONE' WHERE id=$1", id)
	}()
}
