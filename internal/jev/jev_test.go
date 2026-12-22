package jev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/upgaming/roaster/internal/event"
)

func scenario() event.Scenario {
	return event.Scenario{
		Key:    "craziness",
		Intent: "How unreasonable the visitor is.",
		Questions: []event.Question{
			{Text: "3 am idea?", Options: []event.Option{{Text: "Sleep"}, {Text: "Build it"}}},
			{Text: "Weekend?", Options: []event.Option{{Text: "Rest"}, {Text: "My project"}}},
		},
		Outcomes: []event.Outcome{
			{Key: "sane", Label: "Sane", Verdict: "Sleeps well.", About: "Sensible on every answer."},
			{Key: "night-builder", Label: "Night builder", Verdict: "Builds at 3 am."},
		},
	}
}

func serve(t *testing.T, status int, reply string, seen *request) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization header %q", got)
		}
		if seen != nil {
			if err := json.NewDecoder(r.Body).Decode(seen); err != nil {
				t.Errorf("request body: %v", err)
			}
		}
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPickSendsTheAnswersAndOutcomes(t *testing.T) {
	var seen request
	srv := serve(t, 200, `{"model":"jev-1.14.0","answers":{"result":{"type":"choice","choice":"night-builder","confidence":0.6}}}`, &seen)
	got, confidence, err := Jev{Key: "test-key", URL: srv.URL}.Pick(context.Background(), scenario(), []int{1, 1})
	if err != nil {
		t.Fatal(err)
	}
	if got != "night-builder" || confidence != 0.6 {
		t.Errorf("picked %q at %v, want night-builder at 0.6", got, confidence)
	}
	if seen.Model != Model {
		t.Errorf("model %q", seen.Model)
	}
	if seen.State["3 am idea?"] != "Build it" || seen.State["Weekend?"] != "My project" {
		t.Errorf("state %v", seen.State)
	}
	q := seen.Questions["result"]
	if q.Type != "choice" || !strings.Contains(q.Instructions, "How unreasonable the visitor is.") {
		t.Errorf("question %+v", q)
	}
	if q.Criteria["sane"] != "Sensible on every answer." {
		t.Errorf("an outcome's about should be its criterion, got %q", q.Criteria["sane"])
	}
	if q.Criteria["night-builder"] != "Night builder: Builds at 3 am." {
		t.Errorf("an outcome with no about should send its label and verdict, got %q", q.Criteria["night-builder"])
	}
}

func TestPickRefusesAnUnknownOutcome(t *testing.T) {
	srv := serve(t, 200, `{"answers":{"result":{"choice":"elsewhere"}}}`, nil)
	if _, _, err := (Jev{Key: "test-key", URL: srv.URL}).Pick(context.Background(), scenario(), []int{0, 0}); err == nil {
		t.Fatal("an outcome the scenario lacks should be an error")
	}
}

func TestPickReportsAnHTTPError(t *testing.T) {
	srv := serve(t, 401, `{"error":"bad key"}`, nil)
	_, _, err := Jev{Key: "test-key", URL: srv.URL}.Pick(context.Background(), scenario(), []int{0, 0})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
}

func TestPickNeedsAKey(t *testing.T) {
	if _, _, err := (Jev{}).Pick(context.Background(), scenario(), []int{0, 0}); err == nil {
		t.Fatal("no key should be an error")
	}
}
