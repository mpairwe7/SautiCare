package main

import (
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"sautihealth.com/sauti/internal/triage"
)

// The tests that give no --dsn must not reach a database that the person who
// runs them has set.
func init() { _ = os.Unsetenv("SAUTI_DSN") }

func TestUnknownCommandPrintsUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Main([]string{"nope"}, &out, &errOut); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "verify-ledger") {
		t.Fatalf("usage missing commands: %s", errOut.String())
	}
}

func TestKeygenRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	var out, errOut bytes.Buffer
	if code := Main([]string{"dev-keygen", "--dir", t.TempDir()}, &out, &errOut); code != 1 {
		t.Fatalf("exit = %d, want 1 (%s)", code, errOut.String())
	}
}

func TestDemoNeedsAServer(t *testing.T) {
	t.Setenv("SAUTI_TEST_PG_DSN", "")
	var out, errOut bytes.Buffer
	if code := Main([]string{"demo", "m0"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "admin-dsn") {
		t.Fatalf("exit = %d, err = %s", code, errOut.String())
	}
}

// Without the write-once witness, a database owner's rewrite is undetectable
// (review finding C1): verify-ledger must demand it or an explicit opt-out.
func TestVerifyLedgerRequiresWitnessOrExplicitOptOut(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := Main([]string{"dev-keygen", "--dir", dir}, &out, &errOut); code != 0 {
		t.Fatalf("keygen: %s", errOut.String())
	}
	errOut.Reset()
	code := Main([]string{"verify-ledger", "--dsn", "postgres://x@127.0.0.1:1/x", "--devkeys-dir", dir}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "--witness-dir is required") {
		t.Fatalf("exit=%d err=%s", code, errOut.String())
	}
}

// A malformed gazetteer is refused before any database connection, so a
// typo can never reach the store.
func TestGazetteerLoadValidatesBeforeConnecting(t *testing.T) {
	bad := t.TempDir() + "/g.yaml"
	if err := os.WriteFile(bad, []byte("version: v\nstatus: draft\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := Main([]string{"gazetteer", "load", "--file", bad, "--dsn", "postgres://invalid.invalid/x"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "status") {
		t.Fatalf("exit = %d, err = %s", code, errOut.String())
	}
	if code := Main([]string{"gazetteer", "load", "--file", "../../config/gated/gazetteer.yaml"}, &out, &errOut); code != 1 ||
		!strings.Contains(errOut.String(), "--dsn") {
		t.Fatalf("missing --dsn: exit = %d, err = %s", code, errOut.String())
	}
}

// keygen then sign produces a signature that the triage loader accepts under
// the printed key; keygen never overwrites an existing key file.
func TestTriageKeygenAndSign(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	dir := t.TempDir()
	keyFile := dir + "/triage.key"
	var out, errOut bytes.Buffer
	if code := Main([]string{"triage", "keygen", "--out", keyFile, "--key-id", "dev-triage-test"}, &out, &errOut); code != 0 {
		t.Fatalf("keygen: %d %s", code, errOut.String())
	}
	pub := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(out.String()), "dev-triage-test:"))
	if code := Main([]string{"triage", "keygen", "--out", keyFile, "--key-id", "dev-triage-test"}, &out, &errOut); code != 1 {
		t.Fatal("keygen overwrote an existing key")
	}
	rules, err := os.ReadFile("../../internal/triage/testdata/minimal.yaml")
	if err != nil {
		t.Fatal(err)
	}
	bundle := dir + "/rules.yaml"
	if err := os.WriteFile(bundle, rules, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := Main([]string{"triage", "sign", "--key", keyFile, "--key-id", "dev-triage-test", "--rules", bundle}, &out, &errOut); code != 0 {
		t.Fatalf("sign: %d %s", code, errOut.String())
	}
	sig, err := os.ReadFile(bundle + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := triage.DecodeTrustedKeys(map[string]string{"dev-triage-test": pub})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := triage.Load(rules, sig, keys); err != nil {
		t.Fatalf("signed bundle does not load: %v", err)
	}
}

func TestTriageKeygenRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	var out, errOut bytes.Buffer
	if code := Main([]string{"triage", "keygen", "--out", t.TempDir() + "/k", "--key-id", "dev-x"}, &out, &errOut); code != 1 {
		t.Fatalf("exit = %d", code)
	}
}

// A split names the survivor, the member and the coordinator's staff
// identity; anything malformed is refused before any connection.
func TestIncidentSplitValidatesBeforeConnecting(t *testing.T) {
	good := "0195f3a2-7c1e-7d4b-9a10-2b3c4d5e6f70"
	for _, args := range [][]string{
		{"incident", "split", "--dsn", "postgres://invalid.invalid/x", "--survivor", "x", "--member", good, "--staff", good},
		{"incident", "split", "--dsn", "postgres://invalid.invalid/x", "--survivor", good, "--member", good, "--staff", good},
		{"incident", "split", "--dsn", "postgres://invalid.invalid/x", "--survivor", good, "--member", "0195f3a2-7c1e-7d4b-9a10-2b3c4d5e6f71"},
		{"incident", "split", "--survivor", good, "--member", "0195f3a2-7c1e-7d4b-9a10-2b3c4d5e6f71", "--staff", good},
	} {
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut); code != 1 || strings.Contains(errOut.String(), "invalid.invalid") {
			t.Errorf("%v: exit %d, %s", args, code, errOut.String())
		}
	}
}

