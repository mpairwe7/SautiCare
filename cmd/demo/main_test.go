package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/platform/africastalking"
	"sautihealth.com/sauti/internal/platform/egress"
)

// The preview menu has a code of its own. An emergency code equal to it would
// answer "not registered" to a caller, so the demo does not start.
func TestTheEmergencyCodeIsNotThePreviewMenus(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the demo refuses to run as root before it reads the configuration")
	}
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.CopyFS(dir, os.DirFS("../../config")); err != nil {
		t.Fatal(err)
	}
	door := "ussd_code: \"" + incidentCode + "\"\nfree_number: 0800-XXX-XXX\n"
	if err := os.WriteFile(filepath.Join(dir, "front-door.yaml"), []byte(door), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, program := range append([]string{"initdb", "postgres"}, services...) { // asked for their version at most
		if err := os.WriteFile(filepath.Join(dir, program), []byte("#!/bin/sh\necho postgres 18.7\n"), 0o700); err != nil { //nolint:gosec // executable
			t.Fatal(err)
		}
	}
	err := run(slog.New(slog.DiscardHandler), []string{"--config-dir", dir, "--pg-bin", dir, "--bin-dir", dir}, []string{"PATH=/usr/bin"})
	if err == nil || !strings.Contains(err.Error(), "preview menu") {
		t.Fatalf("run = %v", err)
	}
}

// ADR-0039: the public demo never runs in production and never reaches a
// real provider or store. It refuses before it starts anything.
func TestRefusesProductionAndRealProviders(t *testing.T) {
	for _, bad := range []string{
		"SAUTI_ENV=production", "SAUTI_ENV=prod",
		"SAUTI_AT_API_KEY=k", "SAUTI_AT_SMS_URL=https://api.africastalking.com", "SAUTI_AT_USERNAME=sauti",
		"SAUTI_ARI_URL=http://10.0.0.5:8088", "SAUTI_ARI_USER=sauti",
		"SAUTI_OP_DSN=postgres://op_intake@db/sauti_operational", "SAUTI_AUDIT_DSN=postgres://x@db/sauti_audit",
	} {
		environ := []string{"PATH=/usr/bin", bad}
		if err := checkEnvironment(environ); err == nil {
			t.Errorf("%s: accepted", bad)
		}
		// run refuses before it parses flags, listens or starts PostgreSQL.
		if err := run(slog.New(slog.NewTextHandler(io.Discard, nil)), []string{"--pg-bin", "/nonexistent"}, environ); err == nil ||
			!strings.Contains(err.Error(), "refusing") {
			t.Errorf("%s: run = %v, want a refusal", bad, err)
		}
	}
	if err := checkEnvironment([]string{"SAUTI_OP_DSN=postgres://op@db/sauti", "SAUTI_ENV=production"}); err == nil || !strings.Contains(err.Error(), "SAUTI_ENV") {
		t.Errorf("production with a leftover DSN = %v", err)
	}
	for _, ok := range [][]string{{"PATH=/usr/bin"}, {"SAUTI_ENV=dev"}, {"SAUTI_ENV=test"}, {"SAUTI_ENV="}, {"SAUTI_TEST_PG_DSN=postgres://x@h/db"}} {
		if err := checkEnvironment(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	// The SMS adapter may point only at a loopback fake.
	for _, u := range []string{"https://api.africastalking.com", "https://api.sandbox.africastalking.com", "http://10.1.2.3:8080",
		"http://localhost:8080", "http://demo@127.0.0.1:1", "ftp://127.0.0.1/"} {
		if checkLoopback(u) == nil {
			t.Errorf("provider endpoint %s accepted", u)
		}
	}
	if err := checkLoopback("http://127.0.0.1:41234"); err != nil {
		t.Fatal(err)
	}
	// Children get a fresh environment: nothing of the demo's own leaks in.
	t.Setenv("SAUTI_AT_API_KEY", "a-real-key")
	env := childEnv(map[string]string{"SAUTI_ENV": "dev"})
	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "SAUTI_AT_API_KEY=") }) ||
		!slices.Contains(env, "SAUTI_ENV=dev") {
		t.Fatalf("child environment %v", env)
	}
}

