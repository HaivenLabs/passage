// Package passagemigrations applies Passage's embedded, forward-only PostgreSQL migrations.
package passagemigrations

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.up.sql
var files embed.FS

const lockID int64 = 579734726117

func Run(ctx context.Context, databaseURL string) error {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return err
	}
	return RunPool(ctx, pool)
}

func RunPool(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, lockID)
	if _, err = conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(version bigint PRIMARY KEY,name text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	// Normalize the short-lived legacy shell-runner ledger without losing its
	// applied versions. The Go runner is the single migration authority now.
	if _, err = conn.Exec(ctx, `ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS name text; ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS applied_at timestamptz; UPDATE schema_migrations SET name=COALESCE(name,lpad(version::text,6,'0') || '_adopted'),applied_at=COALESCE(applied_at,now()); ALTER TABLE schema_migrations ALTER COLUMN name SET NOT NULL; ALTER TABLE schema_migrations ALTER COLUMN applied_at SET DEFAULT now(); ALTER TABLE schema_migrations ALTER COLUMN applied_at SET NOT NULL`); err != nil {
		return err
	}
	entries, err := fs.Glob(files, "migrations/*.up.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		version, err := versionOf(name)
		if err != nil {
			return err
		}
		var applied bool
		if err = conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if version == 1 {
			complete, empty, err := slice1Baseline(ctx, conn)
			if err != nil {
				return err
			}
			if complete {
				_, err = conn.Exec(ctx, `INSERT INTO schema_migrations(version,name) VALUES($1,$2)`, version, name)
				if err != nil {
					return err
				}
				continue
			}
			if !empty {
				return errors.New("migration 000001 cannot be adopted: partial or incompatible Slice 1 schema")
			}
		}
		sqlBytes, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(sqlBytes)); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version,name) VALUES($1,$2)`, version, name)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
	}
	complete, _, err := slice1Baseline(ctx, conn)
	if err != nil || !complete {
		if err != nil {
			return err
		}
		return errors.New("migration validation failed: Slice 1 schema is incomplete")
	}
	var handoffTables int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM (VALUES(to_regclass('public.applications')),(to_regclass('public.authorization_codes'))) AS required(table_name) WHERE table_name IS NOT NULL`).Scan(&handoffTables); err != nil {
		return err
	}
	if handoffTables != 2 {
		return errors.New("migration validation failed: product handoff schema is incomplete")
	}
	var reliabilityObjects int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM (VALUES
		(to_regclass('public.rate_limit_buckets')),
		(to_regclass('public.outbox_events'))
	) AS required(table_name) WHERE table_name IS NOT NULL`).Scan(&reliabilityObjects); err != nil {
		return err
	}
	if reliabilityObjects != 2 {
		return errors.New("migration validation failed: reliability schema is incomplete")
	}
	var outboxReliabilityColumns int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='outbox_events' AND column_name IN ('dead_lettered_at', 'replay_count')`).Scan(&outboxReliabilityColumns); err != nil {
		return err
	}
	if outboxReliabilityColumns != 2 {
		return errors.New("migration validation failed: outbox reliability columns are incomplete")
	}
	var externalIdentityTables int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM (VALUES(to_regclass('public.external_identities')),(to_regclass('public.external_auth_requests'))) AS required(table_name) WHERE table_name IS NOT NULL`).Scan(&externalIdentityTables); err != nil {
		return err
	}
	if externalIdentityTables != 2 {
		return errors.New("migration validation failed: external identity schema is incomplete")
	}
	var providerConnections bool
	if err = conn.QueryRow(ctx, `SELECT to_regclass('public.identity_provider_connections') IS NOT NULL`).Scan(&providerConnections); err != nil || !providerConnections {
		if err != nil { return err }
		return errors.New("migration validation failed: identity provider connections schema is incomplete")
	}
	return nil
}

func versionOf(name string) (int64, error) {
	name = path.Base(name)
	prefix := strings.SplitN(name, "_", 2)[0]
	version, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid migration filename %q", name)
	}
	return version, nil
}

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func slice1Baseline(ctx context.Context, q queryer) (complete, empty bool, err error) {
	expected := []string{"users", "password_credentials", "one_time_tokens", "organizations", "organization_memberships", "sessions", "products", "product_access_grants", "audit_events", "outbox_events", "idempotency_keys"}
	present := 0
	for _, table := range expected {
		var exists bool
		if err = q.QueryRow(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&exists); err != nil {
			return false, false, err
		}
		if exists {
			present++
		}
	}
	if present == 0 {
		return false, true, nil
	}
	if present != len(expected) {
		return false, false, nil
	}
	var requestHash bool
	if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='idempotency_keys' AND column_name='request_hash')`).Scan(&requestHash); err != nil {
		return false, false, err
	}
	return requestHash, false, nil
}
