package pg

import (
	"crypto/tls"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RequireVerifiedTLS reports whether a production DSN verifies the server
// certificate and host name on every address it may try. Laboratory DSNs may
// still use sslmode=disable. A Unix-socket fallback has no TLS config, so
// production refuses it.
func RequireVerifiedTLS(dsn string) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return HideDSN(err)
	}
	if err := verifiedTLS(cfg.TLSConfig); err != nil {
		return err
	}
	for _, fb := range cfg.Fallbacks {
		if err := verifiedTLS(fb.TLSConfig); err != nil {
			return err
		}
	}
	return nil
}

func verifiedTLS(cfg *tls.Config) error {
	if cfg == nil {
		return errors.New("pg: production requires sslmode=verify-full")
	}
	if cfg.InsecureSkipVerify {
		return errors.New("pg: production requires sslmode=verify-full, which checks the server certificate and host name")
	}
	if cfg.ServerName == "" {
		return fmt.Errorf("pg: production TLS needs a host name to verify")
	}
	return nil
}
