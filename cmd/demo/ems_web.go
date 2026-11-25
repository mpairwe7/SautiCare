package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sautihealth.com/sauti/cmd/demo/ems"
	"sautihealth.com/sauti/internal/location"
)

// The ambulance dispatch option with EMS Uganda (cmd/demo/ems), served on
// ems.html through /api/ems/*. Its world lives in the demo process, apart
// from the Sauti services the rest of the page drives: it needs no database
// and keeps running while the services start or reset.

// emsTick is how often the world moves on without a request.
const emsTick = 250 * time.Millisecond

// loadEMS reads config/ems.yaml against the gazetteer.
func loadEMS(configDir string, gaz location.File, geo mapView, now time.Time) (*ems.World, error) {
	raw, err := os.ReadFile(filepath.Join(configDir, "ems.yaml"))
	if err != nil {
		return nil, err
	}
	centres := map[string]ems.Point{}
	for _, w := range geo.Wards {
		centres[w.ID] = ems.Point{Lat: w.Lat, Lon: w.Lon}
	}
	g := ems.GeoFrom(gaz, centres)
	cfg, err := ems.ParseConfig(raw, g)
	if err != nil {
		return nil, err
	}
	return ems.New(cfg, g, now), nil
}

// runEMS moves the world on until ctx ends.
func runEMS(ctx context.Context, w *ems.World) {
	t := time.NewTicker(emsTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			w.Tick(now)
		}
	}
}

func (a *app) emsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ems/state", a.emsState)
	mux.HandleFunc("POST /api/ems/report", a.emsReport)
	mux.HandleFunc("POST /api/ems/ussd", a.emsUSSD)
	mux.HandleFunc("POST /api/ems/sms", a.emsSMS)
	mux.HandleFunc("POST /api/ems/act", a.emsAct)
	mux.HandleFunc("POST /api/ems/device", a.emsDevice)
	mux.HandleFunc("POST /api/ems/move", a.emsMove)
	mux.HandleFunc("POST /api/ems/agent", a.emsAgent)
	mux.HandleFunc("POST /api/ems/pace", a.emsPace)
	mux.HandleFunc("POST /api/ems/reset", a.emsReset)
}

// emsWorld answers 503 when the option is not configured.
func (a *app) emsWorld(w http.ResponseWriter) *ems.World {
	if a.ems == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The ambulance dispatch option is not configured."})
	}
	return a.ems
}

// emsAnswer writes an action's result: a refusal is shown as it is.
func (a *app) emsAnswer(w http.ResponseWriter, out map[string]any, err error) {
	var r *ems.ErrRefused
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.As(err, &r):
		writeJSON(w, http.StatusConflict, map[string]string{"error": r.Msg})
	default:
		a.log.Error("demo: ems", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "That could not be done."})
	}
}

// short checks a typed input: short, printable text only.
func short(s string, n int) bool {
	return len(s) <= n && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (a *app) emsState(w http.ResponseWriter, _ *http.Request) {
	if x := a.emsWorld(w); x != nil {
		writeJSON(w, http.StatusOK, x.Snapshot(time.Now()))
	}
}

func (a *app) emsReport(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Caller, Type string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	ref, err := x.Report(time.Now(), q.Caller, q.Type)
	a.emsAnswer(w, map[string]any{"ref": ref}, err)
}

func (a *app) emsUSSD(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Actor, Session, Input string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if !short(q.Input, maxInput) || !short(q.Session, 64) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That reply is too long or holds characters a phone cannot send."})
		return
	}
	tok, text, end, err := x.USSD(time.Now(), q.Actor, q.Session, q.Input)
	a.emsAnswer(w, map[string]any{"session": tok, "text": text, "end": end}, err)
}

func (a *app) emsSMS(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Actor, Text string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if !short(q.Text, 160) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "An SMS reply is one short line."})
		return
	}
	reply, err := x.SMS(time.Now(), q.Actor, q.Text)
	a.emsAnswer(w, map[string]any{"reply": reply}, err)
}

func (a *app) emsAct(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Actor, Act string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if !short(q.Act, 64) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	text, err := x.Act(time.Now(), q.Actor, q.Act)
	a.emsAnswer(w, map[string]any{"text": text}, err)
}

func (a *app) emsDevice(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Actor, Device string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	a.emsAnswer(w, map[string]any{}, x.SetDevice(time.Now(), q.Actor, ems.Device(q.Device)))
}

func (a *app) emsMove(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct {
		Actor    string
		Lat, Lon float64
	}
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	a.emsAnswer(w, map[string]any{}, x.Move(time.Now(), q.Actor, ems.Point{Lat: q.Lat, Lon: q.Lon}))
}

func (a *app) emsAgent(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Incident, Action, Target, Text string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if !short(q.Text, 400) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The outcome is one short line."})
		return
	}
	text, err := x.Agent(time.Now(), q.Incident, q.Action, q.Target, q.Text)
	a.emsAnswer(w, map[string]any{"text": text}, err)
}

func (a *app) emsPace(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Pace float64 }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if err := x.SetPace(time.Now(), q.Pace); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprint(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pace": q.Pace})
}

func (a *app) emsReset(w http.ResponseWriter, r *http.Request) {
	x := a.emsWorld(w)
	var q struct{ Preset string }
	if x == nil || !readJSON(w, r, &q) {
		return
	}
	if q.Preset == "" {
		q.Preset = "config"
	}
	a.emsAnswer(w, map[string]any{}, x.ResetWith(time.Now(), q.Preset))
}
