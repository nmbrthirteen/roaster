package event

import (
	"fmt"
	"regexp"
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
	// Questions on every start. Zero asks every question, in order. When the
	// questions have categories, Ask is the number of categories and each
	// visitor gets one question from each, in the order the categories first
	// appear.
	Ask int `json:"ask,omitempty"`

	// Shuffle shows each question's options in a fresh random order.
	Shuffle bool `json:"shuffle,omitempty"`

	// MinWait is how many seconds the wait screen stays up at least, so every
	// waiting line gets read. Zero is the stand's own minimum.
	MinWait float64 `json:"minWait,omitempty"`

	// Formulas float over the wait screen in place of the visitor's answers.
	Formulas []string `json:"formulas,omitempty"`

	// WaitImage shows on the wait screen: an https URL, or a file name in the
	// events folder's media folder.
	WaitImage string `json:"waitImage,omitempty"`

	// Art is the scenario's own pictures around the start screen and questions.
	Art Art `json:"art,omitzero"`

	// Intent says what the questions are about, for whoever writes the result.
	Intent string `json:"intent"`

	Result    Result     `json:"result"`
	Questions []Question `json:"questions"`
	Outcomes  []Outcome  `json:"outcomes"`

	// Levels, when set, pick the outcome from the total of the options'
	// scores in place of points: the first level whose Max the total does not
	// pass holds the candidates, and the first candidate is the result unless
	// a picker chooses another.
	Levels []Level `json:"levels,omitempty"`
}

// Art is a scenario's pictures. Each is an https URL, or a file name in the
// events folder's media folder; empty leaves its place empty.
type Art struct {
	Left  string `json:"left,omitempty"`  // stands at the lower left of the start screen
	Right string `json:"right,omitempty"` // stands at the lower right of the start screen
	// Middle stands under the start button, or beside it on a wide screen.
	Middle string `json:"middle,omitempty"`
	// Flyer hovers at the top of the start screen and flies to and fro across
	// the questions. It is drawn facing right and mirrored on the way back.
	Flyer string `json:"flyer,omitempty"`
}

// Level is a band of total scores and the outcomes it can land on.
type Level struct {
	Max      int      `json:"max"`
	Outcomes []string `json:"outcomes"`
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

	Title     string `json:"title,omitempty"`     // receipt masthead and result screen title; empty keeps the event's
	Verdict   string `json:"verdict,omitempty"`   // heading over the verdict
	Strengths string `json:"strengths,omitempty"` // heading over the strengths
	Actions   string `json:"actions,omitempty"`   // heading over the actions
	Comment   string `json:"comment,omitempty"`   // heading over the outcome's comment
	Answers   string `json:"answers,omitempty"`   // heading over the answers

	Print string `json:"print,omitempty"` // the result screen's print button; empty is the stand's
	Scan  string `json:"scan,omitempty"`  // the line under the result screen's QR; empty keeps the stand's heading beside it
	Again string `json:"again,omitempty"` // the result screen's restart button, before and after printing; empty is the stand's
}

type Question struct {
	Text     string   `json:"text"`
	Category string   `json:"category,omitempty"`
	Options  []Option `json:"options"`
}

// Option is one tappable answer. Points go to outcomes by key; the outcome
// with the most points across every answer is the result.
type Option struct {
	Text   string         `json:"text"`
	Points map[string]int `json:"points,omitempty"`
	Score  int            `json:"score,omitempty"` // counts toward Levels
}

// Outcome is one result a visitor can land on, written in full so it prints
// with no model at all.
type Outcome struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"` // the title on screen and receipt
	Verdict   string   `json:"verdict"`
	Strengths []string `json:"strengths,omitempty"`
	Actions   []string `json:"actions,omitempty"`

	Comment string `json:"comment,omitempty"` // one line under Result.Comment

	// Image shows on the result screen: an https URL, or a file name in the
	// events folder's media folder.
	Image string `json:"image,omitempty"`

	// About describes who lands here, for a picker model such as Jev. It is
	// never shown. Empty sends the label and verdict instead.
	About string `json:"about,omitempty"`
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
	maxPool    = 60
	maxText    = 240
	maxLines   = 5
	maxWait    = 20
	maxFormula = 40
	// An about is read by a picker model and never printed, so it may run
	// longer than a printed line.
	maxAbout = 480
)