// Responder registration from the CLI is for development and tests only, and
// validates its input before any connection.
func TestResponderCommandsRefuseProductionAndValidate(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	var out, errOut bytes.Buffer
	if code := Main([]string{"responder", "add", "--dsn", "postgres://invalid.invalid/x"}, &out, &errOut); code != 1 ||
		strings.Contains(errOut.String(), "invalid.invalid") {
		t.Fatalf("production: exit %d, %s", code, errOut.String())
	}
	t.Setenv("SAUTI_ENV", "dev")
	for _, args := range [][]string{
		{"responder", "add", "--dsn", "postgres://invalid.invalid/x", "--role", "doctor", "--name", "A", "--phone", "0772000123", "--ward", "w01", "--stage", "w01_stage_a"},
		{"responder", "add", "--dsn", "postgres://invalid.invalid/x", "--role", "vht", "--name", "A", "--phone", "12", "--ward", "w01", "--stage", "w01_stage_a"},
		{"responder", "available", "--dsn", "postgres://invalid.invalid/x", "--id", "not-a-uuid"},
	} {
		out.Reset()
		errOut.Reset()
		if code := Main(args, &out, &errOut); code != 1 || strings.Contains(errOut.String(), "invalid.invalid") {
			t.Errorf("%v: exit %d, %s", args, code, errOut.String())
		}
	}
}

// O6: in production, suspending dispatch is refused while the message
// callers get during a suspension awaits the Medical Director's and PI's
// approval; arguments are validated before any connection.
func TestDispatchCommandsGateAndValidate(t *testing.T) {
	staff := "0195f3a2-7c1e-7d4b-9a10-2b3c4d5e6f70"
	t.Setenv("SAUTI_ENV", "production")
	var out, errOut bytes.Buffer
	code := Main([]string{"dispatch", "suspend", "--dsn", "postgres://invalid.invalid/x", "--config", "../../config",
		"--reason", "coordinator_decision", "--staff", staff}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "dispatch_suspended") || strings.Contains(errOut.String(), "invalid.invalid") {
		t.Fatalf("production with a pending message: exit %d, %s", code, errOut.String())
	}
	t.Setenv("SAUTI_ENV", "dev")
	for _, args := range [][]string{
		{"dispatch", "suspend", "--dsn", "postgres://invalid.invalid/x", "--reason", "Because I said so", "--staff", staff},
		{"dispatch", "resume", "--dsn", "postgres://invalid.invalid/x", "--reason", "reviewed", "--staff", "nobody"},
		{"dispatch", "resume", "--dsn", "postgres://invalid.invalid/x", "--reason", "reviewed"},
		{"dispatch", "pause"},
	} {
		out.Reset()
		errOut.Reset()
		if code := Main(args, &out, &errOut); code == 0 || strings.Contains(errOut.String(), "invalid.invalid") {
			t.Errorf("%v: exit %d, %s", args, code, errOut.String())
		}
	}
}

