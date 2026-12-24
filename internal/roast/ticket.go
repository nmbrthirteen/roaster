package roast

import (
	"fmt"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/receipt"
)

var (
	center = receipt.Style{Align: receipt.AlignCenter}
	bold   = receipt.Style{Align: receipt.AlignCenter, Bold: true}
	gap    = receipt.Feed{Lines: 1}
	brk    = receipt.Feed{Lines: 2}
)

// Doc lays out the printed audit.
func (r Roast) Doc(ev event.Event, terminal string) *receipt.Doc {
	if r.Pack == Questions {
		return r.answered(ev, terminal)
	}
	heavy := receipt.Rule{Char: ev.HeavyRuleChar()}
	d := masthead(ev, ev.Receipt.Title, terminal)
	d.Add(
		heavy,
		receipt.KV{Label: "Candidate", Value: PackFor(r.Pack).At + r.Handle},
		receipt.KV{Label: "Audited", Value: r.At.Format("2 Jan 2006, 15:04")},
		heavy,
	)

	if r.Score != "" {
		d.Add(brk, receipt.Hero{Caption: "Roast severity: " + r.ScoreTag, Value: r.Score})
	}
	if r.Archetype != "" {
		d.Add(gap, receipt.Text{Value: r.Archetype, Style: bold})
	}

	d.Add(
		brk,
		receipt.Section{Label: "Damage report"},
		receipt.Text{Value: "Read straight off your account. Sorry."},
		gap,
	)
	for _, m := range r.Metrics {
		if m.Percent != nil {
			d.Add(receipt.Bar{Label: m.Label, Value: m.Value, Percent: *m.Percent, Tag: m.Tag})
			continue
		}
		v := m.Value
		if m.Tag != "" {
			v = fmt.Sprintf("%s [%s]", m.Value, m.Tag)
		}
		d.Add(receipt.KV{Label: m.Label, Value: v})
	}

	pack := PackFor(r.Pack)
	r.heat(d, pack)
	r.exhibit(d, pack)

	d.Add(
		brk,
		receipt.Section{Label: "The verdict"},
		gap,
		receipt.Para{Value: "“" + r.Verdict + "”"},

		brk,
	)
	if len(r.Strengths) > 0 {
		d.Add(receipt.Section{Label: "Strengths"}, gap)
		for _, s := range r.Strengths {
			d.Add(receipt.Para{Value: s, Mark: "+ "})
		}
		d.Add(brk)
	}
	d.Add(
		receipt.Section{Label: "Action items"},
		receipt.Text{Value: "Agreed in this review. Due by the next one."},
		gap,
	)
	for _, a := range r.Actions {
		d.Add(receipt.Para{Value: a, Mark: "[ ] "})
	}
	r.stub(d, ev)
	return d
}

// answered lays out a questions-pack result, under the scenario's own
// headings, so a result that is not a roast never prints like one.
func (r Roast) answered(ev event.Event, terminal string) *receipt.Doc {
	sc, _ := ev.Scenario(r.Scenario)
	sc.Normalise()
	title := sc.Result.Title
	if title == "" {
		title = ev.Receipt.Title
	}
	if sc.Result.Receipt == event.ReceiptShort {
		return r.brief(ev, sc, title, terminal)
	}
	heavy := receipt.Rule{Char: ev.HeavyRuleChar()}
	d := masthead(ev, title, terminal)
	d.Add(
		heavy,
		receipt.KV{Label: sc.Name, Value: r.At.Format("2 Jan 2006, 15:04")},
		heavy,
	)
	if r.Photo != nil {
		d.Add(gap)
		r.portrait(d, sc)
	}
	if r.Archetype != "" {
		d.Add(brk, receipt.Text{Value: r.Archetype, Style: receipt.Style{Align: receipt.AlignCenter, Bold: true, Tall: true}})
	}
	d.Add(
		brk,
		receipt.Section{Label: sc.Result.Verdict},
		gap,
		receipt.Para{Value: "“" + r.Verdict + "”"},
	)
	if len(r.Strengths) > 0 {
		d.Add(brk, receipt.Section{Label: sc.Result.Strengths}, gap)
		for _, s := range r.Strengths {
			d.Add(receipt.Para{Value: s, Mark: "+ "})
		}
	}
	if len(r.Actions) > 0 {
		d.Add(brk, receipt.Section{Label: sc.Result.Actions}, gap)
		for _, a := range r.Actions {
			d.Add(receipt.Para{Value: a, Mark: "[ ] "})
		}
	}
	if len(r.Answers) > 0 {
		d.Add(brk, receipt.Section{Label: sc.Result.Answers})
		for _, a := range r.Answers {
			d.Add(gap, receipt.Para{Value: a.Title}, receipt.Para{Value: a.Value, Mark: "> "})
		}
	}
	r.stub(d, ev)
	return d
}

