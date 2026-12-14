package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Fork: `orbit improvements` opens the database Beside a serving Orbit. On SQLite it does not take the server's
// <database>.lock (a second owner is still refused), sees the server's writes, and never creates a missing file.
func TestSqliteBesideOpensNextToTheServer(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "orbit.sqlite")
	server := NewConfig(path)
	server.Access = Shared
	serving, err := Open(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	defer serving.Close()
	if _, err := serving.Pool().Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, server); !errors.Is(err, ErrOwned) {
		t.Fatalf("a second server: %v", err)
	}

	beside := NewConfig(path)
	beside.Access = Beside
	cli, err := Open(ctx, beside)
	if err != nil {
		t.Fatalf("the CLI next to the server: %v", err)
	}
	defer cli.Close()
	tx, err := cli.ImmediateTransaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO t (id) VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := serving.Pool().QueryRow("SELECT COUNT(*) FROM t").Scan(&count); err != nil || count != 1 {
		t.Fatalf("the server sees %d rows (%v)", count, err)
	}
	// Closing the CLI keeps the server's lock.
	cli.Close()
	if _, err := Open(ctx, server); !errors.Is(err, ErrOwned) {
		t.Fatalf("after the CLI closed, a second server: %v", err)
	}

	missing := NewConfig(filepath.Join(t.TempDir(), "missing.sqlite"))
	missing.Access = Beside
	if database, err := Open(ctx, missing); err == nil {
		database.Close()
		t.Fatal("Beside created a missing database")
	}
	if _, err := os.Stat(missing.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the missing database: %v", err)
	}
}

// With ORBIT_TEST_POSTGRES_URL: Beside opens next to serving servers (shared lock), and a restore (exclusive)
// waits for it.
func TestPostgresBesideOpensNextToTheServer(t *testing.T) {
	serverURL := os.Getenv("ORBIT_TEST_POSTGRES_URL")
	if serverURL == "" {
		t.Skip("ORBIT_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("orbit_go_t_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, serverURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE template0 ENCODING 'UTF8' "+
		"LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' LOCALE 'C.UTF-8'"); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	url := serverURL[:strings.LastIndex(serverURL, "/")+1] + name

	server := NewConfig(t.TempDir() + "/orbit.sqlite")
	server.PostgresURL, server.Access = url, Shared
	serving, err := Open(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	defer serving.Close()
	beside := server
	beside.Access = Beside
	cli, err := Open(ctx, beside)
	if err != nil {
		t.Fatalf("the CLI next to the server: %v", err)
	}
	defer cli.Close()
	exclusive := server
	exclusive.Access = Exclusive
	if _, err := Open(ctx, exclusive); !errors.Is(err, ErrOwned) {
		t.Fatalf("an exclusive open next to them: %v", err)
	}
}
