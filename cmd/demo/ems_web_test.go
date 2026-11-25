package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/location"
)

// The ambulance dispatch option is served from the demo process alone: it
// answers while the Sauti services are still starting, takes JSON only, and
// shows a refusal as it is.
func TestEMSRoutesWorkWithoutTheServices(t *testing.T) {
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
	world, err := loadEMS("../../config", gaz, geo, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Bundle{}, gaz, geo)
	a.ems = world // a.st is nil: the services are still starting
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		a.routes().ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodPost, "/api/ems/report", `{"caller":"caller-1","type":"injury"}`); rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	rec := do(http.MethodGet, "/api/ems/state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state: %d", rec.Code)
	}
	var v struct {
		Incidents []struct{ Ref, State string }
		Actors    []struct {
			ID     string
			Status string
			Offers []struct{ Msg string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Incidents) != 1 || v.Incidents[0].State != "finding_responder" {
		t.Fatalf("incidents %+v", v.Incidents)
	}
	for _, x := range v.Actors {
		if x.ID == "vht-1" && (len(x.Offers) != 1 || x.Offers[0].Msg != "M3") {
			t.Fatalf("VHT 1 gets M3: %+v", x)
		}
		if x.ID == "amb-4" && x.Status != "standby" {
			t.Fatalf("Ambulance 4 on standby from the report: %+v", x)
		}
	}
	if strings.Contains(rec.Body.String(), "+256772000") {
		t.Fatal("a full number left the demo")
	}

	// A refusal reads as it is; a form post is refused before anything runs.
	if rec := do(http.MethodPost, "/api/ems/report", `{"caller":"caller-1","type":"injury"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already has an open emergency") {
		t.Fatalf("second report: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ems/reset", strings.NewReader("preset=smart")))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/ems/ussd", `{"actor":"vht-1","session":"","input":"`+strings.Repeat("1", 80)+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("long input: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/api/ems/reset", `{"preset":"feature"}`); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body)
	}
}

func TestEMSIsAbsentWhenNotConfigured(t *testing.T) {
	a := newApp(context.Background(), options{}, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Bundle{}, location.File{}, mapView{})
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ems/state", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("state without a world: %d", rec.Code)
	}
}
