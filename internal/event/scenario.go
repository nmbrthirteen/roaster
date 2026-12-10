package event

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Scenario is a set of questions a visitor answers by tapping, and what they
// get back for it. An event can carry several; the hidden menu picks one.
// What the questions are about and how the result reads are both the
// scenario's to say, so one stand can run a roast at one event and a career
// match at the next.
type Scenario struct {
	Key      string `json:"key"`
	Name     string `json:"name"`     // in the hidden menu and on the receipt
	Lang     string `json:"lang"`     // "en" or "ka"; the language the result is written in
	Headline string `json:"headline"` // the start screen's headline
	Lede     string `json:"lede"`     // under it
	Start    string `json:"start"`    // the start button

	// Waiting are the lines the wait screen cycles through while the result
	// is written. Empty uses the stand's own, in the scenario's language.
	Waiting []string `json:"waiting,omitempty"`

	// Ask is how many questions each visitor gets, drawn at random from
	// Questions on every start. Zero asks every question, in order.
	Ask int `json:"ask,omitempty"`

	// Intent says what the questions are about, for whoever writes the result.
	Intent string `json:"intent"`

	Result    Result     `json:"result"`
	Questions []Question `json:"questions"`
	Outcomes  []Outcome  `json:"outcomes"`
}

// Result is how the answers become a page and a receipt.
type Result struct {
	// Writer is WriterOutcomes to print the picked outcome as written, or
	// WriterModel to have the roast service's model rewrite it in Voice. A
	// model that fails or is not configured falls back to the outcome.
	Writer string `json:"writer"`
	// Voice is the instruction the model writes in: the tone, who is talking,
	// what the result is for. Only WriterModel reads it.
	Voice string `json:"voice,omitempty"`

	// Receipt is ReceiptFull to print every answer under the result, or
	// ReceiptShort to print the result alone and leave the answers to the
	// share page. Empty is full.
	Receipt string `json:"receipt,omitempty"`

	Title     string `json:"title,omitempty"`     // receipt masthead; empty keeps the event's
	Verdict   string `json:"verdict,omitempty"`   // heading over the verdict
	Strengths string `json:"strengths,omitempty"` // heading over the strengths
	Actions   string `json:"actions,omitempty"`   // heading over the actions
	Answers   string `json:"answers,omitempty"`   // heading over the answers
}

type Question struct {
	Text    string   `json:"text"`
	Options []Option `json:"options"`
}

// Option is one tappable answer. Points go to outcomes by key; the outcome
// with the most points across every answer is the result.
type Option struct {
	Text   string         `json:"text"`
	Points map[string]int `json:"points,omitempty"`
}

// Outcome is one result a visitor can land on, written in full so it prints
// with no model at all.
type Outcome struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"` // the title on screen and receipt
	Verdict   string   `json:"verdict"`
	Strengths []string `json:"strengths,omitempty"`
	Actions   []string `json:"actions,omitempty"`
}

const (
	WriterOutcomes = "outcomes"
	WriterModel    = "model"

	ReceiptFull  = "full"
	ReceiptShort = "short"

	// Bounds keep a scenario on one screen per question and inside the roast
	// service's request limit.
	MaxQuestions = 12
	MaxOptions   = 6
	// maxPool caps the questions a scenario that draws can hold. Only the
	// drawn ones go to the roast service, so only MaxQuestions bounds a request.
	maxPool  = 60
	maxText  = 240
	maxLines = 5
)

// Normalise fills what a hand-written scenario left out.
func (sc *Scenario) Normalise() {
	if sc.Lang == "" {
		sc.Lang = "en"
	}
	if sc.Name == "" {
		sc.Name = sc.Key
	}
	if sc.Headline == "" {
		sc.Headline = sc.Name
	}
	if sc.Start == "" {
		sc.Start = "Start"
	}
	if sc.Result.Writer == "" {
		sc.Result.Writer = WriterOutcomes
	}
	if sc.Result.Receipt == "" {
		sc.Result.Receipt = ReceiptFull
	}
	r := &sc.Result
	r.Verdict = or(r.Verdict, "The verdict")
	r.Strengths = or(r.Strengths, "Strengths")
	r.Actions = or(r.Actions, "Action items")
	r.Answers = or(r.Answers, "Your answers")
}