// A reply holding a phone number other than the demo's own synthetic ones is
// refused: a public page must never take a real person's number.
func TestRefusesRealLookingNumbers(t *testing.T) {
	phones := []phone{{e164: "+256772123456"}, {e164: "+256772000201"}}
	for _, in := range []string{"1", "6", "Test Market", "Mkt*near taxi", "123456", "", "+256772123456", "0772 123 456", "0772000201"} {
		if !syntheticOnly(in, phones) {
			t.Errorf("%q refused", in)
		}
	}
	for _, in := range []string{"0772999888", "+256 701 234 567", "256701234567", "+447700900123", "12345678", "call 0701234567"} {
		if syntheticOnly(in, phones) {
			t.Errorf("%q accepted", in)
		}
	}
}

// The board masks any phone number before display, however written, and
// leaves references, UUIDs and coded values alone (rule 5).
func TestBoardMasksNumbers(t *testing.T) {
	in := `{"a":"+256772123456","b":"0772123456","c":"256772123456","d":"+256 772 123 456","e":"+447700900123",` +
		`"reference":"3410613357","alert":"01a1d856-9bc6-7302-807f-f2e012345678","zone":{"col":900,"row":83}}`
	out := maskNumbers(in)
	for _, leak := range []string{"772123456", "772 123 456", "7700900123"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%s leaks %s", out, leak)
		}
	}
	for _, keep := range []string{"3410613357", "01a1d856-9bc6-7302-807f-f2e012345678", `"col":900`} {
		if !strings.Contains(out, keep) {
			t.Fatalf("%s lost %s", out, keep)
		}
	}
}

// The fake SMS endpoint speaks the contract of the real Africa's Talking
// adapter, which dispatch-worker points at it: a message is accepted, kept
// for the recipient's phone and followed by a delivery report; a wrong key
// is refused as the provider refuses it.
func TestSinkSpeaksTheProviderContract(t *testing.T) {
	reported := make(chan string, 1)
	sink := &smsSink{apiKey: "demo-key", report: func(id string) { reported <- id }}
	srv := httptest.NewServer(sink)
	defer srv.Close()
	client := func(key string) *africastalking.SMSClient {
		c, err := africastalking.NewSMSClient(africastalking.SMSConfig{BaseURL: srv.URL, Username: "sauti-demo", APIKey: key,
			HTTP: egress.NewClient([]string{"127.0.0.1"}, 2*time.Second)})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	to, _ := pii.ParsePhone("+256772000201")
	id, err := client("demo-key").Send(context.Background(), to, "PENDING-SMS Sauti 341 061 3357: RED")
	if err != nil || id == "" {
		t.Fatalf("send = %q, %v", id, err)
	}
	if got := sink.inbox("+256772000201"); len(got) != 1 || got[0].Text != "PENDING-SMS Sauti 341 061 3357: RED" {
		t.Fatalf("inbox = %+v", got)
	}
	if other := sink.inbox("+256772000202"); len(other) != 0 {
		t.Fatalf("another phone's inbox = %+v", other)
	}
	select {
	case r := <-reported:
		if r != id {
			t.Fatalf("delivery report for %q, sent %q", r, id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no delivery report")
	}
	if _, err := client("wrong-key").Send(context.Background(), to, "x"); !errors.Is(err, dispatch.ErrRejected) {
		t.Fatalf("wrong key: %v, want a rejection", err)
	}
}

// The confidential governing documents (repository-root PDFs and sa/) never
// enter a Docker build context, even one sent from a working tree that holds
// them (ADR-0008, ADR-0039).
func TestDockerignoreKeepsConfidentialFilesOut(t *testing.T) {
	raw, err := os.ReadFile("../../.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]bool{}
	for _, l := range strings.Split(string(raw), "\n") {
		lines[strings.TrimSpace(l)] = true
	}
	for _, want := range []string{"*.pdf", "**/*.pdf", "sa/", ".git", ".devkeys", "var/", ".superpowers/", ".env*", "!.env.example", "bin/"} {
		if !lines[want] {
			t.Errorf(".dockerignore lacks %q", want)
		}
	}
}

// scripts/deploy/hf-space-stage.sh stages the committed tree for the Space:
// the Space card as README.md, the Dockerfile, and no confidential document.
func TestStagedSpaceHoldsNoConfidentialFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if err := exec.Command("git", "-C", "../..", "cat-file", "-e", "HEAD:scripts/deploy/hf-space-stage.sh").Run(); err != nil {
		t.Skip("the staging script is not committed yet")
	}
	out := filepath.Join(t.TempDir(), "space")
	cmd := exec.Command("bash", "../../scripts/deploy/hf-space-stage.sh", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("stage: %v\n%s", err, b)
	}
	card, err := os.ReadFile(filepath.Join(out, "README.md"))
	if err != nil || !strings.HasPrefix(string(card), "---\n") || !strings.Contains(string(card), "sdk: docker") ||
		!strings.Contains(string(card), "app_port: 7860") {
		t.Fatalf("README.md is not the Space card: %v\n%s", err, card)
	}
	for _, f := range []string{"Dockerfile", ".dockerignore", "go.mod", "cmd/demo/main.go", "config/gated/gazetteer.yaml", "triage-rules/tool1.yaml.sig"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("staged tree lacks %s", f)
		}
	}
	_ = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(filepath.Ext(p), ".pdf") || (d.IsDir() && d.Name() == "sa") {
			t.Errorf("staged %s", p)
		}
		return nil
	})
}

