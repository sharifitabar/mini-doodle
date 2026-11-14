package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The demo user and calendar that the README examples use. The Java service seeds the same ids.
var (
	DemoUserID     = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	DemoCalendarID = uuid.MustParse("11111111-1111-1111-1111-111111111112")
)

// SeedDemoData creates the demo user and calendar. It creates no time slot, and it changes
// nothing when the rows exist.
func SeedDemoData(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			"INSERT INTO users (id, display_name) VALUES ($1, 'Demo User') ON CONFLICT DO NOTHING",
			DemoUserID); err != nil {
			return fmt.Errorf("seed demo user: %w", err)
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO calendars (id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING",
			DemoCalendarID, DemoUserID); err != nil {
			return fmt.Errorf("seed demo calendar: %w", err)
		}
		return nil
	})
}
