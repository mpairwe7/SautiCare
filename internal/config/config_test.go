package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func repoConfig(t *testing.T) Bundle {
	t.Helper()
	b, err := Load(os.DirFS("../../config"))
	if err != nil {
		t.Fatalf("Load(repo config): %v", err)
	}
	return b
}

// The committed configuration must carry the decided values (spec §2, Build
// Prompt §10.4, §11) and the safe defaults for open decisions.
func TestLoadRepoConfigDefaults(t *testing.T) {
	b := repoConfig(t)
	checks := []struct {
		name string
		ok   bool
	}{
		{"resume window 10m (D4)", b.Intake.ResumeWindow.Duration == 10*time.Minute},
		{"dispatch trigger screen 7 (D5)", b.Intake.DispatchTriggerScreen == 7},
		{"default screen limit 160 (O7)", b.Intake.DefaultScreenCharLimit == 160},
		{"ring step 500 m", b.Dispatch.RingStepMetres == 500},
		{"ring interval 60s", b.Dispatch.RingInterval.Duration == 60*time.Second},
		{"max radius 2.5 km", b.Dispatch.MaxRadiusMetres == 2500},
		{"cascade timeout 90s", b.Dispatch.CascadeTimeout.Duration == 90*time.Second},
		{"red parallel 3", b.Dispatch.RedParallelCount == 3},
		{"forward ack 60s", b.Dispatch.ForwardAckTimeout.Duration == 60*time.Second},
		{"voice fallback 20s", b.Dispatch.VoiceFallbackAfter.Duration == 20*time.Second},
		{"red escalation at 3 min (decision 2)", b.Dispatch.RedEscalationAfter.Duration == 3*time.Minute},
		{"tier 2 after 3 unanswered rings (PENDING the PI)", b.Dispatch.Escalation.BackupAfterCalls == 3},
		{"stopping rule: above 15% across 30 red (Guide §14)", b.Dispatch.StoppingRule.Window == 30 && b.Dispatch.StoppingRule.MaxFailureRate == 0.15},
		{"protocol mode until amendment", b.Dispatch.Mode == "protocol"},
		{"decision 4 default order", strings.Join(b.Dispatch.RankingOrder, ",") == "zone_distance,response_history,least_recently_dispatched"},
		{"all section 11 flags off", !b.Flags.AndroidApp && !b.Flags.CallerLink && !b.Flags.SpeechAssist && !b.Flags.AppAPI},
		{"protocol flags off (out-of-area escalation PENDING the PI)", !b.Flags.OutOfAreaEscalateAfterDanger},
		{"capability-aware forwarding off (ADR-0047, PENDING Medical Director & PI)", !b.Flags.CapabilityAwareForwarding},
		{"study window inactive", !b.Study.WindowActive},
		{"protocol pending", b.ProtocolStatus == "pending"},
		{"checkpoint interval 5m", b.Platform.CheckpointInterval.Duration == 5*time.Minute},
		{"fingerprint present", strings.HasPrefix(b.Fingerprint, "sha256:") && len(b.Fingerprint) == 71},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s: not satisfied (bundle %+v)", c.name, b)
		}
	}
}

