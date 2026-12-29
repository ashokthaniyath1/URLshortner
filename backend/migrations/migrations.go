package migrations

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationAdvisoryLockID is a fixed PostgreSQL advisory lock key serializing
// concurrent schema migrations across horizontally scaled replicas at startup.
const migrationAdvisoryLockID int64 = 724819305162490311

//go:embed *.sql
var files embed.FS

// ApplyUp applies all pending *.up.sql migrations in ascending filename order
// while holding a session-scoped PostgreSQL advisory lock to prevent multi-replica races.
func ApplyUp(ctx context.Context, pool *pgxpool.Pool) error {
	return withMigrationLock(ctx, pool, func(conn *pgxpool.Conn) error {
		if err := ensureMigrationsTable(ctx, conn); err != nil {
			return err
		}

		entries, err := files.ReadDir(".")
		if err != nil {
			return fmt.Errorf("read embedded migrations: %w", err)
		}

		var upFiles []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".up.sql") {
				upFiles = append(upFiles, e.Name())
			}
		}
		sort.Strings(upFiles)

		for _, name := range upFiles {
			version := strings.TrimSuffix(name, ".up.sql")
			applied, err := isApplied(ctx, conn, version)
			if err != nil {
				return err
			}
			if applied {
				continue
			}

			sqlBytes, err := files.ReadFile(name)
			if err != nil {
				return fmt.Errorf("read migration %s: %w", name, err)
			}

			tx, err := conn.Begin(ctx)
			if err != nil {
				return fmt.Errorf("begin migration %s: %w", name, err)
			}
			// Disable pool runtime statement_timeout for DDL/backfill inside this migration tx.
			if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("clear statement_timeout for migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("exec migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("record migration %s: %w", version, err)
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("commit migration %s: %w", version, err)
			}
		}
		return nil
	})
}

// ApplyDown rolls back applied migrations in descending filename order
// while holding the session-scoped PostgreSQL advisory lock.
func ApplyDown(ctx context.Context, pool *pgxpool.Pool) error {
	return withMigrationLock(ctx, pool, func(conn *pgxpool.Conn) error {
		if err := ensureMigrationsTable(ctx, conn); err != nil {
			return err
		}

		rows, err := conn.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version DESC`)
		if err != nil {
			return fmt.Errorf("list applied migrations: %w", err)
		}
		var versions []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return fmt.Errorf("scan migration version: %w", err)
			}
			versions = append(versions, v)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate migrations: %w", err)
		}

		for _, version := range versions {
			name := version + ".down.sql"
			sqlBytes, err := files.ReadFile(name)
			if err != nil {
				return fmt.Errorf("read down migration %s: %w", name, err)
			}

			tx, err := conn.Begin(ctx)
			if err != nil {
				return fmt.Errorf("begin down migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("clear statement_timeout for down migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("exec down migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM schema_migrations WHERE version = $1`, version); err != nil {
				_ = tx.Rollback(ctx)
				return fmt.Errorf("delete migration record %s: %w", version, err)
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("commit down migration %s: %w", version, err)
			}
		}
		return nil
	})
}

func withMigrationLock(ctx context.Context, pool *pgxpool.Pool, fn func(conn *pgxpool.Conn) error) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationAdvisoryLockID); err != nil {
		return fmt.Errorf("acquire migration advisory lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, migrationAdvisoryLockID)
	}()

	return fn(conn)
}

func ensureMigrationsTable(ctx context.Context, conn *pgxpool.Conn) error {
	_, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`)
	if err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}
	return nil
}

func isApplied(ctx context.Context, conn *pgxpool.Conn, version string) (bool, error) {
	var exists bool
	err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check migration %s: %w", version, err)
	}
	return exists, nil
}
