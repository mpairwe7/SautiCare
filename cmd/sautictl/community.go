package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/responder"
)

// responderImport moves registered community users into the registry (Option C;
// ADR-0063). It writes nothing unless every line is in order and --commit is
// given. Nobody it registers is alerted: training, insurance and kit are
// checked for each person afterwards.
func responderImport(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("responder import")
	file := fs.String("file", "", "CSV list of community users who agreed to the move")
	dsn := dsnFlag(fs, "operational store DSN as op_console")
	lookup := fs.String("lookup-dsn", "", "operational store DSN as op_intake, to find numbers that are registered already")
	keysDir := fs.String("devkeys-dir", ".devkeys", "development key directory")
	commit := fs.Bool("commit", false, "register them; without it the list is only checked")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *file == "" || *dsn == "" || *lookup == "" {
		return errors.New("--file, --dsn and --lookup-dsn are required")
	}
	finder, err := connectStore(ctx, *lookup, "sautictl", 2)
	if err != nil {
		return err
	}
	defer finder.Close()
	find := opstore.New(finder)
	places, err := find.Snapshot(ctx)
	if err != nil {
		return err
	}
	stageWard := map[string]string{}
	for _, s := range places.Stages {
		stageWard[s.ID] = s.WardID
	}
	f, err := os.Open(*file)
	if err != nil {
		return err
	}
	users, problems, err := responder.ReadCommunityUsers(f, stageWard, time.Now())
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Fprintln(out, p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problems in the list; nobody was registered", len(problems))
	}
	keys, err := devkeys.Open(*keysDir, "dev")
	if err != nil {
		return err
	}
	ids := crypto.Identifiers{Env: crypto.NewEnvelope(keys, rand.Reader)}
	type candidate struct {
		responder.CommunityUser
		macs []crypto.MAC
	}
	var fresh []candidate
	for _, u := range users {
		macs, err := ids.PhoneLookupMACs(ctx, u.Phone)
		if err != nil {
			return err
		}
		known, err := find.PhoneRegistered(ctx, macs)
		if err != nil {
			return err
		}
		if !known {
			fresh = append(fresh, candidate{u, macs})
		}
	}
	fmt.Fprintf(out, "%d people agreed to the move; %d are registered already, %d are new\n", len(users), len(users)-len(fresh), len(fresh))
	if !*commit {
		fmt.Fprintln(out, "checked only; run again with --commit to register the new ones")
		return nil
	}
	pool, err := connectStore(ctx, *dsn, "sautictl", 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := opstore.New(pool)
	registry, moved := responder.NewService(store, ids), 0
	for _, u := range fresh {
		ok, err := registry.Move(ctx, store, u.CommunityUser, u.macs)
		if err != nil {
			return fmt.Errorf("line %d could not be registered after %d others; run the same command again: %w", u.Line, moved, err)
		}
		if ok {
			moved++
		}
	}
	fmt.Fprintf(out, "registered %d; nobody is alerted until training, insurance and kit are checked\n", moved)
	return nil
}

// responderReadiness says for each ward whether Sauti could run the community
// layer there. It fails while a ward could not.
func responderReadiness(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("responder readiness")
	dsn := dsnFlag(fs, "operational store DSN as op_dispatch")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return errors.New("--dsn or SAUTI_DSN is required")
	}
	pool, err := connectStore(ctx, *dsn, "sautictl", 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := opstore.New(pool)
	places, err := store.Snapshot(ctx)
	if err != nil {
		return err
	}
	people, err := store.Responders(ctx)
	if err != nil {
		return err
	}
	wards := make([]string, len(places.Wards))
	for i, w := range places.Wards {
		wards[i] = w.ID
	}
	open := 0
	for _, c := range responder.Covers(wards, people, time.Now()) {
		verdict := "ready"
		if c.Ready == 0 {
			verdict = "NOT READY"
			open++
		}
		fmt.Fprintf(out, "%-8s %-12s %3d registered %3d pass the gates  %s\n", c.Ward, c.Role, c.Registered, c.Ready, verdict)
	}
	if open > 0 {
		return fmt.Errorf("not ready for the cut-over: %d gaps", open)
	}
	fmt.Fprintln(out, "every ward has a responder of each role who passes the gates; the PI and the Ministry decide the date")
	return nil
}