func minimalFS() fstest.MapFS {
	return fstest.MapFS{
		"study.yaml":           {Data: []byte("study_window_active: false\n")},
		"platform.yaml":        {Data: []byte("checkpoint_interval: 5m\noutbox_batch_size: 10\nrelay_poll_interval: 1s\n")},
		"front-door.yaml":      {Data: []byte("ussd_code: \"*284*77#\"\nfree_number: 0800 100 200\n")},
		"gated/protocol.yaml":  {Data: []byte("protocol_status: approved\nprotocol_version: \"2.0\"\n")},
		"gated/intake.yaml":    {Data: []byte("resume_window: 10m\ndispatch_trigger_screen: 7\ndefault_screen_char_limit: 160\nscreen_char_limits: {}\nfuzzy_match_min_similarity: 0.45\nabandon_after: 120s\ndedup_window: 15m\ndedup_max_zone_distance: 1\n")},
		"gated/dispatch.yaml":  {Data: []byte("mode: protocol\nring_step_metres: 500\nring_interval: 60s\nmax_radius_metres: 2500\ncascade_timeout: 90s\nred_parallel_count: 3\nforward_ack_timeout: 60s\nvoice_fallback_after: 20s\nranking_order: [zone_distance]\nranking_version: v1\nescalation: {backup_after_calls: 3}\n")},
		"gated/flags.yaml":     {Data: []byte("android_app: false\ncaller_link: false\nspeech_assist: false\napp_api: false\n")},
		"gated/screens.yaml":   {Data: []byte("internal_error: {en: \"Call {number}\", lg: \"Kuba {number}\"}\n")},
		"gated/triage.yaml":    {Data: []byte("rules_file: triage-rules/tool1.yaml\ntrusted_keys: {clinical-1: \"AAAA\"}\n")},
		"gated/tool1.yaml":     {Data: []byte(approvedTool1)},
		"gated/sms.yaml":       {Data: []byte(approvedSMS)},
		"gated/responder.yaml": {Data: []byte(approvedResponder)},
		"gated/field.yaml":     {Data: []byte(approvedField)},
		"gated/tool2.yaml":     {Data: []byte(approvedTool2)},
	}
}

const approvedField = "status: approved\nversion: test\nsilent_after: 20m\ncaller_poll_interval: 10m\ncaller_poll_until: 30m\nanswer_timeout: 2m\narrival_call_retry: 5m\nconfirmation_window: 60m\nplausibility: {min_per_zone: 60s}\nvariance: {window: 10, min_intervals: 5, max_cv: 0.10}\n"

const approvedTool2 = "status: approved\nlanguages: [en, lg]\nprompt: {en: outcome, lg: outcome}\noutcomes:\n  - {code: pending_tool2_outcome_1, label: {en: a, lg: a}}\nactions:\n  - {code: pending_tool2_action_1, label: {en: b, lg: b}}\n"

func TestLoadRejectsUnknownField(t *testing.T) {
	fs := minimalFS()
	fs["gated/flags.yaml"] = &fstest.MapFile{Data: []byte("android_app: false\ncaller_link: false\nspeech_assist: false\napp_api: false\nteleport: true\n")}
	if _, err := Load(fs); err == nil || !strings.Contains(err.Error(), "teleport") {
		t.Fatalf("Load with unknown key = %v, want error naming the key", err)
	}
}

// F-21: a relay that starts with a zero interval panics when it takes over, so
// it refuses values that are zero, missing or out of range, and says which. Load
// does not: the same file is read by the processes that take the calls.
func TestPlatformValuesAreValidated(t *testing.T) {
	good := map[string]string{"checkpoint_interval": "5m", "outbox_batch_size": "100", "relay_poll_interval": "1s"}
	for field, values := range map[string][]string{
		"checkpoint_interval": {"", "0s", "-5m", "59s", "61m"},
		"outbox_batch_size":   {"", "0", "-1", "10001"},
		"relay_poll_interval": {"", "0s", "-1s", "61s"},
	} {
		for _, bad := range values {
			file := ""
			for f, v := range good {
				if f == field {
					v = bad
				}
				if v != "" {
					file += f + ": " + v + "\n"
				}
			}
			fsys := minimalFS()
			fsys["platform.yaml"] = &fstest.MapFile{Data: []byte(file)}
			b, err := Load(fsys)
			if err != nil {
				t.Fatalf("%s %q: %v", field, bad, err)
			}
			if err := b.Platform.Validate(); err == nil || !strings.Contains(err.Error(), "config: platform.yaml: "+field+":") {
				t.Errorf("%s %q: err = %v, want a refusal that names the field", field, bad, err)
			}
		}
	}
}

func TestLoadRejectsMissingFile(t *testing.T) {
	fs := minimalFS()
	delete(fs, "gated/dispatch.yaml")
	if _, err := Load(fs); err == nil {
		t.Fatal("Load succeeded without dispatch.yaml")
	}
}