// mediaName is a file the stand serves from its events folder's media folder.
var mediaName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.(gif|png|jpg|jpeg|webp)$`)

// MediaOK reports whether s names an image the stand can show.
func MediaOK(s string) bool {
	return s == "" || strings.HasPrefix(s, "https://") || mediaName.MatchString(s)
}

// Pictures lists every image the scenario shows, places left empty included.
func (sc Scenario) Pictures() []string {
	out := []string{sc.WaitImage, sc.Art.Left, sc.Art.Middle, sc.Art.Right, sc.Art.Flyer}
	for _, o := range sc.Outcomes {
		out = append(out, o.Image)
	}
	return out
}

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
	r.Comment = or(r.Comment, "Comment")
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
	if sc.MinWait < 0 || sc.MinWait > maxWait {
		return fmt.Errorf("scenario %s: minWait must be 0 to %d seconds", sc.Key, maxWait)
	}
	if len(sc.Formulas) > maxLines*4 {
		return fmt.Errorf("scenario %s: at most %d formulas", sc.Key, maxLines*4)
	}
	for _, f := range sc.Formulas {
		if strings.TrimSpace(f) == "" || utf8.RuneCountInString(f) > maxFormula {
			return fmt.Errorf("scenario %s: every formula needs text of at most %d characters", sc.Key, maxFormula)
		}
	}
	if !MediaOK(sc.WaitImage) {
		return fmt.Errorf("scenario %s: waitImage must be an https URL or a media file name", sc.Key)
	}
	for _, src := range []string{sc.Art.Left, sc.Art.Middle, sc.Art.Right, sc.Art.Flyer} {
		if !MediaOK(src) {
			return fmt.Errorf("scenario %s: every art image must be an https URL or a media file name", sc.Key)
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
		if !MediaOK(o.Image) {
			return fmt.Errorf("scenario %s: outcome %s image must be an https URL or a media file name", sc.Key, o.Key)
		}
		if utf8.RuneCountInString(o.About) > maxAbout {
			return fmt.Errorf("scenario %s: outcome %s has an about over %d characters", sc.Key, o.Key, maxAbout)
		}
		for _, l := range append(append([]string{o.Label, o.Verdict, o.Comment}, o.Strengths...), o.Actions...) {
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
			if o.Score < 0 {
				return fmt.Errorf("scenario %s: question %d option %d has a negative score", sc.Key, i+1, j+1)
			}
		}
	}
	if err := sc.checkCategories(); err != nil {
		return err
	}
	return sc.checkLevels(outcomes)
}

// Categories are the questions' categories in the order they first appear,
// or nil when the questions have none.
func (sc Scenario) Categories() []string {
	var out []string
	seen := map[string]bool{}
	for _, q := range sc.Questions {
		if q.Category != "" && !seen[q.Category] {
			seen[q.Category] = true
			out = append(out, q.Category)
		}
	}
	return out
}

func (sc Scenario) checkCategories() error {
	cats := sc.Categories()
	if cats == nil {
		return nil
	}
	for i, q := range sc.Questions {
		if q.Category == "" {
			return fmt.Errorf("scenario %s: question %d has no category, and the others do", sc.Key, i+1)
		}
	}
	// A drawn scenario asks every question it holds, so only a pool is
	// checked against its categories.
	if sc.Ask != 0 && sc.Ask != len(cats) {
		return fmt.Errorf("scenario %s: asks %d questions but has %d categories, one question each", sc.Key, sc.Ask, len(cats))
	}
	return nil
}

func (sc Scenario) checkLevels(outcomes map[string]bool) error {
	for i, l := range sc.Levels {
		if i > 0 && l.Max <= sc.Levels[i-1].Max {
			return fmt.Errorf("scenario %s: level %d needs a higher max than the one before it", sc.Key, i+1)
		}
		if len(l.Outcomes) == 0 {
			return fmt.Errorf("scenario %s: level %d needs at least one outcome", sc.Key, i+1)
		}
		for _, k := range l.Outcomes {
			if !outcomes[k] {
				return fmt.Errorf("scenario %s: level %d names %q, which is not an outcome", sc.Key, i+1, k)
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
	if cats := sc.Categories(); cats != nil {
		for i, q := range drawn {
			if q.Category != cats[i] {
				return Scenario{}, fmt.Errorf("scenario %s asks one question per category, in order", sc.Key)
			}
		}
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
	if len(sc.Levels) > 0 {
		return sc.Candidates(answers)[0]
	}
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

// Candidates are the outcomes the answers can land on: the level their total
// score falls in, or the points' pick alone when there are no levels. A total
// past the last level's max lands on the last level. The answers must have
// passed Answered.
func (sc Scenario) Candidates(answers []int) []Outcome {
	if len(sc.Levels) == 0 {
		return []Outcome{sc.Pick(answers)}
	}
	total := sc.Total(answers)
	level := sc.Levels[len(sc.Levels)-1]
	for _, l := range sc.Levels {
		if total <= l.Max {
			level = l
			break
		}
	}
	out := make([]Outcome, 0, len(level.Outcomes))
	for _, k := range level.Outcomes {
		for _, o := range sc.Outcomes {
			if o.Key == k {
				out = append(out, o)
			}
		}
	}
	return out
}

// Total is the sum of the answered options' scores, the number Levels band.
// The answers must have passed Answered.
func (sc Scenario) Total(answers []int) int {
	total := 0
	for i, a := range answers {
		total += sc.Questions[i].Options[a].Score
	}
	return total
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