// brief is the short questions receipt: the result under the verdict heading,
// the first line of each section between light rules, then the stub. The share page keeps the
// answers, so the receipt leaves them out.
func (r Roast) brief(ev event.Event, sc event.Scenario, title, terminal string) *receipt.Doc {
	d := &receipt.Doc{}
	head := receipt.Style{Align: receipt.AlignCenter, Bold: true, Double: true}
	if len([]rune(title)) > receipt.Width()/2 {
		head = receipt.Style{Align: receipt.AlignCenter, Bold: true, Tall: true}
	}
	// Paper is already white, so a white title needs a black bar around it.
	head.Invert = true
	heavy := receipt.Rule{Char: ev.HeavyRuleChar()}
	light := receipt.Rule{Char: ev.RuleChar()}
	d.Add(
		gap,
		receipt.Image{Name: ev.Receipt.Logo},
		gap,
		receipt.Text{Value: title, Style: head, Bleed: true},
		gap,
		receipt.Text{Value: fmt.Sprintf("#%s | %s", terminal, r.At.Format("2 Jan 2006, 15:04")), Style: center},
		heavy,
		gap,
	)
	r.portrait(d, sc)
	d.Add(receipt.Text{Value: sc.Result.Verdict, Style: bold})
	if r.Archetype != "" {
		d.Add(receipt.Text{Value: r.Archetype, Style: receipt.Style{Align: receipt.AlignCenter, Bold: true, Double: true}})
	}
	d.Add(gap, receipt.Para{Value: r.Verdict})
	// One line a section; the share page keeps the rest.
	section := func(heading string, lines []string) {
		if len(lines) == 0 || lines[0] == "" {
			return
		}
		d.Add(gap, light, receipt.Text{Value: heading, Style: receipt.Style{Bold: true}}, light, receipt.Para{Value: lines[0]})
	}
	section(sc.Result.Strengths, r.Strengths)
	section(sc.Result.Actions, r.Actions)
	section(sc.Result.Comment, []string{r.Comment})
	d.Add(gap, heavy)
	r.compactStub(d, ev)
	return d
}

// portrait is the visitor's photo with the scenario's stamp on it.
func (r Roast) portrait(d *receipt.Doc, sc event.Scenario) {
	if r.Photo == nil {
		return
	}
	stamp := "CONFIRMED"
	if sc.Lang == "ka" {
		stamp = "დადასტურებულია"
	}
	d.Add(receipt.Photo{Raster: *r.Photo, Stamp: stamp, Print: receipt.HowPhotosPrint()})
}

// masthead is the logo, the title and the stand, the same on every receipt.
func masthead(ev event.Event, title, terminal string) *receipt.Doc {
	// Double size keeps the letterforms in proportion. A masthead that
	// outruns the 21 double-width columns falls back to single width rather
	// than wrapping across two lines.
	head := receipt.Style{Align: receipt.AlignCenter, Bold: true, Double: true}
	if len([]rune(title)) > receipt.Width()/2 {
		head = receipt.Style{Align: receipt.AlignCenter, Bold: true, Tall: true}
	}
	d := &receipt.Doc{}
	d.Add(
		gap,
		receipt.Image{Name: ev.Receipt.Logo},
		brk,
		receipt.Text{Value: title, Style: head, Bleed: true},
		gap,
		receipt.Text{Value: fmt.Sprintf("Terminal #%s  |  %s", terminal, ev.Name), Style: center},
		brk,
	)
	return d
}

