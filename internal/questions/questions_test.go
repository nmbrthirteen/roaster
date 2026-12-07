package questions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/roast"
	"github.com/upgaming/roaster/internal/verdict"
)

func scenario() *event.Scenario {
	sc := event.Scenario{
		Key:    "role",
		Name:   "Your role",
		Intent: "Which team fits them",
		Result: event.Result{Writer: event.WriterModel, Voice: "A warm career coach. No roast."},
		Questions: []event.Question{
			{Text: "How do you start?", Options: []event.Option{
				{Text: "Write code", Points: map[string]int{"backend": 1}},
				{Text: "Sketch it", Points: map[string]int{"frontend": 1}},
			}},
		},
		Outcomes: []event.Outcome{
			{Key: "backend", Label: "Backend", Verdict: "You like what runs behind the screen.", Actions: []string{"See the backend roles."}},
			{Key: "frontend", Label: "Frontend", Verdict: "You want it to look right.", Actions: []string{"See the frontend roles."}},
		},
	}
	return &sc
}

type writer struct {
	page   verdict.Page
	err    error
	prompt verdict.Prompt
}

func (w *writer) Write(ctx context.Context, p verdict.Prompt) (verdict.Page, error) {
	w.prompt = p
	return w.page, w.err
}

func run(t *testing.T, a Audit, sc *event.Scenario, answers ...int) (roast.Roast, []roast.Update) {
	t.Helper()
	var got []roast.Update
	r, err := a.Roast(context.Background(), roast.Request{Pack: roast.Questions, Handle: "role", Scenario: sc, Answers: answers}, func(u roast.Update) { got = append(got, u) })
	if err != nil {
		t.Fatal(err)
	}
	return r, got
}

func TestWithNoWriterTheOutcomePrintsAsWritten(t *testing.T) {
	r, updates := run(t, Audit{}, scenario(), 1)
	if r.Archetype != "Frontend" || r.Verdict != "You want it to look right." || r.Pack != roast.Questions || r.Scenario != "role" {
		t.Errorf("got %+v", r)
	}
	if r.Score != "" {
		t.Errorf("a result that is not a roast has no score, got %q", r.Score)
	}
	if len(r.Answers) != 1 || r.Answers[0].Title != "How do you start?" || r.Answers[0].Value != "Sketch it" {
		t.Errorf("the answers should pair question and pick, got %+v", r.Answers)
	}
	if last := updates[len(updates)-1]; last.Phase != roast.PhaseDone || last.Roast == nil {
		t.Errorf("the stream should end done, got %+v", last)
	}
}

func TestTheModelRewritesTheOutcomeInTheScenariosVoice(t *testing.T) {
	w := &writer{page: verdict.Page{Archetype: "Server Whisperer", Verdict: "You start in the terminal.", Actions: []string{"Open the backend roles today."}}}
	sc := scenario()
	sc.Lang = "ka"
	r, _ := run(t, Audit{Writer: w}, sc, 0)

	if r.Archetype != "Server Whisperer" || r.Verdict != "You start in the terminal." || r.Actions[0] != "Open the backend roles today." {
		t.Errorf("the written page should win, got %+v", r)
	}
	for _, want := range []string{"Which team fits them", "A warm career coach. No roast.", "Georgian"} {
		if !strings.Contains(w.prompt.System, want) {
			t.Errorf("the instruction should carry %q", want)
		}
	}
	for _, want := range []string{"How do you start?", "Write code", "Picked outcome: Backend", "1. See the backend roles."} {
		if !strings.Contains(w.prompt.User, want) {
			t.Errorf("the answers block should carry %q", want)
		}
	}
}

func TestAFailedOrUnprintableWriteFallsBackToTheOutcome(t *testing.T) {
	r, _ := run(t, Audit{Writer: &writer{err: errors.New("down")}}, scenario(), 0)
	if r.Verdict != "You like what runs behind the screen." {
		t.Errorf("a failed write should print the outcome, got %q", r.Verdict)
	}

	w := &writer{page: verdict.Page{Archetype: strings.Repeat("Long ", 20), Verdict: "visit www.example.com", Actions: []string{"a", "b"}}}
	r, _ = run(t, Audit{Writer: w}, scenario(), 0)
	if r.Archetype != "Backend" || r.Verdict != "You like what runs behind the screen." || r.Actions[0] != "See the backend roles." {
		t.Errorf("each unprintable line should keep its stock line, got %+v", r)
	}
}

func TestAnOutcomesScenarioNeverCallsTheModel(t *testing.T) {
	w := &writer{err: errors.New("should not be called")}
	sc := scenario()
	sc.Result.Writer = event.WriterOutcomes
	run(t, Audit{Writer: w}, sc, 0)
	if w.prompt.System != "" {
		t.Errorf("the model was asked to write an outcomes scenario")
	}
}

func TestBadRequestsAreRefused(t *testing.T) {
	a := Audit{}
	emit := func(roast.Update) {}
	if _, err := a.Roast(context.Background(), roast.Request{Pack: roast.Questions}, emit); !errors.Is(err, ErrNoScenario) {
		t.Errorf("no scenario: got %v", err)
	}
	if _, err := a.Roast(context.Background(), roast.Request{Scenario: scenario(), Answers: []int{5}}, emit); err == nil {
		t.Errorf("an option that does not exist should be refused")
	}
	broken := scenario()
	broken.Outcomes = nil
	if _, err := a.Roast(context.Background(), roast.Request{Scenario: broken, Answers: []int{0}}, emit); err == nil {
		t.Errorf("a scenario that fails Check should be refused")
	}
}