// CodeRabbit PR #15: the ports of one run are distinct by construction,
// never two closed-and-reused picks.
func TestFreePortsAreDistinct(t *testing.T) {
	ports, err := freePorts(64)
	if err != nil || len(ports) != 64 {
		t.Fatalf("ports = %v, %v", ports, err)
	}
	seen := map[string]bool{}
	for _, p := range ports {
		if seen[p] {
			t.Fatalf("port %s picked twice in one run", p)
		}
		seen[p] = true
	}
}

// CodeRabbit PR #15: the fake SMS endpoint's listener is bound before the
// service ports are picked and stays bound, so no service is given its port.
func TestServicePortsNeverTakeTheSinkPort(t *testing.T) {
	for range 20 {
		sink, ports, err := runListeners(context.Background(), 4)
		if err != nil {
			t.Fatal(err)
		}
		if p := strconv.Itoa(sink.Addr().(*net.TCPAddr).Port); slices.Contains(ports, p) {
			t.Fatalf("service ports %v include the sink's %s", ports, p)
		}
		_ = sink.Close()
	}
}

// CodeRabbit PR #15: a start that fails (a port taken by another process
// between the pick and the bind) is retried a bounded number of times.
func TestBootRetriesAFailedStart(t *testing.T) {
	for _, c := range []struct {
		fails, calls int
		phase        string
	}{{2, 3, phaseReady}, {99, startAttempts, phaseFailed}} {
		a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Bundle{}, location.File{}, mapView{})
		calls := 0
		a.start = func(context.Context, options, io.Writer) (*stack, error) {
			calls++
			if calls <= c.fails {
				return nil, errors.New("listen tcp 127.0.0.1:41000: bind: address already in use")
			}
			return &stack{dir: t.TempDir(), cancel: func() {}}, nil
		}
		a.boot()
		a.wg.Wait()
		if a.phase != c.phase || calls != c.calls {
			t.Errorf("%d failures: phase %s after %d starts, want %s after %d", c.fails, a.phase, calls, c.phase, c.calls)
		}
		a.close()
	}
}

// CodeRabbit PR #15: intake-gw answers 200 to a delivery report whether or
// not dispatch-worker has stored the message ID yet, and drops it if not;
// so the fake provider repeats the report a bounded number of times, and a
// report sent before the ID was stored still lands.
func TestDeliveryReportLandsWhenTheIDIsStoredLate(t *testing.T) {
	old := reportAfter
	reportAfter = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() { reportAfter = old })
	var (
		mu     sync.Mutex
		posts  int
		stored []string
	)
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		defer mu.Unlock()
		posts++
		if posts > 1 && r.PostForm.Get("status") == "Success" { // the ID is stored after the first report
			stored = append(stored, r.PostForm.Get("id"))
		}
	}))
	defer callback.Close()
	deliveryReporter(context.Background(), callback.Client(), callback.URL)("ATXid_demo_1")
	mu.Lock()
	defer mu.Unlock()
	if posts != len(reportAfter) || len(stored) == 0 || stored[0] != "ATXid_demo_1" {
		t.Fatalf("%d reports, stored %v; want %d reports and the report stored", posts, stored, len(reportAfter))
	}
}