func TestFingerprintStableAndSensitive(t *testing.T) {
	a, err := Load(minimalFS())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Load(minimalFS())
	if a.Fingerprint != b.Fingerprint {
		t.Fatal("fingerprint not stable")
	}
	fs := minimalFS()
	fs["gated/dispatch.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs["gated/dispatch.yaml"].Data), "90s", "91s", 1))}
	c, err := Load(fs)
	if err != nil {
		t.Fatal(err)
	}
	if c.Fingerprint == a.Fingerprint {
		t.Fatal("fingerprint unchanged after a gated parameter changed")
	}
	// Ungated platform tuning must not change the dispatch-parameter version.
	fs2 := minimalFS()
	fs2["platform.yaml"] = &fstest.MapFile{Data: []byte("checkpoint_interval: 1m\noutbox_batch_size: 10\nrelay_poll_interval: 1s\n")}
	d, _ := Load(fs2)
	if d.Fingerprint != a.Fingerprint {
		t.Fatal("ungated change altered the fingerprint")
	}
}

func TestProductionReadyFailsWhilePending(t *testing.T) {
	if err := repoConfig(t).ProductionReady(); !errors.Is(err, ErrNotProductionReady) {
		t.Fatalf("repo config ProductionReady = %v, want ErrNotProductionReady", err)
	}
	ok, err := Load(minimalFS())
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.ProductionReady(); err != nil {
		t.Fatalf("approved, fully translated bundle not ready: %v", err)
	}
	fs := minimalFS()
	fs["gated/screens.yaml"] = &fstest.MapFile{Data: []byte("internal_error: {en: \"Call XXX\", lg: \"PENDING-TRANSLATION\"}\n")}
	pending, _ := Load(fs)
	if err := pending.ProductionReady(); !errors.Is(err, ErrNotProductionReady) {
		t.Fatalf("placeholder copy accepted for production: %v", err)
	}
}

func TestCommittedGatedFlagsStayOff(t *testing.T) {
	if on := repoConfig(t).Flags.On(); len(on) != 0 {
		t.Fatalf("committed gated flags on: %v", on)
	}
}

func TestStartGatesStayLaboratory(t *testing.T) {
	g := repoConfig(t).StartGates()
	if g.ProductionReady || g.SpeechAssist || g.ProtocolStatus != "pending" || len(g.GatedFlagsOn) != 0 {
		t.Fatalf("repo start gates = %+v", g)
	}
	note := g.AnalyticsNote("dev")
	if !strings.Contains(note, "Protocol pending") || !strings.Contains(note, "Production ready: no") ||
		!strings.Contains(note, "Gated flags on: none") || !strings.Contains(note, "Speech assist: off") {
		t.Fatalf("analytics note = %q", note)
	}
	if !Laboratory("dev", g) || Laboratory("production", StartGates{ProductionReady: true}) {
		t.Fatal("laboratory stamp mismatch")
	}
}

func TestProductionReadyRefusesAGatedFlag(t *testing.T) {
	fs := minimalFS()
	fs["gated/flags.yaml"] = &fstest.MapFile{Data: []byte("android_app: true\ncaller_link: false\nspeech_assist: false\napp_api: false\n")}
	b, err := Load(fs)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ProductionReady(); !errors.Is(err, ErrNotProductionReady) || !strings.Contains(err.Error(), "android_app") {
		t.Fatalf("ProductionReady with android_app on = %v", err)
	}
}

// The adapter falls back to the English error screen; without it a caller
// whose request fails would get an empty END screen and no voice line.
func TestProductionReadyRequiresEnglishErrorScreen(t *testing.T) {
	fs := minimalFS()
	fs["gated/screens.yaml"] = &fstest.MapFile{Data: []byte("internal_error: {lg: \"Kuba {number}\"}\n")}
	b, err := Load(fs)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ProductionReady(); !errors.Is(err, ErrNotProductionReady) || !strings.Contains(err.Error(), "internal_error/en") {
		t.Fatalf("ProductionReady without an English error screen = %v", err)
	}
}

// Free-text landmarks are matched only above a similarity threshold strictly
// between 0 and 1 (Build Prompt §12: low confidence sets the call-back flag).
func TestLoadValidatesFuzzyThreshold(t *testing.T) {
	for _, v := range []string{"0", "1", "-0.2", "1.5"} {
		fs := minimalFS()
		intake := string(fs["gated/intake.yaml"].Data)
		fs["gated/intake.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(intake, "fuzzy_match_min_similarity: 0.45", "fuzzy_match_min_similarity: "+v, 1))}
		if _, err := Load(fs); err == nil || !strings.Contains(err.Error(), "fuzzy_match_min_similarity") {
			t.Errorf("threshold %s: err = %v, want the threshold refused", v, err)
		}
	}
	b, err := Load(minimalFS())
	if err != nil || b.Intake.FuzzyMatchMinSimilarity != 0.45 {
		t.Fatalf("threshold = %v, %v", b.Intake.FuzzyMatchMinSimilarity, err)
	}
}

// changingFS returns different content for a path on every read, to prove
// Load fingerprints exactly the bytes it decoded (CodeRabbit PR #2).
type changingFS struct {
	fstest.MapFS
	path  string
	reads int
}

func (c *changingFS) ReadFile(name string) ([]byte, error) {
	if name == c.path {
		c.reads++
		return []byte(strings.Replace(string(c.MapFS[name].Data), "90s", fmt.Sprintf("%ds", 90+c.reads), 1)), nil
	}
	return c.MapFS.ReadFile(name)
}

func (c *changingFS) Open(name string) (fs.File, error) { return c.MapFS.Open(name) }

func TestFingerprintCoversTheDecodedBytes(t *testing.T) {
	c := &changingFS{MapFS: minimalFS(), path: "gated/dispatch.yaml"}
	b, err := Load(c)
	if err != nil {
		t.Fatal(err)
	}
	// Recompute the fingerprint from a stable FS holding what was decoded.
	stable := minimalFS()
	stable["gated/dispatch.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(string(stable["gated/dispatch.yaml"].Data),
		"90s", fmt.Sprintf("%ds", int(b.Dispatch.CascadeTimeout.Seconds())), 1))}
	want, err := Load(stable)
	if err != nil {
		t.Fatal(err)
	}
	if b.Fingerprint != want.Fingerprint {
		t.Fatalf("fingerprint does not match the decoded content (reads=%d, cascade=%v)", c.reads, b.Dispatch.CascadeTimeout)
	}
}

