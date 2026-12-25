package roast

import (
	"strings"
	"testing"
	"time"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/receipt"
)

func printed(r Roast) string {
	var s strings.Builder
	for _, ln := range r.Doc(event.Event{}, "001").Lines() {
		s.WriteString(ln.Text + ln.Alt + "\n")
	}
	return s.String()
}

func TestAnAccountWithNothingPublicStillGetsAFullReceipt(t *testing.T) {
	r := Sample("ghost")
	r.Exhibit = nil
	r.Heat = make([][7]int, 38)

	out := printed(r)

	for _, want := range []string{"technically flawless", "Days with none", "266 of 266", "A spotless calendar."} {
		if !strings.Contains(out, want) {
			t.Errorf("the receipt should say %q", want)
		}
	}
}

func TestTheWorstCommitIsQuotedWithWhereAndWhen(t *testing.T) {
	r := Sample("octocat")
	r.Exhibit = &Item{Ref: "a1b2c3d", Where: "api", Text: "asdf",
		At: time.Date(2026, time.September, 15, 3, 12, 0, 0, time.FixedZone("GST", 4*60*60))}

	out := printed(r)

	for _, want := range []string{"\nasdf\n", "a1b2c3d in api", "Tue 15 Sep 2026, 03:12"} {
		if !strings.Contains(out, want) {
			t.Errorf("the receipt should say %q", want)
		}
	}
}

func TestTheReceiptQRSaysItWasScannedFromPaper(t *testing.T) {
	r := Sample("octocat")
	ev := event.Event{}
	ev.Receipt.ShareBase = "https://example.test/k"
	doc := r.Doc(ev, "001")

	var data []string
	for _, b := range doc.Blocks {
		if qr, ok := b.(receipt.QR); ok {
			data = append(data, qr.Data)
		}
	}
	want := "https://example.test/k/" + r.Code + "?s=receipt"
	if len(data) != 1 || data[0] != want {
		t.Errorf("QR data = %q, want %q", data, want)
	}
	var text strings.Builder
	for _, ln := range doc.Lines() {
		text.WriteString(ln.Text + ln.Alt + "\n")
	}
	if !strings.Contains(text.String(), "example.test/k/"+r.Code) || strings.Contains(text.String(), "?s=") {
		t.Errorf("the printed address should stay clean")
	}
}

func TestAQuestionsReceiptPrintsUnderTheScenariosHeadings(t *testing.T) {
	ev := event.Event{Scenarios: []event.Scenario{{
		Key:    "role",
		Name:   "Your role",
		Result: event.Result{Title: "Role match", Verdict: "Our read", Actions: "Next step", Answers: "What you said"},
	}}}
	r := Roast{
		Code: "abc12", Pack: Questions, Handle: "Your role", Scenario: "role",
		Archetype: "Backend", Verdict: "You like the terminal.", Actions: []string{"See the roles."},
		Answers: []Finding{{Title: "How do you start?", Value: "Write code"}},
	}
	var out strings.Builder
	for _, ln := range r.Doc(ev, "001").Lines() {
		out.WriteString(ln.Text + ln.Alt + "\n")
	}
	for _, want := range []string{"Role match", "Our read", "You like the terminal.", "Next step", "See the roles.", "What you said", "How do you start?", "Write code", "Backend"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the receipt should say %q", want)
		}
	}
	for _, roastOnly := range []string{"Damage report", "Roast severity", "Candidate"} {
		if strings.Contains(out.String(), roastOnly) {
			t.Errorf("a questions receipt should not print %q", roastOnly)
		}
	}
}

