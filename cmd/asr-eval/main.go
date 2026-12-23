// Command asr-eval is a local wiring harness for synthetic or development
// WAVE files. It reports exact gazetteer-alias hits. It does not compute or
// invent a clinical word-error rate (ADR-0053).
//
//	SAUTI_ASR_URL   loopback sidecar (default http://127.0.0.1:8178)
//	SAUTI_ENV       required as dev or test when -session is set
//	-dir            directory of *.wav files
//	-language       en or lg (required; auto-detect refused)
//	-expect         optional expected transcript substring
//	-session        drive the AIR-004 synthetic session while speech_assist stays false
//	-ward           caller ward id for -session (default w01)
//	-gazetteer      gazetteer YAML for -session
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/asr"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/wiring"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	return runArgs(os.Args[1:])
}

func runArgs(args []string) error {
	fs := flag.NewFlagSet("asr-eval", flag.ContinueOnError)
	dir := fs.String("dir", "", "directory of synthetic WAVE files")
	language := fs.String("language", "", "en or lg; auto-detect is refused")
	expect := fs.String("expect", "", "optional expected transcript substring")
	session := fs.Bool("session", false, "run the DEV synthetic AIR-004 session; speech_assist stays false")
	ward := fs.String("ward", "w01", "caller ward id for -session")
	gazetteer := fs.String("gazetteer", "config/gated/gazetteer.yaml", "gazetteer YAML for -session")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if os.Getenv("SAUTI_ENV") == "production" {
		return fmt.Errorf("asr-eval: development/testing only; production uses the in-country SALT GPU stack")
	}
	if err := assist.CheckLanguage(*language); err != nil {
		return err
	}
	if *dir == "" {
		return fmt.Errorf("asr-eval: -dir is required")
	}
	client, err := asr.NewClient(env.Default("SAUTI_ASR_URL", asr.DefaultURL), asr.DefaultSpeechTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Ready(ctx); err != nil {
		return err
	}

	var (
		sessionEnv string
		sessionGaz location.File
	)
	if *session {
		senv, err := env.Environment()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(*gazetteer)
		if err != nil {
			return err
		}
		gaz, err := location.ParseFile(raw)
		if err != nil {
			return err
		}
		if _, err := wiring.BuildDevSyntheticSpeechSession(senv, env.Default("SAUTI_ASR_URL", asr.DefaultURL), gaz); err != nil {
			return err
		}
		sessionEnv = senv
		sessionGaz = gaz
		fmt.Println("DEV synthetic AIR-004 session; speech_assist stays false; live capture stays blocked.")
	}

	entries, err := os.ReadDir(*dir)
	if err != nil {
		return err
	}
	var n, hit int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".wav") {
			continue
		}
		audio, err := os.ReadFile(filepath.Join(*dir, e.Name()))
		if err != nil {
			return err
		}
		n++
		if *session {
			// Each synthetic file is its own call. Failure counts must not
			// leak from one WAVE file into the next.
			sess, err := wiring.BuildDevSyntheticSpeechSession(sessionEnv, env.Default("SAUTI_ASR_URL", asr.DefaultURL), sessionGaz)
			if err != nil {
				return err
			}
			out := sess.OfferLandmark(ctx, audio, *language, *ward, assist.SourceSynthetic)
			ok := out.Kind == assist.OutcomeReadBack && out.LandmarkID != ""
			if ok {
				hit++
			}
			fmt.Printf("%s\tkind=%d\tlandmark=%s\treadback=%s\tkeypad=%v\tmatch=%v\n",
				e.Name(), out.Kind, out.LandmarkID, out.ReadBack, out.UseKeypad(), ok)
			continue
		}
		tr, err := client.Transcribe(ctx, audio, *language)
		assist.Discard(audio)
		if err != nil {
			fmt.Printf("%s\terror\t%v\n", e.Name(), err)
			continue
		}
		ok := *expect == "" || strings.Contains(strings.ToLower(tr.Text), strings.ToLower(*expect))
		if ok {
			hit++
		}
		fmt.Printf("%s\t%s\tmatch=%v\n", e.Name(), tr.Text, ok)
	}
	fmt.Printf("files=%d matched=%d\n", n, hit)
	fmt.Println("DEV wiring check only; not a clinical WER and not a Luganda evaluation.")
	fmt.Println("identity: DEV/TEST whisper.cpp tiny, not Sunbird SALT, not SSRA-CX.")
	return nil
}
