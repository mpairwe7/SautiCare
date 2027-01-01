package pg

import (
	"strings"
	"testing"
)

func TestProductionDSNRequiresVerifiedTLS(t *testing.T) {
	for _, key := range []string{
		"PGHOST", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD",
		"PGSSLMODE", "PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY", "PGSSLPASSWORD",
		"PGAPPNAME", "PGCONNECT_TIMEOUT", "PGTARGETSESSIONATTRS", "PGSERVICE", "PGSERVICEFILE",
	} {
		t.Setenv(key, "")
	}
	ok := "postgres://op@db.example.ug:5432/sauti?sslmode=verify-full"
	if err := RequireVerifiedTLS(ok); err != nil {
		t.Fatalf("verify-full refused: %v", err)
	}
	for _, dsn := range []string{
		"postgres://op@127.0.0.1:5432/sauti?sslmode=disable",
		"postgres://op@db.example.ug:5432/sauti?sslmode=require",
		"postgres://op@db.example.ug:5432/sauti?sslmode=verify-ca",
		"postgres://op@db.example.ug:5432/sauti",
		"host=db.example.ug,/var/run/postgresql user=op dbname=sauti sslmode=verify-full",
	} {
		if err := RequireVerifiedTLS(dsn); err == nil {
			t.Errorf("accepted %s", dsn)
		} else if !strings.Contains(err.Error(), "verify-full") && !strings.Contains(err.Error(), "host name") && !strings.Contains(err.Error(), "not valid") {
			t.Errorf("%s: %v", dsn, err)
		}
	}
}
