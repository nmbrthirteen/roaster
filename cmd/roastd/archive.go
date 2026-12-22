package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/upgaming/roaster/internal/roast"
)

// archive saves every finished roast to Strapi, which serves the page the
// receipt's QR code points at. It never holds the stand up: the entry is sent
// after the visitor has their roast, and a slow or failing Strapi costs the
// share page, not the receipt.
type archive struct {
	next  roast.Provider
	url   string // Strapi's base URL
	token string // a Strapi API token allowed to create roast entries and mark them printed
	http  *http.Client
	bg    *background
	// sent remembers what each event last told Strapi, so a busy event
	// syncs once per change rather than once per roast. Nil syncs every time.
	sent *sentEvents
}

type entry struct {
	Code      string          `json:"code"`
	Handle    string          `json:"handle"`
	Pack      string          `json:"pack,omitempty"`
	Event     string          `json:"event,omitempty"`
	Terminal  string          `json:"terminal,omitempty"`
	Score     string          `json:"score"`
	ScoreTag  string          `json:"scoreTag"`
	Archetype string          `json:"archetype,omitempty"`
	Verdict   string          `json:"verdict"`
	Metrics   []roast.Metric  `json:"metrics"`
	Actions   []string        `json:"actions"`
	Strengths []string        `json:"strengths,omitempty"`
	Findings  []roast.Finding `json:"findings,omitempty"`
	Habits    []roast.Finding `json:"habits,omitempty"`
	Story     []roast.Section `json:"story,omitempty"`
	Exhibit   *roast.Item     `json:"exhibit,omitempty"`
	Heat      [][7]int        `json:"heat,omitempty"`
	Feed      []roast.Item    `json:"feed,omitempty"`

	// A questions roast: the scenario asked and each question with its answer.
	Scenario string          `json:"scenario,omitempty"`
	Answers  []roast.Finding `json:"answers,omitempty"`
	Outcome  string          `json:"outcome,omitempty"`
	Comment  string          `json:"comment,omitempty"`
	Image    string          `json:"image,omitempty"`

	// How the questions result was picked, for reading results in Strapi.
	LevelScore *int     `json:"levelScore,omitempty"`
	PickedBy   string   `json:"pickedBy,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`

	// Labels are the headings the receipt printed, so the share page can
	// print the same ones without depending on the event record.
	Labels *scenarioWords `json:"labels,omitempty"`
}

func (a archive) Roast(ctx context.Context, req roast.Request, emit func(roast.Update)) (roast.Roast, error) {
	var feed []roast.Item
	r, err := a.next.Roast(ctx, req, func(u roast.Update) {
		if u.Phase == roast.PhaseFeed {
			feed = u.Feed
		}
		emit(u)
	})
	if err != nil {
		return r, err
	}
	e := entry{
		Code: r.Code, Handle: r.Handle, Pack: r.Pack, Event: req.Event, Terminal: req.Terminal,
		Score: r.Score, ScoreTag: r.ScoreTag, Archetype: r.Archetype, Verdict: r.Verdict, Metrics: r.Metrics,
		Actions: r.Actions, Strengths: r.Strengths, Findings: r.Findings, Habits: r.Habits, Story: r.Story,
		Exhibit: r.Exhibit, Heat: r.Heat, Feed: feed, Scenario: r.Scenario, Answers: r.Answers,
		Outcome: r.Outcome, Comment: r.Comment, Image: r.Image,
		LevelScore: r.LevelScore, PickedBy: r.PickedBy, Confidence: r.Confidence,
		Labels: syncFor(req).Scenario,
	}
	a.bg.run(func() { a.save(e) })
	if req.Event != "" {
		a.bg.run(func() { a.syncEvent(req) })
	}
	return r, nil
}

// Search passes straight through: a search is not a roast, so nothing is saved.
func (a archive) Search(ctx context.Context, s roast.Search) ([]roast.Candidate, error) {
	searcher, ok := a.next.(roast.Searcher)
	if !ok {
		return nil, fmt.Errorf("this roast service cannot search by name")
	}
	return searcher.Search(ctx, s)
}

func (a archive) save(e entry) {
	ctx, cancel := context.WithTimeout(a.bg.context(), 10*time.Second)
	defer cancel()

	status, reply, err := a.post(ctx, e)
	for err == nil && status == http.StatusBadRequest {
		field := dropNewer(&e, reply)
		if field == "" {
			break
		}
		slog.Warn("archive", "code", e.Code, "err", "Strapi has no "+field+" field; saved without it")
		status, reply, err = a.post(ctx, e)
	}
	if err != nil {
		slog.Error("archive", "code", e.Code, "err", err)
		return
	}
	if status != http.StatusOK && status != http.StatusCreated {
		slog.Error("archive", "code", e.Code, "err", fmt.Sprintf("Strapi answered %d", status))
		return
	}
	slog.Info("archive", "code", e.Code)
}

