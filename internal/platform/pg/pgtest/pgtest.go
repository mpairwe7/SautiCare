// Package pgtest gives integration tests a real PostgreSQL 18 server.
//
// If SAUTI_TEST_PG_DSN is set (CI: an official postgres:18.7 service
// container) it is used as the superuser DSN. Otherwise an embedded
// PostgreSQL 18.6 is started once per test binary; packages call
// pgtest.Main from TestMain so it is stopped afterwards (ADR-0012).
//
// Every Cluster call bootstraps the five stores under a random database
// suffix and migrates them, so tests never share state.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"sautihealth.com/sauti/db"
	"sautihealth.com/sauti/internal/audit"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/bootstrap"
	"sautihealth.com/sauti/internal/platform/pg/migrate"
)

// Deadlines for the harness's own database calls, so a held advisory lock
// or a stalled server fails the test promptly instead of hanging it until
// the test binary times out.
const (
	setupTimeout   = 2 * time.Minute  // bootstrap and migration of one cluster
	connectTimeout = 30 * time.Second // one connection, or one statement on it
	testTimeout    = 2 * time.Minute  // one test's own database calls (Context)
)

var (
	once         sync.Once
	adminURL     string
	rolePassword string
	startErr     error
	server       *embeddedpostgres.EmbeddedPostgres
	workDir      string
)

func randomSecret() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Main runs the tests and stops the embedded server, if one was started.
func Main(m *testing.M) {
	code := m.Run()
	if server != nil {
		_ = server.Stop()
	}
	if workDir != "" {
		_ = os.RemoveAll(workDir)
	}
	os.Exit(code)
}

func freePort() (uint32, error) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return uint32(l.Addr().(*net.TCPAddr).Port), nil //nolint:gosec // TCP ports fit in 16 bits
}

func start() {
	if v := os.Getenv("SAUTI_TEST_PG_DSN"); v != "" {
		// A shared server: roles are server-global, so every test process
		// must use the same role password (CI derives it from the run ID).
		rolePassword = os.Getenv("SAUTI_TEST_ROLE_PASSWORD")
		if rolePassword == "" {
			startErr = fmt.Errorf("pgtest: SAUTI_TEST_ROLE_PASSWORD is required with SAUTI_TEST_PG_DSN (roles are shared by all test processes)")
			return
		}
		adminURL = v
		return
	}
	// A private embedded server: random credentials for this process only.
	rolePassword = randomSecret()
	superPassword := randomSecret()
	port, err := freePort()
	if err != nil {
		startErr = err
		return
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	workDir, err = os.MkdirTemp("", "sauti-pgtest-")
	if err != nil {
		startErr = err
		return
	}
	cfg := embeddedpostgres.DefaultConfig().
		Version(embeddedpostgres.V18).
		Port(port).
		Username("postgres").
		Password(superPassword).
		Database("postgres").
		CachePath(filepath.Join(cache, "sauti", "embedded-postgres")).
		RuntimePath(filepath.Join(workDir, "runtime")).
		DataPath(filepath.Join(workDir, "data")).
		StartTimeout(90 * time.Second).
		Logger(io.Discard)
	server = embeddedpostgres.NewDatabase(cfg)
	if err := server.Start(); err != nil {
		startErr = fmt.Errorf("pgtest: start embedded PostgreSQL: %w", err)
		return
	}
	adminURL = (&url.URL{Scheme: "postgres", User: url.UserPassword("postgres", superPassword),
		Host: fmt.Sprintf("127.0.0.1:%d", port), Path: "/postgres", RawQuery: "sslmode=disable"}).String()
}

// RolePassword returns the login password of every Sauti role on the test server.
func RolePassword(tb testing.TB) string {
	tb.Helper()
	AdminURL(tb)
	return rolePassword
}

// AdminURL returns the superuser DSN of the test server.
func AdminURL(tb testing.TB) string {
	tb.Helper()
	once.Do(start)
	if startErr != nil {
		tb.Fatal(startErr)
	}
	return adminURL
}

func withUserDB(base, user, password, dbname string) string {
	u, err := url.Parse(base)
	if err != nil {
		panic(fmt.Sprintf("pgtest: admin DSN must be a URL: %v", err))
	}
	u.User = url.UserPassword(user, password)
	u.Path = "/" + dbname
	return u.String()
}

func connect(tb testing.TB, dsn string) *pgx.Conn {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		tb.Fatalf("pgtest: connect: %v", err)
	}
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		_ = c.Close(ctx)
	})
	return c
}

