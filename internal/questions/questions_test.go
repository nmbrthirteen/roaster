package questions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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

type picker struct {
	key   string
	err   error
	delay time.Duration
}

func (p picker) Pick(ctx context.Context, sc event.Scenario, answers []int) (string, float64, error) {
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return "", 0, ctx.Err()
	}
	return p.key, 0.7, p.err
}

func TestAPickerChoosesTheOutcomeAndItPrintsAsWritten(t *testing.T) {
	// The answer earns frontend its point; the picker overrules it.
	a := Audit{Writer: &writer{page: verdict.Page{Verdict: "Rewritten."}}}
	r, _ := run(t, a.WithPicker(picker{key: "backend"}).(Audit), scenario(), 1)
	if r.Archetype != "Backend" || r.Verdict != "You like what runs behind the screen." {
		t.Errorf("got %+v", r)
	}
}

func TestAFailingPickerFallsBackToThePoints(t *testing.T) {
	cases := map[string]picker{
		"error":   {err: errors.New("down")},
		"unknown": {key: "elsewhere"},
		"slow":    {key: "backend", delay: time.Second},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			a := Audit{Picker: p, PickTimeout: 50 * time.Millisecond}
			started := time.Now()
			r, _ := run(t, a, scenario(), 1)
			if r.Archetype != "Frontend" {
				t.Errorf("got %q, want the points' Frontend", r.Archetype)
			}
			if time.Since(started) > 500*time.Millisecond {
				t.Errorf("a slow picker held the visitor for %s", time.Since(started))
			}
		})
	}
}

type seen struct{ keys []string }

func (s *seen) Pick(ctx context.Context, sc event.Scenario, answers []int) (string, float64, error) {
	for _, o := range sc.Outcomes {
		s.keys = append(s.keys, o.Key)
	}
	return sc.Outcomes[len(sc.Outcomes)-1].Key, 0.9, nil
}

func TestWithLevelsThePickerChoosesOnlyWithinTheLevel(t *testing.T) {
	sc := scenario()
	sc.Questions[0].Options[1].Score = 1
	sc.Outcomes = append(sc.Outcomes, event.Outcome{Key: "data", Label: "Data", Verdict: "Numbers.", Comment: "„Told you.“"})
	sc.Levels = []event.Level{{Max: 0, Outcomes: []string{"backend"}}, {Max: 1, Outcomes: []string{"frontend", "data"}}}

	p := &seen{}
	r, _ := run(t, Audit{Picker: p}, sc, 1)
	if strings.Join(p.keys, ",") != "frontend,data" {
		t.Errorf("the picker should see only the level's outcomes, saw %v", p.keys)
	}
	if r.Archetype != "Data" || r.Outcome != "data" || r.Comment != "„Told you.“" {
		t.Errorf("got %+v", r)
	}

	p = &seen{}
	if r, _ := run(t, Audit{Picker: p}, sc, 0); r.Archetype != "Backend" || len(p.keys) != 0 {
		t.Errorf("a level with one outcome needs no picker: got %q, picker saw %v", r.Archetype, p.keys)
	}
}

func TestOnlyAnImageURLReachesTheRoast(t *testing.T) {
	for image, want := range map[string]string{
		"https://cdn.example.com/backend.jpg": "https://cdn.example.com/backend.jpg",
		"backend.png":                         "",
	} {
		sc := scenario()
		sc.Outcomes[0].Image = image
		if r, _ := run(t, Audit{}, sc, 0); r.Image != want {
			t.Errorf("image %q: roast carries %q, want %q", image, r.Image, want)
		}
	}
}

func TestTheRoastSaysHowItsOutcomeWasPicked(t *testing.T) {
	leveled := func() *event.Scenario {
		sc := scenario()
		sc.Questions[0].Options[1].Score = 1
		sc.Outcomes = append(sc.Outcomes, event.Outcome{Key: "data", Label: "Data", Verdict: "Numbers."})
		sc.Levels = []event.Level{{Max: 0, Outcomes: []string{"backend"}}, {Max: 1, Outcomes: []string{"frontend", "data"}}}
		return sc
	}
	cases := []struct {
		name       string
		audit      Audit
		answer     int
		by         string
		confidence *float64
		level      int
	}{
		{"jev chose", Audit{Picker: &seen{}}, 1, roast.PickedJev, ptr(0.9), 1},
		{"jev failed", Audit{Picker: picker{err: errors.New("down")}, PickTimeout: 50 * time.Millisecond}, 1, roast.PickedFallback, nil, 1},
		{"one outcome in the level", Audit{Picker: &seen{}}, 0, roast.PickedPoints, nil, 0},
		{"no picker", Audit{}, 1, roast.PickedPoints, nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := run(t, c.audit, leveled(), c.answer)
			if r.PickedBy != c.by {
				t.Errorf("picked by %q, want %q", r.PickedBy, c.by)
			}
			if (r.Confidence == nil) != (c.confidence == nil) || (r.Confidence != nil && *r.Confidence != *c.confidence) {
				t.Errorf("confidence %v, want %v", r.Confidence, c.confidence)
			}
			if r.LevelScore == nil || *r.LevelScore != c.level {
				t.Errorf("level score %v, want %d", r.LevelScore, c.level)
			}
		})
	}

	if r, _ := run(t, Audit{}, scenario(), 1); r.LevelScore != nil {
		t.Errorf("a scenario without levels has no level score, got %d", *r.LevelScore)
	}
}

func ptr(f float64) *float64 { return &f }
