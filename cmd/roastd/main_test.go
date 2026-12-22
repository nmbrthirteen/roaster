package main

import (
	"context"
	"strings"
	"testing"

	"github.com/upgaming/roaster/internal/jev"
	"github.com/upgaming/roaster/internal/questions"
	"github.com/upgaming/roaster/internal/roast"
	"github.com/upgaming/roaster/internal/verdict"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestSettingsRefuseToStartUnsafe(t *testing.T) {
	good := "a-terminal-token-long-enough-1"
	for name, vars := range map[string]map[string]string{
		"no GitHub token":   {"TERMINAL_TOKENS": good},
		"no terminals":      {"GITHUB_TOKEN": "x"},
		"a typed password":  {"GITHUB_TOKEN": "x", "TERMINAL_TOKENS": good + ",hunter2"},
		"a nonsense number": {"GITHUB_TOKEN": "x", "TERMINAL_TOKENS": good, "ROAST_PARALLEL": "lots"},
	} {
		if _, err := fromEnv(env(vars)); err == nil {
			t.Errorf("%s: the service should refuse to start", name)
		}
	}
}

func TestSettingsReadTheEnvironment(t *testing.T) {
	cfg, err := fromEnv(env(map[string]string{
		"GITHUB_TOKEN":      "x",
		"ANTHROPIC_API_KEY": "y",
		"TERMINAL_TOKENS":   " a-terminal-token-long-enough-1 , a-terminal-token-long-enough-2 ,",
		"ROAST_OPT_OUT":     "@Somebody, another",
		"PORT":              "9000",
		"ROAST_PARALLEL":    "4",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.addr != ":9000" || cfg.parallel != 4 || cfg.writer != "anthropic" {
		t.Errorf("got %+v", cfg)
	}
	if len(cfg.tokens) != 2 || strings.HasPrefix(cfg.tokens[0], " ") {
		t.Errorf("tokens should be trimmed and blanks dropped, got %q", cfg.tokens)
	}
	if !cfg.optOut["somebody"] || !cfg.optOut["another"] {
		t.Errorf("opt-outs should be folded the way the cache folds handles, got %v", cfg.optOut)
	}
}

func TestNoModelKeyStillRuns(t *testing.T) {
	cfg, err := fromEnv(env(map[string]string{"GITHUB_TOKEN": "x", "TERMINAL_TOKENS": "a-terminal-token-long-enough-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.writer != "" {
		t.Errorf("with no key the verdict should come from the numbers, got %q", cfg.writer)
	}
}

func TestOpenAIIsUsedWhenItsKeyIsThere(t *testing.T) {
	base := map[string]string{"GITHUB_TOKEN": "x", "TERMINAL_TOKENS": "a-terminal-token-long-enough-1"}

	with := func(extra map[string]string) settings {
		t.Helper()
		vars := map[string]string{}
		for k, v := range base {
			vars[k] = v
		}
		for k, v := range extra {
			vars[k] = v
		}
		cfg, err := fromEnv(env(vars))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	if cfg := with(map[string]string{"OPENAI_API_KEY": "k"}); cfg.writer != "openai" {
		t.Errorf("OpenAI key alone: got %q", cfg.writer)
	}
	if cfg := with(map[string]string{"OPENAI_API_KEY": "k", "ANTHROPIC_API_KEY": "a"}); cfg.writer != "openai" {
		t.Errorf("both keys: OpenAI should win, got %q", cfg.writer)
	}
	if cfg := with(map[string]string{"OPENAI_API_KEY": "k", "OPENAI_MODEL": "gpt-5.6-luna"}); cfg.model != "gpt-5.6-luna" {
		t.Errorf("the model override should be read, got %q", cfg.model)
	}
}

func TestXAIEnablesGrok(t *testing.T) {
	cfg, err := fromEnv(env(map[string]string{
		"GITHUB_TOKEN":    "x",
		"TERMINAL_TOKENS": "a-terminal-token-long-enough-1",
		"XAI_API_KEY":     "xai-key",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.writer != "grok" || cfg.grokModel != "grok-4.6" {
		t.Errorf("got writer %q and model %q", cfg.writer, cfg.grokModel)
	}
}

func TestModelRouterRejectsAnUnconfiguredModel(t *testing.T) {
	r := modelRouter{}
	_, err := r.Roast(context.Background(), roast.Request{ModelProvider: "grok"}, func(roast.Update) {})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("got %v", err)
	}
}

type fakeAudit struct {
	writer verdict.Writer
	picker questions.Picker
}

func (f fakeAudit) Roast(ctx context.Context, req roast.Request, emit func(roast.Update)) (roast.Roast, error) {
	return roast.Roast{}, nil
}

func (f fakeAudit) WithWriter(w verdict.Writer) roast.Provider {
	f.writer = w
	return recorded{f}
}

type pickableAudit struct{ fakeAudit }

func (p pickableAudit) WithPicker(pk questions.Picker) roast.Provider {
	p.picker = pk
	return recorded{p.fakeAudit}
}

// recorded hands back which model the router chose, through the roast.
type recorded struct{ f fakeAudit }

func (r recorded) Roast(ctx context.Context, req roast.Request, emit func(roast.Update)) (roast.Roast, error) {
	switch {
	case r.f.picker != nil:
		return roast.Roast{Archetype: "picker"}, nil
	case r.f.writer != nil:
		return roast.Roast{Archetype: "writer"}, nil
	}
	return roast.Roast{Archetype: "none"}, nil
}

type namedWriter struct{}

func (namedWriter) Write(ctx context.Context, p verdict.Prompt) (verdict.Page, error) {
	return verdict.Page{}, nil
}

func TestJevPicksForQuestionsAndTheDefaultWritesElsewhere(t *testing.T) {
	writers := map[string]verdict.Writer{"grok": namedWriter{}}
	pickers := map[string]questions.Picker{"jev": jev.Jev{Key: "k"}}
	req := roast.Request{ModelProvider: "jev"}

	got, err := modelRouter{audit: pickableAudit{}, writers: writers, pickers: pickers, fallback: "grok"}.Roast(context.Background(), req, func(roast.Update) {})
	if err != nil || got.Archetype != "picker" {
		t.Errorf("questions with jev: got %q, %v", got.Archetype, err)
	}
	got, err = modelRouter{audit: fakeAudit{}, writers: writers, pickers: pickers, fallback: "grok"}.Roast(context.Background(), req, func(roast.Update) {})
	if err != nil || got.Archetype != "writer" {
		t.Errorf("github with jev: got %q, %v", got.Archetype, err)
	}
}

func TestTypeSafeKeyIsRead(t *testing.T) {
	cfg, err := fromEnv(env(map[string]string{
		"GITHUB_TOKEN":     "x",
		"TERMINAL_TOKENS":  "a-terminal-token-long-enough-1",
		"TYPESAFE_API_KEY": "ts-key",
		"JEV_MODEL":        "jev-1.16.0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.typeSafe != "ts-key" || cfg.jevModel != "jev-1.16.0" {
		t.Errorf("got key %q and model %q", cfg.typeSafe, cfg.jevModel)
	}
}