// Connect opens a connection for one test. Connecting is bounded, and the
// connection is closed at cleanup on a fresh bounded context, so neither can
// hang the test binary.
func Connect(tb testing.TB, dsn string) *pgx.Conn {
	tb.Helper()
	return connect(tb, dsn)
}

// Context returns the context for one test's own database calls —
// connections, statements, bootstrap and migration runs. It has a deadline
// (testTimeout), so a held advisory lock or a stalled server fails the test
// instead of hanging it until the binary's timeout, and it ends with the
// test. It is cancelled before cleanup functions run: cleanup needs a fresh
// bounded context of its own.
func Context(tb testing.TB) context.Context {
	tb.Helper()
	ctx, cancel := context.WithTimeout(tb.Context(), testTimeout)
	tb.Cleanup(cancel)
	return ctx
}

// AdminConn returns a superuser connection to the maintenance database.
func AdminConn(tb testing.TB) *pgx.Conn {
	tb.Helper()
	return connect(tb, AdminURL(tb))
}

// RandomSuffix returns a database-name suffix unique to one test.
func RandomSuffix() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return "_t" + hex.EncodeToString(b)
}

// EmptyDB creates an empty database owned by the superuser and returns its DSN.
func EmptyDB(tb testing.TB) string {
	tb.Helper()
	admin := AdminConn(tb)
	name := "sauti_empty" + RandomSuffix()
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { dropDB(tb, name) })
	u, _ := url.Parse(AdminURL(tb))
	u.Path = "/" + name
	return u.String()
}

func dropDB(tb testing.TB, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	c, err := pgx.Connect(ctx, AdminURL(tb))
	if err != nil {
		return
	}
	defer func() { _ = c.Close(ctx) }()
	_, _ = c.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
}

// DropDatabases drops bootstrap-created databases.
func DropDatabases(tb testing.TB, dbs map[pg.Store]string) {
	for _, name := range dbs {
		dropDB(tb, name)
	}
}

// TestCluster is one isolated, migrated five-store environment.
type TestCluster struct {
	admin string
	dbs   map[pg.Store]string
}

// Cluster bootstraps and migrates the five stores for one test.
func Cluster(tb testing.TB) *TestCluster {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	admin := AdminConn(tb)
	dbs, err := bootstrap.Run(ctx, admin, bootstrap.Options{Suffix: RandomSuffix(), Password: RolePassword(tb), Env: "test"})
	if err != nil {
		tb.Fatalf("pgtest: bootstrap: %v", err)
	}
	tb.Cleanup(func() { DropDatabases(tb, dbs) })
	c := &TestCluster{admin: AdminURL(tb), dbs: dbs}
	for _, s := range pg.Stores() {
		fsys, err := db.Migrations(string(s))
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := migrate.Run(ctx, c.Owner(tb, s), string(s), fsys); err != nil {
			tb.Fatalf("pgtest: migrate %s: %v", s, err)
		}
	}
	tb.Cleanup(func() { c.noAuditGaps(tb) })
	return c
}

// oddities are the records and entries that do not agree, but for those that a
// test meant (Rewrite).
const oddities = `SELECT g.event_id, g.problem || ' ' || g.event_type || ' ' || g.event_id AS says
	  FROM op.audit_gaps('2000-01-01', now() + interval '1 day') g
	 WHERE NOT EXISTS (SELECT 1 FROM op.pgtest_meant m WHERE m.id = g.event_id)`

