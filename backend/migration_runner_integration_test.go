package passagemigrations

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRunPoolAppliesCleanAndLegacyUpgrades(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL migration integration tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	resetPublicSchema(t, ctx, pool)
	if err := RunPool(ctx, pool); err != nil {
		t.Fatalf("migrate clean database: %v", err)
	}
	assertMigrationState(t, ctx, pool)

	resetPublicSchema(t, ctx, pool)
	legacySlice, err := files.ReadFile("migrations/000001_slice1.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(legacySlice)); err != nil {
		t.Fatalf("create legacy Slice 1 schema: %v", err)
	}
	if err := RunPool(ctx, pool); err != nil {
		t.Fatalf("upgrade legacy Slice 1 schema: %v", err)
	}
	assertMigrationState(t, ctx, pool)
}

func resetPublicSchema(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT ALL ON SCHEMA public TO CURRENT_USER;`); err != nil {
		t.Fatalf("reset test schema: %v", err)
	}
}

func assertMigrationState(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE version IN (1, 2, 3, 4, 5, 6)`).Scan(&count); err != nil {
		t.Fatalf("read migration ledger: %v", err)
	}
	if count != 6 {
		t.Fatalf("got %d migration versions, want 6", count)
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='outbox_events' AND column_name IN ('dead_lettered_at', 'replay_count')`).Scan(&columns); err != nil {
		t.Fatalf("read outbox columns: %v", err)
	}
	if columns != 2 {
		t.Fatalf("got %d outbox reliability columns, want 2", columns)
	}
}