// dropNewer clears the field Strapi refused, when it is one added after the
// first roast entry. A Strapi deployed behind roastd refuses a whole entry over
// one unknown key, and a roast saved without it beats a roast not saved. It
// names the field it cleared, or nothing when the refusal was about something
// else.
func dropNewer(e *entry, reply string) string {
	switch {
	case e.Archetype != "" && strings.Contains(reply, "archetype"):
		e.Archetype = ""
		return "archetype"
	case e.Scenario != "" && strings.Contains(reply, "scenario"):
		e.Scenario = ""
		return "scenario"
	case e.Answers != nil && strings.Contains(reply, "answers"):
		e.Answers = nil
		return "answers"
	case e.Outcome != "" && strings.Contains(reply, "outcome"):
		e.Outcome = ""
		return "outcome"
	case e.Comment != "" && strings.Contains(reply, "comment"):
		e.Comment = ""
		return "comment"
	case e.Image != "" && strings.Contains(reply, "image"):
		e.Image = ""
		return "image"
	case e.LevelScore != nil && strings.Contains(reply, "levelScore"):
		e.LevelScore = nil
		return "levelScore"
	case e.PickedBy != "" && strings.Contains(reply, "pickedBy"):
		e.PickedBy = ""
		return "pickedBy"
	case e.Confidence != nil && strings.Contains(reply, "confidence"):
		e.Confidence = nil
		return "confidence"
	case e.Labels != nil && strings.Contains(reply, "labels"):
		e.Labels = nil
		return "labels"
	}
	return ""
}

func (a archive) post(ctx context.Context, e entry) (int, string, error) {
	body, err := json.Marshal(map[string]entry{"data": e})
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(a.url, "/")+"/api/roast-entries", bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)

	client := a.http
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	return res.StatusCode, string(reply), nil
}

// printedRetries is how long to wait before each new try at marking a receipt
// printed. The entry is saved after the roast, so a quick print can land first.
var printedRetries = []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second}

// markPrinted tells Strapi a stand printed this roast's receipt.
func (a archive) markPrinted(code string) {
	for try := 0; ; try++ {
		status, err := a.call(http.MethodPost, "/api/roaster/entries/"+code+"/printed")
		switch {
		case err == nil && status < 300:
			slog.Info("printed", "code", code)
			return
		case err == nil && status != http.StatusNotFound:
			slog.Error("printed", "code", code, "err", fmt.Sprintf("Strapi answered %d", status))
			return
		case try == len(printedRetries):
			slog.Error("printed", "code", code, "err", fmt.Sprint("gave up: ", errOr(err, "no entry")))
			return
		}
		select {
		case <-time.After(printedRetries[try]):
		case <-a.bg.context().Done():
			slog.Error("printed", "code", code, "err", "stopped by shutdown")
			return
		}
	}
}

func (a archive) call(method, path string) (int, error) {
	ctx, cancel := context.WithTimeout(a.bg.context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.url, "/")+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	client := a.http
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

func errOr(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

// eventSync is what the event record learns from a roast: the pack the stand
// runs, for an event Strapi has not seen yet, and the scenario's own words, so
// the share page can show any scenario in its language.
type eventSync struct {
	Name     string         `json:"name,omitempty"`
	Pack     string         `json:"pack"`
	Scenario *scenarioWords `json:"scenario,omitempty"`
}

type scenarioWords struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Lang      string `json:"lang"`
	Title     string `json:"title,omitempty"`
	Verdict   string `json:"verdict"`
	Strengths string `json:"strengths"`
	Actions   string `json:"actions"`
	Comment   string `json:"comment,omitempty"`
	Answers   string `json:"answers"`
}

func syncFor(req roast.Request) eventSync {
	s := eventSync{Name: req.EventName, Pack: req.Pack}
	if req.Scenario != nil {
		sc := *req.Scenario
		sc.Normalise()
		r := sc.Result
		s.Scenario = &scenarioWords{
			Key: sc.Key, Name: sc.Name, Lang: sc.Lang, Title: r.Title,
			Verdict: r.Verdict, Strengths: r.Strengths, Actions: r.Actions, Comment: r.Comment, Answers: r.Answers,
		}
	}
	return s
}

type sentEvents struct {
	mu   sync.Mutex
	last map[string]string
}

func (s *sentEvents) same(key, body string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last[key] == body
}

func (s *sentEvents) remember(key, body string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = map[string]string{}
	}
	s.last[key] = body
}

// syncEvent creates or updates the roast's event in Strapi. Like save, it
// never holds the stand up, and a Strapi that cannot take it yet costs the
// share page its scenario headings, not the roast.
func (a archive) syncEvent(req roast.Request) {
	body, err := json.Marshal(syncFor(req))
	if err != nil {
		slog.Error("event sync", "event", req.Event, "err", err)
		return
	}
	key := req.Event
	if req.Scenario != nil {
		key += "/" + req.Scenario.Key
	}
	if a.sent.same(key, string(body)) {
		return
	}

	ctx, cancel := context.WithTimeout(a.bg.context(), 10*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(a.url, "/")+"/api/roaster/events/"+url.PathEscape(req.Event), bytes.NewReader(body))
	if err != nil {
		slog.Error("event sync", "event", req.Event, "err", err)
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+a.token)
	client := a.http
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(httpReq)
	if err != nil {
		slog.Error("event sync", "event", req.Event, "err", err)
		return
	}
	reply, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	res.Body.Close()
	if res.StatusCode >= 300 {
		slog.Error("event sync", "event", req.Event, "err", fmt.Sprintf("Strapi answered %d: %s", res.StatusCode, reply))
		return
	}
	a.sent.remember(key, string(body))
	slog.Info("event sync", "event", req.Event)
}