// CodeRabbit PR #15: the staging script takes its exclusions from the
// committed .dockerignore, the same revision as the files it stages, so an
// uncommitted edit cannot let a committed .env through.
func TestStagingReadsTheCommittedDockerignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("../../scripts/deploy/hf-space-stage.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("scripts/deploy/hf-space-stage.sh", string(script))
	write("deploy/hf-space/README.md", "---\nsdk: docker\n---\n")
	write(".dockerignore", ".env*\n")
	write(".env", "SAUTI_ENV=dev\n")
	write("keep.txt", "kept\n")
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=demo", "-c", "user.email=demo@example.invalid",
			"-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "-f", ".")
	git("commit", "-q", "-m", "fixture")
	write(".dockerignore", "# an uncommitted edit that drops the .env rule\n")
	out := filepath.Join(t.TempDir(), "space")
	if b, err := exec.Command("bash", filepath.Join(repo, "scripts/deploy/hf-space-stage.sh"), out).CombinedOutput(); err != nil {
		t.Fatalf("stage: %v\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(out, "keep.txt")); err != nil {
		t.Fatalf("keep.txt not staged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, ".env")); err == nil {
		t.Fatal(".env staged: the exclusions came from the working tree, not HEAD")
	}
}

// The UI's map draws the gazetteer from /api/state: each ward's centre and
// each landmark's point, and each responder in its ward by ID. No field the
// map adds holds a number.
func TestStateCarriesTheGazetteerMap(t *testing.T) {
	raw, err := os.ReadFile("../../config/gated/gazetteer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gaz, err := location.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := newMapView(raw, gaz)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Bundle{}, gaz, geo)
	st := &stack{phones: []phone{
		{Handle: "caller-a", Label: "Caller A", Kind: "caller", e164: "+256772123456"},
		{Handle: "vht-4", Label: "VHT 4", Kind: "responder", Role: "vht", Ward: "w02", Stage: "w02_stage_a", e164: "+256772000206"},
	}}
	for i := range st.phones {
		if st.phones[i].Number, err = pii.ParsePhone(st.phones[i].e164); err != nil {
			t.Fatal(err)
		}
	}
	a.st, a.phase = st, phaseReady
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var got struct {
		Map      mapView
		Phones   []struct{ ID, Ward, WardID, Stage string }
		Dispatch struct{ CascadeTimeoutMs int64 }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Map.Wards) != 4 || got.Map.Wards[1] != (mapPlace{ID: "w02", Name: "Test Ward 2", Lat: 0.3880, Lon: 32.5620}) {
		t.Fatalf("wards %+v, want the gazetteer's four with w02 centred at 0.3880, 32.5620", got.Map.Wards)
	}
	if !slices.Contains(got.Map.Landmarks, mapPlace{ID: "w01_clinic", Ward: "w01", Name: "Test Clinic 1", Lat: 0.3785, Lon: 32.5548}) ||
		len(got.Map.Landmarks) != len(gaz.Landmarks) {
		t.Fatalf("landmarks %+v, want every gazetteer landmark at its point", got.Map.Landmarks)
	}
	if got.Phones[1].Ward != "Test Ward 2" || got.Phones[1].WardID != "w02" || got.Phones[0].WardID != "" {
		t.Fatalf("phones %+v, want VHT 4 in Test Ward 2 (w02) and no ward for the caller", got.Phones)
	}
	// A responder's stage stands in for a smartphone's location: the map
	// carries every stage and facility at its point.
	if got.Phones[1].Stage != "w02_stage_a" || got.Phones[0].Stage != "" ||
		!slices.Contains(got.Map.Stages, mapPlace{ID: "w02_stage_a", Ward: "w02", Name: "Test Stage 2A", Lat: 0.3890, Lon: 32.5630}) ||
		len(got.Map.Stages) != len(gaz.Stages) {
		t.Fatalf("stages: phones %+v, map %+v", got.Phones, got.Map.Stages)
	}
	if !slices.Contains(got.Map.Facilities, mapPlace{ID: "hc_test_1", Name: "Test Health Centre 1", Lat: 0.3830, Lon: 32.5590}) ||
		len(got.Map.Facilities) != len(gaz.Facilities) {
		t.Fatalf("facilities %+v", got.Map.Facilities)
	}
	if body := rec.Body.String(); strings.Contains(body, "12025550101") {
		t.Fatalf("/api/state reveals a facility's number: %s", body)
	}
	if body := rec.Body.String(); strings.Contains(body, "772123456") || strings.Contains(body, "772000206") {
		t.Fatalf("/api/state reveals a number: %s", body)
	}
}

func copyDemoConfig(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk("../../config", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("../../config", path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestBootReloadsStartGates(t *testing.T) {
	dir := copyDemoConfig(t)
	cfg, gaz, geo, err := loadDemoFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), options{configDir: dir}, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, gaz, geo)
	a.start = func(context.Context, options, io.Writer) (*stack, error) {
		return &stack{dir: t.TempDir(), cancel: func() {}}, nil
	}
	a.boot()
	a.wg.Wait()
	if a.phase != phaseReady {
		t.Fatalf("phase %s", a.phase)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "gated", "flags.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(raw), "ems_ambulance_request: false", "ems_ambulance_request: true", 1)
	if changed == string(raw) {
		t.Fatal("flags.yaml did not contain ems_ambulance_request: false")
	}
	if err := os.WriteFile(filepath.Join(dir, "gated", "flags.yaml"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.st, a.phase = nil, phaseResetting
	a.mu.Unlock()
	a.boot()
	a.wg.Wait()
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var got struct {
		GatedFlagsOn []string `json:"gated_flags_on"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.GatedFlagsOn, "ems_ambulance_request") {
		t.Fatalf("reloaded gates = %v", got.GatedFlagsOn)
	}
	a.close()
}

func TestBootPassesReloadedUSSDCode(t *testing.T) {
	dir := copyDemoConfig(t)
	cfg, gaz, geo, err := loadDemoFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), options{configDir: dir, code: cfg.FrontDoor.USSDCode}, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, gaz, geo)
	var got string
	a.start = func(_ context.Context, o options, _ io.Writer) (*stack, error) {
		got = o.code
		return &stack{dir: t.TempDir(), cancel: func() {}}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "front-door.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(raw), `ussd_code: "*384*1#"`, `ussd_code: "*384*9#"`, 1)
	if changed == string(raw) {
		t.Fatal("front-door.yaml did not contain the sandbox USSD code")
	}
	if err := os.WriteFile(filepath.Join(dir, "front-door.yaml"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	a.boot()
	a.wg.Wait()
	if a.phase != phaseReady || got != "*384*9#" {
		t.Fatalf("phase %s code %q", a.phase, got)
	}
	a.close()
}

func TestStateShowsStartGates(t *testing.T) {
	cfg, err := config.Load(os.DirFS("../../config"))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg, location.File{}, mapView{})
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var got struct {
		Environment          string   `json:"environment"`
		Laboratory           bool     `json:"laboratory"`
		ObservedOnly         bool     `json:"observed_only"`
		ModelledHealthImpact bool     `json:"modelled_health_impact"`
		ProductionReady      bool     `json:"production_ready"`
		ProtocolStatus       string   `json:"protocol_status"`
		GatedFlagsOn         []string `json:"gated_flags_on"`
		SpeechAssist         bool     `json:"speech_assist"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Environment != "dev" || !got.Laboratory || !got.ObservedOnly || got.ModelledHealthImpact ||
		got.ProductionReady || got.ProtocolStatus != "pending" || got.SpeechAssist || len(got.GatedFlagsOn) != 0 {
		t.Fatalf("/api/state start gates = %+v", got)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"gated_flags_on":[]`)) {
		t.Fatalf("/api/state gated_flags_on is not an empty array: %s", rec.Body.Bytes())
	}
}

// Each board incident keeps the gazetteer IDs of its ward and landmark beside
// their names, so the map can place it; a free-text landmark keeps its code.
func TestBoardKeepsPlaceIDsBesideNames(t *testing.T) {
	raw, err := os.ReadFile("../../config/gated/gazetteer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gaz, err := location.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	in := project(incident.Projection{Ward: "w01", Landmark: "w01_clinic"}, nil, config.Bundle{}, gaz)
	if in.Ward != "Test Ward 1" || in.WardID != "w01" || in.Landmark != "Test Clinic 1" || in.LandmarkID != "w01_clinic" {
		t.Fatalf("ward %q (%q), landmark %q (%q)", in.Ward, in.WardID, in.Landmark, in.LandmarkID)
	}
	other := project(incident.Projection{Ward: "w03", Landmark: location.LandmarkOther}, nil, config.Bundle{}, gaz)
	if other.WardID != "w03" || other.LandmarkID != location.LandmarkOther {
		t.Fatalf("free-text landmark: ward %q, landmark %q", other.WardID, other.LandmarkID)
	}
}

// A step after an acceptance is checked before anything is read: a known
// responder phone, a step its role records (a VHT attests arrival; a
// transporter arrives, leaves with the patient and reaches a facility of the
// gazetteer), and a close only from the coordinator, never a phone.
func TestProgressRequestsAreChecked(t *testing.T) {
	raw, err := os.ReadFile("../../config/gated/gazetteer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gaz, err := location.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	phones := []phone{
		{Handle: "caller-a", Kind: "caller"},
		{Handle: "vht-1", Kind: "responder", Role: "vht"},
		{Handle: "transporter-1", Kind: "responder", Role: "transporter"},
	}
	inc := "0196a4f0-0000-7000-8000-000000000001"
	for _, c := range []struct {
		q    progressRequest
		want int // 0: accepted
	}{
		{progressRequest{Phone: "vht-1", Incident: inc, Step: stepArrived}, 0},
		{progressRequest{Phone: "transporter-1", Incident: inc, Step: stepArrived}, 0},
		{progressRequest{Phone: "transporter-1", Incident: inc, Step: stepDeparted}, 0},
		{progressRequest{Phone: "transporter-1", Incident: inc, Step: stepAtFacility, Facility: "hc_test_1"}, 0},
		{progressRequest{Incident: inc, Step: stepClose}, 0},
		{progressRequest{Phone: "vht-1", Incident: inc, Step: stepDeparted}, http.StatusBadRequest},
		{progressRequest{Phone: "vht-1", Incident: inc, Step: stepAtFacility, Facility: "hc_test_1"}, http.StatusBadRequest},
		{progressRequest{Phone: "transporter-1", Incident: inc, Step: stepAtFacility, Facility: "kawempe-nrh"}, http.StatusBadRequest},
		{progressRequest{Phone: "transporter-1", Incident: inc, Step: stepArrived, Facility: "hc_test_1"}, http.StatusBadRequest},
		{progressRequest{Phone: "caller-a", Incident: inc, Step: stepArrived}, http.StatusBadRequest},
		{progressRequest{Phone: "vht-9", Incident: inc, Step: stepArrived}, http.StatusBadRequest},
		{progressRequest{Phone: "vht-1", Incident: inc, Step: stepClose}, http.StatusBadRequest},
		{progressRequest{Phone: "vht-1", Incident: "284 262 7491", Step: stepArrived}, http.StatusBadRequest},
		{progressRequest{Phone: "vht-1", Incident: inc, Step: "closed"}, http.StatusBadRequest},
	} {
		_, _, err := checkProgress(c.q, phones, gaz)
		var pe *progressError
		switch {
		case c.want == 0 && err != nil:
			t.Errorf("%+v refused: %v", c.q, err)
		case c.want != 0 && (!errors.As(err, &pe) || pe.status != c.want):
			t.Errorf("%+v: %v, want status %d", c.q, err, c.want)
		}
	}
}

// /api/progress answers 503 before the system is up and refuses a body that
// is not JSON, like every other write.
func TestProgressNeedsAStackAndJSON(t *testing.T) {
	a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Bundle{}, location.File{}, mapView{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/progress", strings.NewReader(`{"step":"close"}`))
	req.Header.Set("Content-Type", "application/json")
	a.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("before start: %d %s", rec.Code, rec.Body)
	}
	a.st, a.phase = &stack{}, phaseReady
	rec = httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/progress", strings.NewReader("step=close")))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form body: %d %s", rec.Code, rec.Body)
	}
}
