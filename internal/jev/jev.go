// Package jev asks TypeSafe's Jev which of a scenario's outcomes fits a
// visitor's answers. Jev only chooses: it writes no text, so the stand prints
// the outcome exactly as the event file has it.
package jev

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

	"github.com/upgaming/roaster/internal/event"
)

const (
	endpoint = "https://api.typesafe.ai/v1/systemone"

	// Model is pinned. jev-latest moves without notice, and 1.14.0 picked
	// better than 1.16.0 on 30 Georgian answer sets.
	Model = "jev-1.14.0"

	// maxOptions is the most options one Choice question takes.
	maxOptions = 255
)

// Jev picks a scenario's outcome. It satisfies questions.Picker.
type Jev struct {
	Key   string       // from TYPESAFE_API_KEY; never logged
	Model string       // empty is Model
	URL   string       // empty is TypeSafe; tests set it
	HTTP  *http.Client // nil is one with no timeout of its own; the caller's context bounds it
}

type request struct {
	State     map[string]string   `json:"state"`
	Model     string              `json:"model"`
	Questions map[string]question `json:"questions"`
}

type question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type response struct {
	Model   string `json:"model"`
	Answers map[string]struct {
		Choice     string  `json:"choice"`
		Confidence float64 `json:"confidence"`
	} `json:"answers"`
	Usage struct {
		InputTokens int `json:"input_tokens"`
	} `json:"usage"`
}

// Pick returns the key of the outcome that fits the answers best and Jev's
// confidence in it. The answers must have passed Scenario.Answered.
func (j Jev) Pick(ctx context.Context, sc event.Scenario, answers []int) (string, float64, error) {
	if j.Key == "" {
		return "", 0, fmt.Errorf("no TypeSafe key")
	}
	if len(sc.Outcomes) > maxOptions {
		return "", 0, fmt.Errorf("jev takes at most %d outcomes, scenario %s has %d", maxOptions, sc.Key, len(sc.Outcomes))
	}
	model := j.Model
	if model == "" {
		model = Model
	}

	state := make(map[string]string, len(answers))
	for i, a := range answers {
		q := sc.Questions[i]
		state[q.Text] = q.Options[a].Text
	}
	criteria := make(map[string]string, len(sc.Outcomes))
	for _, o := range sc.Outcomes {
		criteria[o.Key] = describe(o)
	}
	body, err := json.Marshal(request{State: state, Model: model, Questions: map[string]question{
		"result": {Type: "choice", Instructions: instructions(sc), Criteria: criteria},
	}})
	if err != nil {
		return "", 0, err
	}

	url := j.URL
	if url == "" {
		url = endpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+j.Key)
	req.Header.Set("Content-Type", "application/json")
	client := j.HTTP
	if client == nil {
		client = &http.Client{}
	}

	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("jev: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("jev: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("jev: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw[:min(len(raw), 300)])))
	}
	var out response
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", 0, fmt.Errorf("jev: reply could not be read: %w", err)
	}
	a, ok := out.Answers["result"]
	if !ok {
		return "", 0, fmt.Errorf("jev: reply has no answer")
	}
	if _, known := criteria[a.Choice]; !known {
		return "", 0, fmt.Errorf("jev: picked %q, which is not an outcome", a.Choice)
	}
	slog.Info("jev pick",
		"model", out.Model,
		"scenario", sc.Key,
		"outcome", a.Choice,
		"confidence", a.Confidence,
		"input_tokens", out.Usage.InputTokens,
		"ms", time.Since(started).Milliseconds(),
	)
	return a.Choice, a.Confidence, nil
}

func instructions(sc event.Scenario) string {
	return "These are the questions a visitor was asked at an event, and the answers they gave. " +
		"What the questions are about: " + sc.Intent + " " +
		"Which of these statements fits the visitor best, judging by all their answers together?"
}

// describe is what Jev reads for an outcome: its About, or failing that the
// label and verdict a visitor would see.
func describe(o event.Outcome) string {
	if s := strings.TrimSpace(o.About); s != "" {
		return s
	}
	return o.Label + ": " + o.Verdict
}