const meant = "CREATE TABLE IF NOT EXISTS op.pgtest_meant (id uuid PRIMARY KEY)"

// noAuditGaps fails a test that left a record without its audit entry, or with
// another (ADR-0071): whatever the test did, the ledger must be able to tell.
func (c *TestCluster) noAuditGaps(tb testing.TB) {
	if tb.Failed() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	if err := pgx.BeginFunc(ctx, c.Owner(tb, pg.StoreOperational), func(tx pgx.Tx) error { return agree(ctx, tx) }); err != nil {
		tb.Errorf("pgtest: %v", err)
	}
}

func agree(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, meant); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT says FROM ("+oddities+" LIMIT 10) o")
	if err != nil {
		return err
	}
	gaps, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(gaps) > 0 {
		return fmt.Errorf("records and audit entries that do not agree: %v", gaps)
	}
	rows, err = tx.Query(ctx, "SELECT DISTINCT type FROM op.audit_records r WHERE NOT EXISTS (SELECT 1 FROM op.pgtest_meant m WHERE m.id = r.id)")
	if err != nil {
		return err
	}
	types, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if i := slices.IndexFunc(types, func(t string) bool { return !audit.KnownType(t) }); err == nil && i >= 0 {
		err = fmt.Errorf("internal/audit does not know the type %s, so sautictl verify-coverage would not show it", types[i])
	}
	return err
}

// Database returns the database name of a store.
func (c *TestCluster) Database(s pg.Store) string { return c.dbs[s] }

// DSN returns a DSN for role connecting to store's database.
func (c *TestCluster) DSN(s pg.Store, role string) string {
	return withUserDB(c.admin, role, rolePassword, c.dbs[s])
}

// Owner returns a connection as the store's owner role.
func (c *TestCluster) Owner(tb testing.TB, s pg.Store) *pgx.Conn {
	tb.Helper()
	return connect(tb, c.DSN(s, s.Owner()))
}

// Rewrite changes a log or the outbox as only their owner can: with the triggers
// that protect them switched off. The records that it leaves without their entry, and only those,
// are left out of the check at the end of the test. It fails if it changes nothing.
// incident_events is partitioned by recorded_at, so a rewrite of that time can
// move a row into another month. PostgreSQL then inserts the row again, and
// insert triggers that police a new event must not treat that move as one.
func Rewrite(ctx context.Context, owner *pgx.Conn, sql string, args ...any) (pgconn.CommandTag, error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	var tag pgconn.CommandTag
	err := pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		if err := agree(ctx, tx); err != nil {
			return fmt.Errorf("before the change: %w", err)
		}
		if _, err := tx.Exec(ctx, "ALTER TABLE op.incident_events DISABLE TRIGGER USER; ALTER TABLE op.outbox DISABLE TRIGGER USER; ALTER TABLE op.control_changes DISABLE TRIGGER USER"); err != nil {
			return err
		}
		var err error
		if tag, err = tx.Exec(ctx, sql, args...); err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("changed nothing")
		}
		_, err = tx.Exec(ctx, "ALTER TABLE op.incident_events ENABLE TRIGGER USER; ALTER TABLE op.outbox ENABLE TRIGGER USER; ALTER TABLE op.control_changes ENABLE TRIGGER USER; INSERT INTO op.pgtest_meant SELECT DISTINCT event_id FROM ("+oddities+") o")
		return err
	})
	return tag, err
}

// Superuser returns a superuser connection to the store's database, for
// tests that simulate a malicious administrator (tamper detection).
func (c *TestCluster) Superuser(tb testing.TB, s pg.Store) *pgx.Conn {
	tb.Helper()
	u, _ := url.Parse(c.admin)
	u.Path = "/" + c.dbs[s]
	return connect(tb, u.String())
}
