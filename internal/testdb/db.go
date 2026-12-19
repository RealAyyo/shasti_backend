// Package testdb isolates each integration test in a separate local schema.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run local PostgreSQL integration tests")
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal("bad test database URL")
	}
	c := config.ConnConfig
	if (c.Host != "localhost" && c.Host != "127.0.0.1" && c.Host != "::1") || !strings.HasSuffix(c.Database, "_test") || len(c.Fallbacks) > 1 {
		t.Fatal("expected localhost and a database ending in _test")
	}
	for _, fallback := range c.Fallbacks {
		if fallback.Host != c.Host {
			t.Fatal("unexpected fallback host")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	var b [12]byte
	rand.Read(b[:])
	schema := "shasti_" + hex.EncodeToString(b[:])
	if _, err := admin.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "drop schema "+schema+" cascade"); err != nil {
			t.Error(err)
		}
	})
	config = config.Copy()
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.ConnConfig.RuntimeParams["application_name"] = schema
	config.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		until := time.Now().Add(2 * time.Second)
		for pool.Stat().AcquiredConns() > 0 && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Errorf("connections still acquired: %d", pool.Stat().AcquiredConns())
			return
		}
		var leaked int
		if err := admin.QueryRow(context.Background(), "select count(*) from pg_stat_activity where application_name=$1 and state like 'idle in transaction%'", schema).Scan(&leaked); err != nil || leaked != 0 {
			t.Errorf("idle transactions %d, error %v", leaked, err)
		}
		pool.Close()
	})
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
