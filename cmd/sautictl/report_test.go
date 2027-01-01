package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestLoadReportGatesStayLaboratory(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	g, err := loadReportGates("../../config")
	if err != nil {
		t.Fatal(err)
	}
	if g.Environment != "dev" || !g.Laboratory || g.ProductionReady || g.ProtocolStatus != "pending" ||
		g.SpeechAssist || len(g.GatedFlagsOn) != 0 {
		t.Fatalf("report gates = %+v", g)
	}
}

func TestReportMoHSP2Command(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main([]string{"report"}, &out, &errOut); code == 0 {
		t.Fatal("missing subcommand succeeded")
	}
	errOut.Reset()
	if code := Main([]string{"report", "moh-sp2", "--dsn", "postgres://x", "--fy", "bad"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "invalid fiscal year") {
		t.Fatalf("bad FY: code=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main([]string{"report", "moh-sp2", "--dsn", "postgres://x", "--fy", "FY2026/27", "--format", "xml"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "json or csv") {
		t.Fatalf("bad format: code=%d err=%q", code, errOut.String())
	}
	for _, mc := range []string{"0", "4", "-1"} {
		errOut.Reset()
		if code := Main([]string{"report", "moh-sp2", "--dsn", "postgres://x", "--fy", "FY2026/27", "--min-cell", mc}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "--min-cell") {
			t.Fatalf("min-cell %s: code=%d err=%q", mc, code, errOut.String())
		}
	}
}

func TestReportRefusesUnverifiedProductionDSN(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	var out, errOut bytes.Buffer
	if code := Main([]string{"report", "moh-sp2", "--dsn", "postgres://op@127.0.0.1:1/sauti?sslmode=disable", "--fy", "FY2026/27"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "verify-full") {
		t.Fatalf("production disable DSN: code=%d err=%q", code, errOut.String())
	}
}

func TestStoreCommandRequiresEnvironment(t *testing.T) {
	for _, senv := range []string{"", "Production", "prod"} {
		t.Setenv("SAUTI_ENV", senv)
		var out, errOut bytes.Buffer
		if code := Main([]string{"verify-projections", "--dsn", "postgres://op@127.0.0.1:1/sauti?sslmode=disable"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "SAUTI_ENV") {
			t.Fatalf("SAUTI_ENV=%q: code=%d err=%q", senv, code, errOut.String())
		}
	}
}

func TestBootstrapRefusesProductionBeforeConnect(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_DEV_DB_PASSWORD", "x")
	var out, errOut bytes.Buffer
	if code := Main([]string{"dev-bootstrap", "--admin-dsn", "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "forbidden in production") {
		t.Fatalf("production bootstrap: code=%d err=%q", code, errOut.String())
	}
}

func TestReportFinancingCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main([]string{"report", "financing", "--fy", "FY2026/27"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "--dsn") {
		t.Fatalf("missing dsn: code=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main([]string{"report", "financing", "--dsn", "postgres://x", "--fy", "FY2026/27", "--rates", "/no/such/rates.yaml"}, &out, &errOut); code == 0 {
		t.Fatalf("missing rates file succeeded")
	}
	errOut.Reset()
	if code := Main([]string{"report", "financing", "--dsn", "postgres://x", "--fy", "FY2026/27", "--format", "csv"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "--format") {
		t.Fatalf("bad format: code=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main([]string{"report", "financing", "--dsn", "postgres://x", "--fy", "FY2026/27", "--months", "-1"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "--months") {
		t.Fatalf("negative months: code=%d err=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := Main([]string{"report", "financing", "--dsn", "postgres://x", "--fy", "FY2026/27", "--trained", "-1"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "--trained") {
		t.Fatalf("negative trained: code=%d err=%q", code, errOut.String())
	}
}
