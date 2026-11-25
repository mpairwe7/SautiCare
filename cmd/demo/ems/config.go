// Package ems is the demo's preview of the Sauti Care ambulance dispatch
// option with EMS Uganda (the design "Sauti Care x EMS Ambulance Dispatch").
//
// It runs the design's dispatch rules R1-R13, the actor and incident
// statuses, the stages, the timers and the message catalogue M1-M19 once,
// independent of the phone each actor carries; the channel (USSD and SMS on
// a feature phone, the app on a smartphone, the crew screen in an ambulance)
// only changes how a message is delivered. It also simulates the world the
// rules act on: where everyone is and how they move.
//
// This is a preview inside the demo process: no Sauti service runs these
// rules, and nothing here reaches the operational store or the audit ledger.
// Every actor, number and place is synthetic.
package ems

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"go.yaml.in/yaml/v4"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/pii"
)

// Point is a WGS84 position.
type Point struct {
	Lat float64 `json:"lat" yaml:"lat"`
	Lon float64 `json:"lon" yaml:"lon"`
}

// Params are the design's configurable parameters, with this demo's
// shared-trip mechanism for S8 (approved 2026-11-25).
type Params struct {
	VHTRadiusM             float64         `yaml:"vht_radius_m" json:"vhtRadiusM"`
	ResponseTimeout        config.Duration `yaml:"response_timeout" json:"-"`
	AckTimeout             config.Duration `yaml:"ack_timeout" json:"-"`
	SearchBeforeEscalation config.Duration `yaml:"search_before_escalation" json:"-"`
	StandbyExpiry          config.Duration `yaml:"standby_expiry" json:"-"`
	Distance               string          `yaml:"distance" json:"distance"`
	USSDPushLifetime       config.Duration `yaml:"ussd_push_lifetime" json:"-"`
	BaselineMin            int             `yaml:"ambulance_baseline_min" json:"baselineMin"`
	BaselineMax            int             `yaml:"ambulance_baseline_max" json:"baselineMax"`
	LinkRadiusM            float64         `yaml:"shared_trip_link_radius_m" json:"linkRadiusM"`
	AreaRadiusM            float64         `yaml:"shared_trip_area_radius_m" json:"areaRadiusM"`
}

// Sim is how the simulated world moves. The rules never read it.
type Sim struct {
	Pace         float64         `yaml:"pace"`
	WalkKMH      float64         `yaml:"walk_kmh"`
	BodaKMH      float64         `yaml:"boda_kmh"`
	AmbulanceKMH float64         `yaml:"ambulance_kmh"`
	Mobilise     config.Duration `yaml:"ambulance_mobilise"`
	BodaOnScene  config.Duration `yaml:"boda_on_scene"`
	Boarding     config.Duration `yaml:"boarding"`
}

// Base is an EMS ambulance station.
type Base struct {
	ID    string `yaml:"id" json:"id"`
	Name  string `yaml:"name" json:"name"`
	Point Point  `yaml:"point" json:"point"`
}

// ActorSeed is one actor as configured.
type ActorSeed struct {
	ID       string `yaml:"id"`
	Label    string `yaml:"label"`
	Kind     Kind   `yaml:"kind"`
	Phone    string `yaml:"phone"`
	Device   Device `yaml:"device"`
	Landmark string `yaml:"landmark"` // a caller's place
	Home     *Point `yaml:"home"`     // a VHT's home, a boda rider's stage
	Base     string `yaml:"base"`     // an ambulance's station
}

// Config is config/ems.yaml.
type Config struct {
	Version string      `yaml:"version"`
	Params  Params      `yaml:"params"`
	Sim     Sim         `yaml:"simulation"`
	Bases   []Base      `yaml:"bases"`
	Actors  []ActorSeed `yaml:"actors"`
}

// Place is a gazetteer point the world uses: a landmark or a facility.
type Place struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Ward  string `json:"ward,omitempty"`
	Point Point  `json:"point"`
}

// Geo is the part of the gazetteer the world needs.
type Geo struct {
	Wards      []Place // ward centres
	Landmarks  []Place
	Facilities []Place
}

// GeoFrom takes the wards, landmarks and facilities of a parsed gazetteer;
// centres are the wards' centres, by ward ID.
func GeoFrom(gaz location.File, centres map[string]Point) Geo {
	var g Geo
	for _, w := range gaz.Wards {
		g.Wards = append(g.Wards, Place{ID: w.ID, Name: w.Name.EN, Point: centres[w.ID]})
	}
	for _, l := range gaz.Landmarks {
		g.Landmarks = append(g.Landmarks, Place{ID: l.ID, Name: l.Name.EN, Ward: l.WardID, Point: Point{l.Point.Lat, l.Point.Lon}})
	}
	for _, f := range gaz.Facilities {
		g.Facilities = append(g.Facilities, Place{ID: f.ID, Name: f.Name.EN, Point: Point{f.Point.Lat, f.Point.Lon}})
	}
	return g
}