// stub is the QR to the share page and the tear-off hiring line.
func (r Roast) stub(d *receipt.Doc, ev event.Event) {
	share := ev.ShareURL(r.Code)
	d.Add(
		brk,
		// The mark tells the share page it was opened by scanning the receipt.
		receipt.QR{Data: share + "?s=receipt", Size: 5},
		gap,
		receipt.Text{Value: ev.Receipt.CTA, Style: center},
		receipt.Text{Value: trimScheme(share), Style: center},
		brk,
		receipt.Tear{},
		gap,
	)
	if ev.Receipt.Stub != "" {
		d.Add(receipt.Text{Value: ev.Receipt.Stub, Style: bold})
	}
	// The count belongs to the event, not the person. Everyone standing at the
	// same stand is looking at the same open roles.
	hiring := r.Hiring
	if hiring == "" {
		hiring = ev.Receipt.Hiring
	}
	if hiring != "" {
		d.Add(receipt.Text{Value: hiring, Style: center})
	}
	d.Add(receipt.Cut{})
}

// compactStub is the stub for the short receipt: the hiring lines, then the
// QR and the share link last, at the foot of the paper, with single feeds
// between them and a smaller code a phone still reads. The event can point
// the QR elsewhere; the link under it stays the share page.
func (r Roast) compactStub(d *receipt.Doc, ev event.Event) {
	share := ev.ShareURL(r.Code)
	// The mark tells the share page it was opened by scanning the receipt.
	code := share + "?s=receipt"
	if ev.Receipt.QR != "" {
		code = ev.Receipt.QR
	}
	d.Add(gap)
	if ev.Receipt.Stub != "" {
		d.Add(receipt.Text{Value: ev.Receipt.Stub, Style: bold})
	}
	hiring := r.Hiring
	if hiring == "" {
		hiring = ev.Receipt.Hiring
	}
	if hiring != "" {
		d.Add(receipt.Text{Value: hiring, Style: center})
	}
	d.Add(
		gap,
		receipt.QR{Data: code, Size: 4},
		receipt.Text{Value: ev.Receipt.CTA, Style: center},
		receipt.Text{Value: trimScheme(share), Style: center},
		receipt.Cut{Tight: true},
	)
}

// An empty calendar still prints its grid. The page of blank days is the joke.
func (r Roast) heat(d *receipt.Doc, pack Pack) {
	if r.Heat == nil {
		return
	}
	total, idle, days := 0, 0, 0
	for _, w := range r.Heat {
		for _, n := range w {
			if n < 0 {
				continue
			}
			days++
			total += n
			if n == 0 {
				idle++
			}
		}
	}
	d.Add(
		receipt.Feed{Lines: 2},
		receipt.Section{Label: pack.Calendar},
		receipt.Text{Value: fmt.Sprintf("%d weeks, a column each.", len(r.Heat))},
		receipt.Feed{Lines: 1},
		receipt.Heatmap{Weeks: r.Heat, Ending: r.At},
		receipt.Feed{Lines: 1},
		receipt.KV{Label: "Contributions", Value: fmt.Sprint(total)},
		receipt.KV{Label: "Days with none", Value: fmt.Sprintf("%d of %d", idle, days)},
	)
	if total == 0 {
		d.Add(receipt.Feed{Lines: 1}, receipt.Text{Value: pack.Spotless})
	}
}

// exhibit prints where and when, so anyone holding the receipt can check it.
func (r Roast) exhibit(d *receipt.Doc, pack Pack) {
	d.Add(receipt.Feed{Lines: 2}, receipt.Section{Label: pack.Worst})
	w := r.Exhibit
	if w == nil {
		d.Add(
			receipt.Text{Value: pack.NoExhibit[0]},
			receipt.Feed{Lines: 1},
			receipt.Text{Value: pack.NoExhibit[1]},
		)
		return
	}
	msg := w.Text
	if msg == "" {
		msg = "(an empty message)"
	}
	when := ""
	if !w.At.IsZero() {
		when = w.At.Format(pack.When)
	}
	d.Add(
		receipt.Text{Value: pack.Exhibit},
		receipt.Feed{Lines: 1},
		receipt.Commit{Ref: w.Ref, Where: w.Where, When: when, Message: msg},
	)
}

func trimScheme(u string) string {
	for _, p := range []string{"https://", "http://"} {
		if len(u) > len(p) && u[:len(p)] == p {
			return u[len(p):]
		}
	}
	return u
}
