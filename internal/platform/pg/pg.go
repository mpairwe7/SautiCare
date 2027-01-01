// Package pg holds the PostgreSQL adapters' shared pieces: the five store
// names and connection-pool construction. Each store is a separate database
// with its own owner and runtime roles (spec §6.1, ADR-0006).
package pg

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"sautihealth.com/sauti/internal/platform/metrics"
)

// Store names one of the five separate data stores.
type Store string

const (
	StoreOperational Store = "operational"
	StoreAudit       Store = "audit"
	StoreAnalytic    Store = "analytic"
	StoreLinkage     Store = "linkage"
	StoreMedia       Store = "media"
)

// Stores lists all five stores in a stable order.
func Stores() []Store {
	return []Store{StoreOperational, StoreAudit, StoreAnalytic, StoreLinkage, StoreMedia}
}

// Owner returns the migration-owner role of a store.
func (s Store) Owner() string {
	return map[Store]string{
		StoreOperational: "op_owner", StoreAudit: "audit_owner", StoreAnalytic: "an_owner",
		StoreLinkage: "lk_owner", StoreMedia: "md_owner",
	}[s]
}

// RuntimeRoles returns the least-privilege login roles of a store.
func (s Store) RuntimeRoles() []string {
	switch s {
	case StoreOperational:
		return []string{"op_intake", "op_ivr", "op_dispatch", "op_console", "op_session", "op_payments",
			"op_relay", "op_pseudonymiser", "op_retention", "op_readonly"}
	case StoreAudit:
		return []string{"audit_appender", "audit_reader"}
	case StoreAnalytic:
		return []string{"an_writer", "an_reader"}
	case StoreLinkage:
		return []string{"lk_writer", "lk_reader"}
	case StoreMedia:
		return []string{"md_writer", "md_reader"}
	}
	return nil
}

// serverKeepalives make the server probe this session's client. A host that
// loses power closes nothing, so the server would keep its session, with the
// leader lock or the table locks it holds, for about two hours (F-15). With
// these it gives up after about 11 s. An ordinary role may set them in the
// startup packet; over a Unix socket the server ignores them.
var serverKeepalives = map[string]string{
	"tcp_keepalives_idle":     "5",     // seconds
	"tcp_keepalives_interval": "2",     // seconds
	"tcp_keepalives_count":    "3",     // probes
	"tcp_user_timeout":        "10000", // milliseconds
}

// Dial opens one connection outside a pool, for work that holds locks but is
// not a service (a migration, a gazetteer load).
func Dial(ctx context.Context, dsn, appName string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, HideDSN(err)
	}
	cfg.ConnectTimeout = 5 * time.Second
	cfg.RuntimeParams["application_name"] = appName
	maps.Copy(cfg.RuntimeParams, serverKeepalives)
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pg: connect: %w", err)
	}
	return conn, nil
}

// ErrDSN is what a connection string that does not parse is reported as.
var ErrDSN = errors.New("pg: the connection string is not valid (it is not shown: it may hold a password)")

// HideDSN returns err, or ErrDSN if err is about a connection string that does
// not parse. That error quotes the string, and pgx masks a password there only
// in its usual spellings: with password = '...' it is printed (F-49).
func HideDSN(err error) error {
	if _, ok := errors.AsType[*pgconn.ParseConfigError](err); ok {
		return ErrDSN
	}
	return err
}

// Connect opens a pool with a statement timeout, so no query on the dispatch
// path can hang indefinitely (spec §7.5), and an application_name for
// pg_stat_activity.
func Connect(ctx context.Context, dsn, appName string, maxConns int32) (*pgxpool.Pool, error) {
	return connect(ctx, dsn, appName, maxConns, 5*time.Second)
}

// WholeStore is the limit of a statement that reads a whole store: a check at night
// has to end on a large store too (sautictl verify-coverage).
const WholeStore = 30 * time.Minute

// ConnectWholeStore is Connect with that limit.
func ConnectWholeStore(ctx context.Context, dsn, appName string, maxConns int32) (*pgxpool.Pool, error) {
	return connect(ctx, dsn, appName, maxConns, WholeStore)
}

func connect(ctx context.Context, dsn, appName string, maxConns int32, statement time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, HideDSN(err)
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	cfg.ConnConfig.RuntimeParams["application_name"] = appName
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(statement.Milliseconds(), 10)
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "30000"
	maps.Copy(cfg.ConnConfig.RuntimeParams, serverKeepalives)
	cfg.HealthCheckPeriod = 10 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pg: connect: %w", err)
	}
	return pool, nil
}

// ExportPool exports how many of the pool's connections are in use. When they
// all are, every callback and every pass waits for one, and nothing else shows
// it until deadlines start to pass.
func ExportPool(reg *metrics.Registry, pool *pgxpool.Pool) {
	reg.GaugeFunc("sauti_db_connections_in_use", "Operational store connections in use.",
		func() float64 { return float64(pool.Stat().AcquiredConns()) })
	reg.GaugeFunc("sauti_db_connections_max", "Operational store connections this process may use.",
		func() float64 { return float64(pool.Stat().MaxConns()) })
}