func (g Geo) landmark(id string) (Place, bool) {
	for _, l := range g.Landmarks {
		if l.ID == id {
			return l, true
		}
	}
	return Place{}, false
}

func (g Geo) wardName(id string) string {
	for _, w := range g.Wards {
		if w.ID == id {
			return w.Name
		}
	}
	return ""
}

// ParseConfig decodes config/ems.yaml strictly (an unknown key is an error)
// and checks it against the gazetteer.
func ParseConfig(raw []byte, geo Geo) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return c, errors.New("ems: empty configuration")
		}
		return c, fmt.Errorf("ems: %w", err)
	}
	return c, c.validate(geo)
}

func (c Config) validate(geo Geo) error {
	p, s := c.Params, c.Sim
	for name, d := range map[string]time.Duration{"response_timeout": p.ResponseTimeout.Duration, "ack_timeout": p.AckTimeout.Duration,
		"search_before_escalation": p.SearchBeforeEscalation.Duration, "standby_expiry": p.StandbyExpiry.Duration,
		"ussd_push_lifetime": p.USSDPushLifetime.Duration, "ambulance_mobilise": s.Mobilise.Duration,
		"boda_on_scene": s.BodaOnScene.Duration, "boarding": s.Boarding.Duration} {
		if d <= 0 {
			return fmt.Errorf("ems: %s must be positive", name)
		}
	}
	for name, v := range map[string]float64{"vht_radius_m": p.VHTRadiusM, "shared_trip_link_radius_m": p.LinkRadiusM,
		"shared_trip_area_radius_m": p.AreaRadiusM, "walk_kmh": s.WalkKMH, "boda_kmh": s.BodaKMH, "ambulance_kmh": s.AmbulanceKMH} {
		if !(v > 0) || math.IsInf(v, 0) {
			return fmt.Errorf("ems: %s must be positive", name)
		}
	}
	if !slices.Contains(Paces, s.Pace) {
		return fmt.Errorf("ems: simulation pace %v is not one of %v", s.Pace, Paces)
	}
	if p.Distance != "straight_line" {
		return fmt.Errorf("ems: distance %q: the demo measures straight_line only", p.Distance)
	}
	if p.BaselineMin <= 0 || p.BaselineMax < p.BaselineMin {
		return errors.New("ems: the ambulance baseline needs 0 < min <= max minutes")
	}
	if len(geo.Facilities) == 0 {
		return errors.New("ems: the gazetteer has no health facility to take a victim to")
	}
	bases := map[string]bool{}
	for _, b := range c.Bases {
		bases[b.ID] = true
	}
	seen := map[string]bool{}
	kinds := map[Kind]int{}
	for _, a := range c.Actors {
		if a.ID == "" || seen[a.ID] {
			return fmt.Errorf("ems: actor id %q is empty or repeated", a.ID)
		}
		seen[a.ID] = true
		kinds[a.Kind]++
		if a.Label == "" {
			return fmt.Errorf("ems: actor %s has no label", a.ID)
		}
		if _, err := pii.ParsePhone(a.Phone); err != nil {
			return fmt.Errorf("ems: actor %s: phone %q is not a number", a.ID, a.Phone)
		}
		if a.Device != Feature && a.Device != Smart {
			return fmt.Errorf("ems: actor %s: device %q is neither feature nor smart", a.ID, a.Device)
		}
		switch a.Kind {
		case KindCaller:
			if _, ok := geo.landmark(a.Landmark); !ok {
				return fmt.Errorf("ems: caller %s: unknown landmark %q", a.ID, a.Landmark)
			}
		case KindVHT, KindBoda:
			if a.Home == nil {
				return fmt.Errorf("ems: %s needs a home (a VHT's home, a rider's stage)", a.ID)
			}
		case KindAmbulance:
			if !bases[a.Base] {
				return fmt.Errorf("ems: ambulance %s: unknown base %q", a.ID, a.Base)
			}
		case KindAgent:
		default:
			return fmt.Errorf("ems: actor %s: unknown kind %q", a.ID, a.Kind)
		}
	}
	for _, k := range []Kind{KindCaller, KindVHT, KindBoda, KindAmbulance, KindAgent} {
		if kinds[k] == 0 {
			return fmt.Errorf("ems: the configuration has no %s", k)
		}
	}
	return nil
}

// Paces are the simulation speeds the page offers: simulated seconds per
// real second.
var Paces = []float64{1, 5, 10, 20, 30}