// Every file under gated/ is either part of the fingerprint or declared as
// separately versioned; an unknown gated file would otherwise be frozen by
// the amendment gate yet silently unused.
func TestLoadRejectsUnknownGatedFile(t *testing.T) {
	fs := minimalFS()
	fs["gated/extra.yaml"] = &fstest.MapFile{Data: []byte("x: 1\n")}
	if _, err := Load(fs); err == nil || !strings.Contains(err.Error(), "gated/extra.yaml") {
		t.Fatalf("unknown gated file: err = %v", err)
	}
	fs = minimalFS()
	fs["gated/gazetteer.yaml"] = &fstest.MapFile{Data: []byte("version: v\n")}
	if _, err := Load(fs); err != nil {
		t.Fatalf("separately versioned gated file refused: %v", err)
	}
}

// approved_sha256 pins one bundle by its sha256 (ADR-0043): a value that is
// not 64 lower-case hex digits is refused at load, an absent one reads empty.
func TestLoadRefusesAMalformedApprovedDigest(t *testing.T) {
	const good = "fdf0014e2b2853a3786a7877d8f44fdf84e087a95a406b9aa1b3dc505209d82d"
	triage := func(digest string) fstest.MapFS {
		fs := minimalFS()
		fs["gated/triage.yaml"] = &fstest.MapFile{Data: []byte("rules_file: triage-rules/tool1.yaml\ntrusted_keys: {clinical-1: \"AAAA\"}\napproved_sha256: \"" + digest + "\"\n")}
		return fs
	}
	if b, err := Load(triage(good)); err != nil || b.Triage.ApprovedSHA256 != good {
		t.Fatalf("a well-formed digest: %+v, %v", b.Triage, err)
	}
	if b, err := Load(minimalFS()); err != nil || b.Triage.ApprovedSHA256 != "" {
		t.Fatalf("no digest: %+v, %v", b.Triage, err)
	}
	for _, bad := range []string{"fdf0014e", strings.ToUpper(good), good + "0", "sha256:" + good, strings.Replace(good, "f", "g", 1), " " + good} {
		if _, err := Load(triage(bad)); err == nil || !strings.Contains(err.Error(), "approved_sha256") {
			t.Errorf("approved_sha256 %q: err = %v, want a refusal naming approved_sha256", bad, err)
		}
	}
}