// A scenario switched to the short receipt prints the result and the QR, and
// leaves the answers and every line past the first strength and action to the
// share page.
func TestAShortQuestionsReceiptLeavesTheAnswersToThePage(t *testing.T) {
	sc := event.Scenario{
		Key:    "role",
		Name:   "Your role",
		Result: event.Result{Title: "Role match", Strengths: "Good at", Actions: "Next step", Answers: "What you said"},
	}
	r := Roast{
		Code: "abc12", Number: 42, Pack: Questions, Handle: "Your role", Scenario: "role", At: time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC),
		Archetype: "Backend", Verdict: "You like the terminal.",
		Strengths: []string{"Reads logs.", "Writes tests."},
		Actions:   []string{"See the roles.", "Apply today."},
		Answers:   []Finding{{Title: "How do you start?", Value: "Write code"}},
	}
	lines := func(receipt string) (string, int) {
		s := sc
		s.Result.Receipt = receipt
		var out strings.Builder
		ls := r.Doc(event.Event{Scenarios: []event.Scenario{s}}, "001").Lines()
		for _, ln := range ls {
			out.WriteString(ln.Text + ln.Alt + "\n")
		}
		return out.String(), len(ls)
	}

	short, n := lines(event.ReceiptShort)
	for _, want := range []string{"Role match", "#042", "10 Dec 2026", "Backend", "You like the terminal.", "Good at", "Reads logs.", "Next step", "See the roles.", "abc12"} {
		if !strings.Contains(short, want) {
			t.Errorf("the short receipt should say %q", want)
		}
	}
	for _, gone := range []string{"What you said", "How do you start?", "Write code", "Writes tests.", "Apply today."} {
		if strings.Contains(short, gone) {
			t.Errorf("the short receipt should leave %q to the page", gone)
		}
	}

	full, m := lines("")
	if !strings.Contains(full, "How do you start?") || !strings.Contains(full, "Apply today.") {
		t.Errorf("a scenario with no receipt setting should still print in full:\n%s", full)
	}
	if n >= m {
		t.Errorf("the short receipt runs %d lines, the full one %d", n, m)
	}
}

// Only the short questions receipt cuts tight under its last line; a roast
// keeps the blank feed before the cut it has always had.
func TestOnlyTheShortQuestionsReceiptCutsTight(t *testing.T) {
	feedBeforeCut := func(d *receipt.Doc) int {
		ls := d.Lines()
		last := ls[len(ls)-1]
		if !last.Cut {
			t.Fatal("a receipt should end on its cut")
		}
		return last.Feed
	}
	sc := event.Scenario{Key: "role", Result: event.Result{Receipt: event.ReceiptShort}}
	short := Roast{Code: "abc12", Pack: Questions, Scenario: "role", Verdict: "v"}.Doc(event.Event{Scenarios: []event.Scenario{sc}}, "001")
	if n := feedBeforeCut(short); n != 0 {
		t.Errorf("the short receipt feeds %d lines before its cut, want none", n)
	}
	full := sc
	full.Result.Receipt = event.ReceiptFull
	long := Roast{Code: "abc12", Pack: Questions, Scenario: "role", Verdict: "v"}.Doc(event.Event{Scenarios: []event.Scenario{full}}, "001")
	if n := feedBeforeCut(long); n != 5 {
		t.Errorf("the full questions receipt feeds %d lines before its cut, want 5", n)
	}
	if n := feedBeforeCut(Roast{Code: "abc12", Pack: GitHub, Verdict: "v"}.Doc(event.Event{}, "001")); n != 5 {
		t.Errorf("a GitHub roast feeds %d lines before its cut, want 5", n)
	}
}

// A solid black strip stopped the paper on a stand's printer, and seconds of
// receipt printed on top of themselves.
func TestTheShortReceiptHasNoSolidBlackRows(t *testing.T) {
	sc := event.Scenario{Key: "role", Lang: "ka", Result: event.Result{Receipt: event.ReceiptShort, Title: "თეთრი ბილეთი", Verdict: "დიაგნოზი"}}
	img := Roast{Code: "abc12", Pack: Questions, Scenario: "role", Archetype: "ოფიციალურად შერეკილი", Verdict: "v"}.
		Doc(event.Event{Scenarios: []event.Scenario{sc}}, "001").Picture(nil)
	size := img.Bounds()
	for y := range size.Dy() {
		black := 0
		for x := range size.Dx() {
			if img.GrayAt(x, y).Y == 0 {
				black++
			}
		}
		if black > size.Dx()*3/4 {
			t.Fatalf("row %d is black across %d of %d dots", y, black, size.Dx())
		}
	}
}
