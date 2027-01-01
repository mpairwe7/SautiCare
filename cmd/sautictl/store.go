package main

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/pg"
)

// requireProductionStoreTLS refuses an unset or misspelt SAUTI_ENV, and an
// unverified store DSN when this operator command runs with
// SAUTI_ENV=production (ADR-0081). Laboratory commands keep sslmode=disable.
func requireProductionStoreTLS(dsn string) error {
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	if senv != "production" {
		return nil
	}
	return pg.RequireVerifiedTLS(dsn)
}

func connectStore(ctx context.Context, dsn, app string, maxConns int32) (*pgxpool.Pool, error) {
	if err := requireProductionStoreTLS(dsn); err != nil {
		return nil, err
	}
	return pg.Connect(ctx, dsn, app, maxConns)
}

func connectWholeStore(ctx context.Context, dsn, app string, maxConns int32) (*pgxpool.Pool, error) {
	if err := requireProductionStoreTLS(dsn); err != nil {
		return nil, err
	}
	return pg.ConnectWholeStore(ctx, dsn, app, maxConns)
}

func dialStore(ctx context.Context, dsn, app string) (*pgx.Conn, error) {
	if err := requireProductionStoreTLS(dsn); err != nil {
		return nil, err
	}
	return pg.Dial(ctx, dsn, app)
}
