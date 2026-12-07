package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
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
	}
	a.bg.run(func() { a.save(e) })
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