func or(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// Check reports the first thing that would stop the scenario from running.
// The stand and the roast service both run it, so a scenario that reaches a
// visitor always has an answer for every path through it.
func (sc Scenario) Check() error {
	if sc.Key == "" {
		return fmt.Errorf("scenario needs a key")
	}
	if sc.Lang != "en" && sc.Lang != "ka" {
		return fmt.Errorf("scenario %s: lang must be en or ka, not %q", sc.Key, sc.Lang)
	}
	if sc.Result.Writer != WriterOutcomes && sc.Result.Writer != WriterModel {
		return fmt.Errorf("scenario %s: result writer must be %q or %q", sc.Key, WriterOutcomes, WriterModel)
	}
	if sc.Result.Writer == WriterModel && strings.TrimSpace(sc.Result.Voice) == "" {
		return fmt.Errorf("scenario %s: a model writer needs a voice", sc.Key)
	}
	if sc.Result.Receipt != ReceiptFull && sc.Result.Receipt != ReceiptShort {
		return fmt.Errorf("scenario %s: result receipt must be %q or %q", sc.Key, ReceiptFull, ReceiptShort)
	}
	if len(sc.Waiting) > maxLines*2 {
		return fmt.Errorf("scenario %s: at most %d waiting lines", sc.Key, maxLines*2)
	}
	for _, l := range sc.Waiting {
		if strings.TrimSpace(l) == "" || utf8.RuneCountInString(l) > maxText {
			return fmt.Errorf("scenario %s: every waiting line needs text of at most %d characters", sc.Key, maxText)
		}
	}
	if sc.Ask == 0 {
		if n := len(sc.Questions); n == 0 || n > MaxQuestions {
			return fmt.Errorf("scenario %s: needs 1 to %d questions, has %d", sc.Key, MaxQuestions, n)
		}
	} else {
		if sc.Ask < 0 || sc.Ask > MaxQuestions {
			return fmt.Errorf("scenario %s: ask must be 1 to %d, not %d", sc.Key, MaxQuestions, sc.Ask)
		}
		if n := len(sc.Questions); n < sc.Ask || n > maxPool {
			return fmt.Errorf("scenario %s: asks %d, so needs %d to %d questions, has %d", sc.Key, sc.Ask, sc.Ask, maxPool, n)
		}
	}
	if len(sc.Outcomes) == 0 {
		return fmt.Errorf("scenario %s: needs at least one outcome", sc.Key)
	}
	outcomes := map[string]bool{}
	for _, o := range sc.Outcomes {
		if o.Key == "" || outcomes[o.Key] {
			return fmt.Errorf("scenario %s: every outcome needs its own key", sc.Key)
		}
		if strings.TrimSpace(o.Label) == "" || strings.TrimSpace(o.Verdict) == "" {
			return fmt.Errorf("scenario %s: outcome %s needs a label and a verdict", sc.Key, o.Key)
		}
		if len(o.Strengths) > maxLines || len(o.Actions) > maxLines {
			return fmt.Errorf("scenario %s: outcome %s has more than %d strengths or actions", sc.Key, o.Key, maxLines)
		}
		for _, l := range append(append([]string{o.Label, o.Verdict}, o.Strengths...), o.Actions...) {
			if utf8.RuneCountInString(l) > maxText {
				return fmt.Errorf("scenario %s: outcome %s has a line over %d characters", sc.Key, o.Key, maxText)
			}
		}
		outcomes[o.Key] = true
	}
	for i, q := range sc.Questions {
		if strings.TrimSpace(q.Text) == "" || utf8.RuneCountInString(q.Text) > maxText {
			return fmt.Errorf("scenario %s: question %d needs text of at most %d characters", sc.Key, i+1, maxText)
		}
		if n := len(q.Options); n < 2 || n > MaxOptions {
			return fmt.Errorf("scenario %s: question %d needs 2 to %d options, has %d", sc.Key, i+1, MaxOptions, n)
		}
		for j, o := range q.Options {
			if strings.TrimSpace(o.Text) == "" || utf8.RuneCountInString(o.Text) > maxText {
				return fmt.Errorf("scenario %s: question %d option %d needs text of at most %d characters", sc.Key, i+1, j+1, maxText)
			}
			for k := range o.Points {
				if !outcomes[k] {
					return fmt.Errorf("scenario %s: question %d option %d gives points to %q, which is not an outcome", sc.Key, i+1, j+1, k)
				}
			}
		}
	}
	return nil
}

// Draw is the scenario as one visitor saw it: the questions at picks, in that
// order. A scenario that asks every question takes no picks and comes back as
// it is. What Draw returns asks every question, so the roast service checks
// and scores it with no idea there was a pool.
func (sc Scenario) Draw(picks []int) (Scenario, error) {
	if sc.Ask == 0 {
		if len(picks) != 0 {
			return Scenario{}, fmt.Errorf("scenario %s asks every question in order", sc.Key)
		}
		return sc, nil
	}
	if len(picks) != sc.Ask {
		return Scenario{}, fmt.Errorf("scenario %s asks %d questions, got %d", sc.Key, sc.Ask, len(picks))
	}
	seen := map[int]bool{}
	drawn := make([]Question, len(picks))
	for i, p := range picks {
		if p < 0 || p >= len(sc.Questions) || seen[p] {
			return Scenario{}, fmt.Errorf("scenario %s has no question %d to ask, or asked it twice", sc.Key, p+1)
		}
		seen[p] = true
		drawn[i] = sc.Questions[p]
	}
	sc.Questions, sc.Ask = drawn, 0
	return sc, nil
}

// Answered checks a visitor's answers against the questions: one per
// question, each an option index.
func (sc Scenario) Answered(answers []int) error {
	if len(answers) != len(sc.Questions) {
		return fmt.Errorf("answer all %d questions", len(sc.Questions))
	}
	for i, a := range answers {
		if a < 0 || a >= len(sc.Questions[i].Options) {
			return fmt.Errorf("question %d has no option %d", i+1, a+1)
		}
	}
	return nil
}

// Pick is the outcome the answers earn most points for. A tie goes to the
// outcome listed first, so the same answers always land in the same place.
// The answers must have passed Answered.
func (sc Scenario) Pick(answers []int) Outcome {
	score := map[string]int{}
	for i, a := range answers {
		for k, n := range sc.Questions[i].Options[a].Points {
			score[k] += n
		}
	}
	best := sc.Outcomes[0]
	for _, o := range sc.Outcomes[1:] {
		if score[o.Key] > score[best.Key] {
			best = o
		}
	}
	return best
}

// Scenario finds one of the event's scenarios by key, falling back to the
// first so a stand whose saved key went away still has questions to ask.
func (e Event) Scenario(key string) (Scenario, bool) {
	for _, sc := range e.Scenarios {
		if sc.Key == key {
			return sc, true
		}
	}
	if len(e.Scenarios) > 0 {
		return e.Scenarios[0], true
	}
	return Scenario{}, false
}
