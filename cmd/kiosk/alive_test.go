package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAQuietPageIsReopenedThenTheWindowIs(t *testing.T) {
	start := time.Now()
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	var p pageWatch
	p.open(start)
	for _, step := range []struct {
		at    int
		heard time.Duration
		want  verdict
		why   string
	}{
		{30, neverHeard, pageFine, "still loading"},
		{40, 5 * time.Second, pageFine, "asking"},
		{120, 60 * time.Second, pageFine, "hidden pages ask once a minute"},
		{151, 91 * time.Second, pageReopen, "gone quiet"},
		{160, 100 * time.Second, pageFine, "given time to load"},
		{200, 5 * time.Second, pageFine, "came back"},
		{300, 105 * time.Second, pageReopen, "quiet again, so a first strike again"},
		{391, 196 * time.Second, windowOver, "reopening did not help"},
	} {
		if got := p.check(at(step.at), step.heard); got != step.want {
			t.Errorf("at %ds, %s: got %v, want %v", step.at, step.why, got, step.want)
		}
	}
}

func TestPageAge(t *testing.T) {
	for body, want := range map[string]struct {
		age   time.Duration
		known bool
	}{
		`{"ok":true,"pageSeconds":12}`: {12 * time.Second, true},
		`{"ok":true,"pageSeconds":-1}`: {neverHeard, true},
		`{"ok":true}`:                  {0, false}, // a server from before this
		`<html>`:                       {0, false},
	} {
		web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		age, known := pageAge(web.URL, time.Second)
		web.Close()
		if age != want.age || known != want.known {
			t.Errorf("%s: %v %v, want %v %v", body, age, known, want.age, want.known)
		}
	}
}

func TestAnAdoptedServerIsLeftAloneWhileItAnswers(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer web.Close()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { adopt("/no/such/server", web.URL, stop, time.Millisecond); close(done) }()
	select {
	case <-done:
		t.Fatal("gave up on a server that answers")
	case <-time.After(100 * time.Millisecond):
	}
	close(stop)
	<-done
}