// question is what the last confirmation asked.
var question bytes.Buffer

// atTerminal types in at the operator's terminal; nil is no terminal.
func atTerminal(t *testing.T, in io.Reader) {
	t.Helper()
	was := operator
	question.Reset()
	operator = func() (io.Reader, io.Writer) { return in, &question }
	t.Cleanup(func() { operator = was })
}

// F-70: help is no failure, and lists the commands in order.
func TestHelpSucceeds(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"dispatch", "status", "-h"}} {
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut); code != 0 {
			t.Errorf("%v: exit %d, %s", args, code, errOut.String())
		}
		if len(args) > 1 {
			continue
		}
		at := -1
		for _, name := range slices.Sorted(maps.Keys(commands)) {
			i := strings.Index(out.String(), "\n  "+name+" ")
			if i <= at {
				t.Fatalf("%s is missing or out of order:\n%s", name, out.String())
			}
			at = i
		}
	}
	for name, c := range commands {
		for _, h := range []string{"-h", "--help"} {
			var out, errOut bytes.Buffer
			if code := Main([]string{name, h}, &out, &errOut); code != 0 || !strings.Contains(out.String(), name+" "+c.usage) || errOut.Len() > 0 {
				t.Errorf("%s %s: exit %d, %s%s", name, h, code, out.String(), errOut.String())
			}
		}
	}
	var out, errOut bytes.Buffer
	if code := Main([]string{"nonsense"}, &out, &errOut); code != 2 {
		t.Errorf("an unknown command: exit %d", code)
	}
}

// F-49: the DSN may come from SAUTI_DSN, and help never prints it.
func TestTheDSNFromTheEnvironmentIsNotPrinted(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	t.Setenv("SAUTI_DSN", "postgres://op:hunter2@127.0.0.1:1/x")
	fs := flags("x")
	var help bytes.Buffer
	fs.SetOutput(&help)
	dsn := dsnFlag(fs, "a store")
	if fs.PrintDefaults(); strings.Contains(help.String(), "hunter2") {
		t.Fatalf("help prints the password: %s", help.String())
	}
	if err := fs.Parse(nil); err != nil || !strings.Contains(*dsn, "hunter2") {
		t.Fatalf("no --dsn: %q, %v", *dsn, err)
	}
	if err := fs.Parse([]string{"--dsn", "given"}); err != nil || *dsn != "given" {
		t.Fatalf("--dsn given: %q, %v", *dsn, err)
	}
	// The password may be in a file of its own instead, as the reference says.
	file := filepath.Join(t.TempDir(), "pgpass")
	if err := os.WriteFile(file, []byte("127.0.0.1:1:x:op:from-the-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGPASSFILE", file)
	if c, err := pgx.ParseConfig("postgres://op@127.0.0.1:1/x"); err != nil || c.Password != "from-the-file" {
		t.Fatalf("PGPASSFILE: %v", err)
	}
	var out, errOut bytes.Buffer
	if code := Main([]string{"dispatch", "status"}, &out, &errOut); code != 1 || strings.Contains(errOut.String(), "hunter2") ||
		strings.Contains(errOut.String(), "required") {
		t.Fatalf("status with SAUTI_DSN: exit %d, %s", code, errOut.String())
	}
	// pgx prints this one: it does not know a password with spaces around the =.
	mistyped := "host=127.0.0.1 password = 'hunter2' port=x"
	t.Setenv("SAUTI_DSN", mistyped)
	t.Setenv("SAUTI_DEV_DB_PASSWORD", "x")
	for _, args := range [][]string{{"dispatch", "status"}, {"dev-bootstrap", "--admin-dsn", mistyped}} {
		out.Reset()
		errOut.Reset()
		if code := Main(args, &out, &errOut); code != 1 || strings.Contains(errOut.String()+out.String(), "hunter2") ||
			!strings.Contains(errOut.String(), "connection string is not valid") {
			t.Errorf("%v with a mistyped connection string: exit %d, %s", args, code, errOut.String())
		}
	}
}
