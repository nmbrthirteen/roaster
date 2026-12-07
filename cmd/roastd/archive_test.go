package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/questions"
	"github.com/upgaming/roaster/internal/roast"
)

func TestEveryRoastIsSavedForItsSharePage(t *testing.T) {
	got := make(chan map[string]entry, 1)
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/roast-entries" || r.Header.Get("Authorization") != "Bearer strapi-token" {
			t.Errorf("unexpected request %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var body map[string]entry
		json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		got <- body
	}))
	defer strapi.Close()

	a := archive{next: roast.Demo{}, url: strapi.URL + "/", token: "strapi-token"}
	r, err := a.Roast(context.Background(), roast.Request{Handle: "octocat", Event: "tbilisi-dev-days", Terminal: "007"}, func(roast.Update) {})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case body := <-got:
		e := body["data"]
		if e.Code != r.Code || e.Handle != "octocat" || e.Event != "tbilisi-dev-days" || e.Terminal != "007" {
			t.Errorf("the entry should carry the roast and where it was made, got %+v", e)
		}
		if len(e.Feed) == 0 || e.Verdict == "" || len(e.Metrics) == 0 {
			t.Errorf("the share page needs the feed, verdict and gauges, got %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the roast was never sent to Strapi")
	}
}

func TestAFailingStrapiNeverCostsTheReceipt(t *testing.T) {
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer strapi.Close()

	a := archive{next: roast.Demo{}, url: strapi.URL, token: "t"}
	if _, err := a.Roast(context.Background(), roast.Request{Handle: "octocat"}, func(roast.Update) {}); err != nil {
		t.Errorf("the visitor should still get their roast, got %v", err)
	}
}

func TestAnOlderStrapiStillGetsTheRoast(t *testing.T) {
	var sent []entry
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]entry
		json.NewDecoder(r.Body).Decode(&body)
		sent = append(sent, body["data"])
		if body["data"].Archetype != "" {
			http.Error(w, `{"error":{"status":400,"name":"ValidationError","message":"Invalid key archetype"}}`, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer strapi.Close()

	archive{url: strapi.URL, token: "t"}.save(entry{Code: "abcde", Handle: "octocat", Archetype: "The Fork Hoarder"})
	if len(sent) != 2 || sent[0].Archetype == "" || sent[1].Archetype != "" || sent[1].Code != "abcde" {
		t.Errorf("want one try with the archetype and one without, got %+v", sent)
	}
}

func TestAPrintedReceiptIsMarkedOnceItsEntryExists(t *testing.T) {
	defer func(was []time.Duration) { printedRetries = was }(printedRetries)
	printedRetries = []time.Duration{time.Millisecond, time.Millisecond}

	var tries int
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/roaster/entries/abcde/printed" || r.Header.Get("Authorization") != "Bearer t" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		// The first try lands before the roast is saved.
		if tries++; tries == 1 {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer strapi.Close()

	archive{url: strapi.URL, token: "t"}.markPrinted("abcde")
	if tries != 2 {
		t.Errorf("want a retry after the missing entry, got %d tries", tries)
	}
}

func TestShutdownStopsTheWaitForAnEntry(t *testing.T) {
	defer func(was []time.Duration) { printedRetries = was }(printedRetries)
	printedRetries = []time.Duration{time.Hour}

	strapi := httptest.NewServer(http.NotFoundHandler())
	defer strapi.Close()

	ctx, stop := context.WithCancel(context.Background())
	bg := &background{ctx: ctx}
	a := archive{url: strapi.URL, token: "t", bg: bg}
	bg.run(func() { a.markPrinted("abcde") })

	stop()
	finished := make(chan struct{})
	go func() {
		bg.wg.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("markPrinted kept sleeping after shutdown")
	}
}

func TestAQuestionsRoastSavesItsScenarioAndAnswers(t *testing.T) {
	got := make(chan entry, 1)
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]entry
		json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		got <- body["data"]
	}))
	defer strapi.Close()

	sc := event.Scenario{
		Key:       "role",
		Questions: []event.Question{{Text: "How do you start?", Options: []event.Option{{Text: "Write code", Points: map[string]int{"b": 1}}, {Text: "Sketch it"}}}},
		Outcomes:  []event.Outcome{{Key: "b", Label: "Backend", Verdict: "Behind the screen."}},
	}
	a := archive{next: questions.Audit{}, url: strapi.URL, token: "t"}
	if _, err := a.Roast(context.Background(), roast.Request{Handle: "role", Event: "meetup", Scenario: &sc, Answers: []int{0}}, func(roast.Update) {}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-got:
		if e.Event != "meetup" || e.Scenario != "role" || len(e.Answers) != 1 || e.Answers[0].Title != "How do you start?" || e.Answers[0].Value != "Write code" {
			t.Errorf("the entry should carry the event, scenario and each answer, got %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the roast was never sent to Strapi")
	}
}

func TestAStrapiWithoutAnswersStillGetsTheRoast(t *testing.T) {
	var sent []entry
	strapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]entry
		json.NewDecoder(r.Body).Decode(&body)
		sent = append(sent, body["data"])
		switch e := body["data"]; {
		case e.Scenario != "":
			http.Error(w, `{"error":{"status":400,"name":"ValidationError","message":"Invalid key scenario"}}`, http.StatusBadRequest)
		case e.Answers != nil:
			http.Error(w, `{"error":{"status":400,"name":"ValidationError","message":"Invalid key answers"}}`, http.StatusBadRequest)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer strapi.Close()

	archive{url: strapi.URL, token: "t"}.save(entry{Code: "abcde", Handle: "role", Scenario: "role", Answers: []roast.Finding{{Title: "Q", Value: "A"}}})
	if len(sent) != 3 || sent[2].Scenario != "" || sent[2].Answers != nil || sent[2].Code != "abcde" {
		t.Errorf("want the entry saved once both new fields are dropped, got %+v", sent)
	}
}
