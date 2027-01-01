//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
)

// A coordinator suspends and resumes dispatch from the command line; status
// shows the state and the dated register.
func TestDispatchSuspendStatusResume(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	c := pgtest.Cluster(t)
	console, ro := c.DSN(pg.StoreOperational, "op_console"), c.DSN(pg.StoreOperational, "op_readonly")
	staff := "0195f3a2-7c1e-7d4b-9a10-2b3c4d5e6f70"
	run := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut.String())
		}
		return out.String()
	}
	if s := run("dispatch", "status", "--dsn", ro); !strings.Contains(s, "dispatch: active") || !strings.Contains(s, "surge: no (0 waiting, 0 free responders)") {
		t.Fatalf("status: %s", s)
	}
	suspend := func(reason string, more ...string) []string {
		return append([]string{"dispatch", "suspend", "--dsn", console, "--config", "../../config", "--reason", reason, "--staff", staff}, more...)
	}
	// F-48: a wrong word, or no terminal and no --yes, changes nothing.
	for typed, in := range map[string]io.Reader{"another word": strings.NewReader("resume\n"), "nothing": strings.NewReader(""), "no terminal": nil} {
		atTerminal(t, in)
		var out, errOut bytes.Buffer
		if code := Main(suspend("coordinator_decision"), &out, &errOut); code != 1 {
			t.Fatalf("%s: exit %d: %s%s", typed, code, out.String(), errOut.String())
		}
	}
	if s := run("dispatch", "status", "--dsn", ro); !strings.Contains(s, "dispatch: active") {
		t.Fatalf("status after three refusals: %s", s)
	}
	atTerminal(t, strings.NewReader("suspend\n"))
	if s := run(suspend("coordinator_decision")...); strings.Contains(s, "stops every new alert") || !strings.Contains(question.String(), "stops every new alert") ||
		!strings.Contains(s, "dispatch is now suspended") {
		t.Fatalf("suspend: %s, asked %s", s, question.String())
	}
	if s := run("dispatch", "status", "--dsn", ro); !strings.Contains(s, "dispatch: SUSPENDED") || !strings.Contains(s, "suspended coordinator_decision") {
		t.Fatalf("status after suspend: %s", s)
	}
	// F-50: a second decision changes nothing, and the command says so. There
	// is nothing to confirm, so it needs neither a terminal nor --yes.
	atTerminal(t, nil)
	if s := run(suspend("second_opinion")...); !strings.Contains(s, "already suspended since") ||
		!strings.Contains(s, "coordinator_decision, by "+staff) || !strings.Contains(s, "Nothing changed") {
		t.Fatalf("second suspend: %s", s)
	}
	// F-49, F-70: the DSN from the environment, and a status a monitor can read.
	t.Setenv("SAUTI_DSN", ro)
	var got statusReport
	if err := json.Unmarshal([]byte(run("dispatch", "status", "--json")), &got); err != nil || !got.Suspended || got.Surge ||
		len(got.Register) != 1 || got.Register[0].Reason != "coordinator_decision" || got.Register[0].By != staff {
		t.Fatalf("status as JSON: %+v %v", got, err)
	}
	run("dispatch", "resume", "--dsn", console, "--reason", "reviewed", "--staff", staff, "--yes")
	// F-50: a colleague suspends while this one is still typing the word.
	operator = func() (io.Reader, io.Writer) {
		run(suspend("colleague_was_first", "--yes")...)
		return strings.NewReader("suspend\n"), io.Discard
	}
	var out, errOut bytes.Buffer
	if code := Main(suspend("typed_too_late"), &out, &errOut); code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "colleague_was_first") {
		t.Fatalf("suspend, second to a colleague: exit %d, %s%s", code, out.String(), errOut.String())
	}
	// While somebody confirms that dispatch may resume, a colleague resumes it and
	// a new reason suspends it again. The first approval was not about that one.
	resume := []string{"dispatch", "resume", "--dsn", console, "--reason", "reviewed", "--staff", staff}
	var asked bytes.Buffer
	operator = func() (io.Reader, io.Writer) {
		run(append(resume, "--yes")...)
		run(suspend("new_danger", "--yes")...)
		return strings.NewReader("resume\n"), &asked
	}
	out.Reset()
	errOut.Reset()
	if code := Main(resume, &out, &errOut); code != 1 || !strings.Contains(asked.String(), "colleague_was_first") ||
		!strings.Contains(errOut.String(), "new_danger") || !strings.Contains(errOut.String(), "Nothing changed") {
		t.Fatalf("resume over a later suspension: exit %d, asked %q, %s%s", code, asked.String(), out.String(), errOut.String())
	}
	run(append(resume, "--yes")...)
	if s := run("dispatch", "status", "--dsn", ro); !strings.Contains(s, "dispatch: active") || !strings.Contains(s, "resumed reviewed") {
		t.Fatalf("status after resume: %s", s)
	}
}

// F-48: a dry run finds what a load would refuse, and writes nothing.
func TestGazetteerDryRunWritesNothing(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	c := pgtest.Cluster(t)
	owner := c.DSN(pg.StoreOperational, pg.StoreOperational.Owner())
	load := func(file string, more ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := Main(append([]string{"gazetteer", "load", "--file", file, "--dsn", owner}, more...), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	const file = "../../config/gated/gazetteer.yaml"
	for range 2 { // the second would say "already loaded" if the first had written
		if code, s := load(file, "--dry-run"); code != 0 || !strings.Contains(s, "nothing written: would load") {
			t.Fatalf("dry run: exit %d, %s", code, s)
		}
	}
	if code, s := load(file); code != 0 || !strings.Contains(s, ": loaded ") {
		t.Fatalf("load: exit %d, %s", code, s)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(t.TempDir(), "gazetteer.yaml")
	if err := os.WriteFile(changed, append(raw, "# changed under the same version\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, s := load(changed, "--dry-run"); code != 1 {
		t.Fatalf("dry run of a changed file under a loaded version: exit %d, %s", code, s)
	}
}

// CodeRabbit PR #10 (4557205821): switching a responder off reports the off
// state, not an availability expiry (the database returns an empty period).
// Registration needs a stage of the gazetteer in force.
func TestResponderAvailableOnAndOff(t *testing.T) {
	keys := devKeys(t)
	t.Setenv("SAUTI_ENV", "dev")
	c := pgtest.Cluster(t)
	console := c.DSN(pg.StoreOperational, "op_console")
	run := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut.String())
		}
		return out.String()
	}
	run("gazetteer", "load", "--file", "../../config/gated/gazetteer.yaml",
		"--dsn", c.DSN(pg.StoreOperational, pg.StoreOperational.Owner()))
	reg := strings.Fields(run("responder", "add", "--dsn", console, "--devkeys-dir", keys, "--role", "vht",
		"--name", "Synthetic", "--phone", "0772000901", "--ward", "w01", "--stage", "w01_stage_a"))
	id := reg[len(reg)-1]
	if s := run("responder", "available", "--dsn", console, "--id", id); !strings.Contains(s, "available until") {
		t.Fatalf("on: %s", s)
	}
	if s := run("responder", "available", "--dsn", console, "--id", id, "--off"); strings.Contains(s, "until") ||
		!strings.Contains(s, "switched off") {
		t.Fatalf("off: %s", s)
	}
}