// The triage trust anchors are gated and fingerprinted: changing who may
// sign clinical rules is itself a protocol change.
func TestLoadReadsTriageTrustAnchors(t *testing.T) {
	b, err := Load(minimalFS())
	if err != nil {
		t.Fatal(err)
	}
	if b.Triage.RulesFile != "triage-rules/tool1.yaml" || b.Triage.TrustedKeys["clinical-1"] != "AAAA" {
		t.Fatalf("triage = %+v", b.Triage)
	}
	fs := minimalFS()
	fs["gated/triage.yaml"] = &fstest.MapFile{Data: []byte("rules_file: triage-rules/tool1.yaml\ntrusted_keys: {clinical-2: \"AAAA\"}\n")}
	c, err := Load(fs)
	if err != nil {
		t.Fatal(err)
	}
	if c.Fingerprint == b.Fingerprint {
		t.Fatal("changing the trusted keys did not change the fingerprint")
	}
	fs["gated/triage.yaml"] = &fstest.MapFile{Data: []byte("rules_file: triage-rules/tool1.yaml\ntrusted_keys: {}\n")}
	if _, err := Load(fs); err == nil {
		t.Fatal("no trusted keys accepted")
	}
}

// abandon_after decides when an unfinished session is flagged abandoned
// (and escalated after a danger yes); zero would flag every live session.
func TestLoadRequiresPositiveAbandonAfter(t *testing.T) {
	fs := minimalFS()
	fs["gated/intake.yaml"] = &fstest.MapFile{Data: []byte("resume_window: 10m\ndispatch_trigger_screen: 7\ndefault_screen_char_limit: 160\nscreen_char_limits: {}\nfuzzy_match_min_similarity: 0.45\nabandon_after: 0s\ndedup_window: 15m\ndedup_max_zone_distance: 1\n")}
	if _, err := Load(fs); err == nil || !strings.Contains(err.Error(), "abandon_after") {
		t.Fatalf("abandon_after 0: err = %v, want the abandon_after error", err)
	}
	b, err := Load(minimalFS())
	if err != nil || b.Intake.AbandonAfter.Duration != 2*time.Minute {
		t.Fatalf("abandon_after = %v, %v", b.Intake.AbandonAfter, err)
	}
}

// Build Prompt §10.3: same category, within one zone, within 15 minutes.
func TestLoadReadsDedupParameters(t *testing.T) {
	b, err := Load(minimalFS())
	if err != nil || b.Intake.DedupWindow.Duration != 15*time.Minute || b.Intake.DedupMaxZoneDistance != 1 {
		t.Fatalf("dedup = %v / %d, %v", b.Intake.DedupWindow, b.Intake.DedupMaxZoneDistance, err)
	}
	for _, bad := range []string{"dedup_window: 0s\ndedup_max_zone_distance: 1\n", "dedup_window: 15m\ndedup_max_zone_distance: -1\n",
		"dedup_window: 15m\ndedup_max_zone_distance: 6\n"} {
		fs := minimalFS()
		fs["gated/intake.yaml"] = &fstest.MapFile{Data: []byte("resume_window: 10m\ndispatch_trigger_screen: 7\ndefault_screen_char_limit: 160\nscreen_char_limits: {}\nfuzzy_match_min_similarity: 0.45\nabandon_after: 120s\n" + bad)}
		if _, err := Load(fs); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Nobody has agreed to the link with 912 yet (ADR-0063).
func TestLinkWith912ShipsOff(t *testing.T) {
	b, err := Load(os.DirFS("../../config"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Flags.EMSDeskNotify || b.Flags.EMSAmbulanceRequest {
		t.Errorf("flags = %+v, want the link with 912 off", b.Flags)
	}
}

// ADR-0073: the first two change the study protocol, and the third waits for the
// DPO.
func TestPeopleAndTelephonesShipOff(t *testing.T) {
	b, err := Load(os.DirFS("../../config"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Flags.RedToCoordinator || b.Flags.SilentToCoordinator || b.Flags.EMSPhonedCases {
		t.Errorf("flags = %+v, want people and telephones off", b.Flags)
	}
}
