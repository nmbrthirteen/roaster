package event

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func quiz() Scenario {
	sc := Scenario{
		Key:    "ai",
		Intent: "how they use AI",
		Questions: []Question{
			{Text: "Tab or read?", Options: []Option{
				{Text: "Tab", Points: map[string]int{"tab": 2}},
				{Text: "Read", Points: map[string]int{"careful": 2}},
			}},
			{Text: "Tests?", Options: []Option{
				{Text: "Ship it", Points: map[string]int{"tab": 1}},
				{Text: "More tests", Points: map[string]int{"careful": 1}},
			}},
		},
		Outcomes: []Outcome{
			{Key: "tab", Label: "Tab Key Loyalist", Verdict: "You press Tab."},
			{Key: "careful", Label: "Careful One", Verdict: "You read it all."},
		},
	}
	sc.Normalise()
	return sc
}

func TestAScenarioPicksTheOutcomeItsAnswersEarn(t *testing.T) {
	sc := quiz()
	if err := sc.Check(); err != nil {
		t.Fatal(err)
	}
	if got := sc.Pick([]int{1, 1}).Key; got != "careful" {
		t.Errorf("Pick = %q, want careful", got)
	}
	if got := sc.Pick([]int{0, 0}).Key; got != "tab" {
		t.Errorf("Pick = %q, want tab", got)
	}
	// 2 to tab, 1 to careful.
	if got := sc.Pick([]int{0, 1}).Key; got != "tab" {
		t.Errorf("Pick = %q, want tab", got)
	}
}

func TestATieGoesToTheOutcomeListedFirst(t *testing.T) {
	sc := quiz()
	sc.Questions[0].Options[0].Points = map[string]int{"tab": 1}
	sc.Questions[1].Options[1].Points = map[string]int{"careful": 1}
	for range 20 {
		if got := sc.Pick([]int{0, 1}).Key; got != "tab" {
			t.Fatalf("Pick = %q, want the first outcome on a tie", got)
		}
	}
}

func TestCheckRefusesAScenarioAVisitorCouldGetStuckIn(t *testing.T) {
	for name, broke := range map[string]func(*Scenario){
		"no questions":         func(sc *Scenario) { sc.Questions = nil },
		"one option":           func(sc *Scenario) { sc.Questions[0].Options = sc.Questions[0].Options[:1] },
		"no outcomes":          func(sc *Scenario) { sc.Outcomes = nil },
		"points to nowhere":    func(sc *Scenario) { sc.Questions[0].Options[0].Points = map[string]int{"ghost": 1} },
		"outcome sans verdict": func(sc *Scenario) { sc.Outcomes[0].Verdict = "" },
		"model with no voice":  func(sc *Scenario) { sc.Result.Writer = WriterModel },
		"unknown language":     func(sc *Scenario) { sc.Lang = "fr" },
		"duplicate outcome":    func(sc *Scenario) { sc.Outcomes[1].Key = sc.Outcomes[0].Key },
	} {
		sc := quiz()
		broke(&sc)
		if err := sc.Check(); err == nil {
			t.Errorf("%s: Check passed", name)
		}
	}
}

func TestAnswersMustCoverEveryQuestionWithARealOption(t *testing.T) {
	sc := quiz()
	for _, bad := range [][]int{nil, {0}, {0, 2}, {-1, 0}, {0, 0, 0}} {
		if err := sc.Answered(bad); err == nil {
			t.Errorf("Answered(%v) passed", bad)
		}
	}
	if err := sc.Answered([]int{1, 0}); err != nil {
		t.Errorf("Answered refused real answers: %v", err)
	}
}

func TestABrokenScenarioIsSkippedAndTheEventStillLoads(t *testing.T) {
	dir := t.TempDir()
	raw := `{"code":"meetup","name":"Meetup","scenarios":[
		{"key":"good","questions":[{"text":"Q","options":[{"text":"a","points":{"x":1}},{"text":"b"}]}],
		 "outcomes":[{"key":"x","label":"X","verdict":"V"}]},
		{"key":"broken","questions":[]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ev, ok := set.Get("meetup")
	if !ok || len(ev.Scenarios) != 1 || ev.Scenarios[0].Key != "good" {
		t.Fatalf("the good scenario should load alone, got %+v", ev.Scenarios)
	}
	if len(set.Skipped) != 1 || !strings.Contains(set.Skipped[0], "broken") {
		t.Errorf("the broken scenario should be named in Skipped, got %q", set.Skipped)
	}
	if sc, _ := ev.Scenario("gone"); sc.Key != "good" {
		t.Errorf("a missing key should fall back to the first scenario, got %q", sc.Key)
	}
	if sc := ev.Scenarios[0]; sc.Lang != "en" || sc.Result.Writer != WriterOutcomes || sc.Result.Answers == "" {
		t.Errorf("a hand-written scenario should be filled in, got %+v", sc)
	}
}

func TestTheExampleEventsScenariosAllRun(t *testing.T) {
	set, err := Load(filepath.Join("..", "..", "events"))
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Skipped) != 0 {
		t.Fatalf("the example event should load whole, skipped %q", set.Skipped)
	}
	ev, _ := set.Get("example-event")
	if len(ev.Scenarios) < 2 {
		t.Errorf("the example should show an English and a Georgian scenario, got %d", len(ev.Scenarios))
	}
}
