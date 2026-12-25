// Package roast holds the result of one audit and turns it into a printable
// document.
package roast

import (
	"time"

	"github.com/upgaming/roaster/internal/receipt"
)

type Metric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tag   string `json:"tag,omitempty"` // e.g. "critical", "doomed"

	// Percent draws a gauge under the value.
	Percent *int `json:"percent,omitempty"`
}

// Finding is one more thing the account gives away. The share page has room
// for these; the receipt does not.
type Finding struct {
	Title string `json:"title"`
	Value string `json:"value"`
	Line  string `json:"line"`
}

// Item is one thing a person published: a commit, a post, an answer.
type Item struct {
	Ref   string    `json:"ref,omitempty"` // a commit hash, a post id
	Where string    `json:"where"`         // the repository, community or tag
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// Section is one step of the audit screen's reading: a command, and what it
// printed.
type Section struct {
	Cmd   string   `json:"cmd"`
	Lines []string `json:"lines"`

	// Marks are the phrases in Lines a visual reading singles out: the
	// buzzwords in an About, the skills no job backs up.
	Marks []string `json:"marks,omitempty"`
}

type Roast struct {
	Code     string    `json:"code"`           // short share code, resolved against the event
	Pack     string    `json:"pack,omitempty"` // the platform read; empty is GitHub
	Handle   string    `json:"handle"`
	At       time.Time `json:"at"`
	Score    string    `json:"score"`    // the one number people photograph
	ScoreTag string    `json:"scoreTag"` // severity word under it

	Archetype string   `json:"archetype,omitempty"`
	Metrics   []Metric `json:"metrics"`
	Verdict   string   `json:"verdict"`

	// Actions are the to-do list a performance review ends on, each one
	// earned by a number above it.
	Actions []string `json:"actions"`

	// Strengths come first in any review worth the name: real credit, with
	// the sting left in.
	Strengths []string `json:"strengths,omitempty"`

	// Findings, Habits and Story are for the share page: more of the roast,
	// and the terminal reading the stand played.
	Findings []Finding `json:"findings,omitempty"`
	Habits   []Finding `json:"habits,omitempty"`
	Story    []Section `json:"story,omitempty"`

	// Exhibit is the worst item, quoted on the receipt. Nil is an account with
	// nothing public.
	Exhibit *Item `json:"exhibit,omitempty"`

	// Heat is the activity calendar, a week to an entry, Sunday first. -1 is
	// a day still to come. Nil prints no calendar at all, which is different
	// from an empty one.
	Heat [][7]int `json:"heat,omitempty"`

	// Photo is the visitor's portrait, there only while their receipt is being
	// printed. It is never encoded, so it cannot reach the roast service.
	Photo *receipt.Raster `json:"-"`

	Hiring string `json:"hiring"` // stub line, filled from open vacancies

	// Number is this result's place in the stand's own count. The stand sets
	// it, so it is missing on the roast service and the share page.
	Number int `json:"number,omitempty"`

	// Scenario is the key of the questions a questions-pack roast answered,
	// and Answers each question with the option picked.
	Scenario string    `json:"scenario,omitempty"`
	Answers  []Finding `json:"answers,omitempty"`

	// Outcome is the key of the outcome a questions roast landed on, Comment
	// that outcome's comment line, and Image its picture when it is an https
	// URL the share page can show.
	Outcome string `json:"outcome,omitempty"`
	Comment string `json:"comment,omitempty"`
	Image   string `json:"image,omitempty"`

	// How a questions result was reached: the answers' total score on a
	// scenario with levels, who chose the outcome (PickedJev, PickedFallback
	// or PickedPoints), and Jev's confidence when it chose.
	LevelScore *int     `json:"levelScore,omitempty"`
	PickedBy   string   `json:"pickedBy,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
}

const (
	PickedJev      = "jev"      // the picker model chose the outcome
	PickedFallback = "fallback" // the picker failed or was slow, so the points chose
	PickedPoints   = "points"   // no picker was asked
)
