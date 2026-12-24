package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// The page asks the server for /health every 15 seconds, and a hidden one at
// least once a minute. Quiet for longer than this, it is frozen or blank.
const pageQuiet = 90 * time.Second

// neverHeard is a page age when the server has not heard from any page.
const neverHeard = time.Duration(1<<63 - 1)

type verdict int

const (
	pageFine   verdict = iota
	pageReopen         // point the view at the stand again
	windowOver         // that did not help: start the whole window again
)

// pageWatch decides what to do about a page that has gone quiet. Nothing on a
// locked stand can press reload, and the page cannot tell that it has frozen.
type pageWatch struct {
	opened  time.Time
	strikes int
}

func (p *pageWatch) open(now time.Time) { p.opened = now }

// check is given how long ago the server last heard from the page.
func (p *pageWatch) check(now time.Time, heard time.Duration) verdict {
	since := now.Sub(p.opened)
	if heard < since {
		p.strikes = 0
	}
	if min(heard, since) < pageQuiet {
		return pageFine
	}
	p.opened = now
	p.strikes++
	if p.strikes > 1 {
		return windowOver
	}
	return pageReopen
}

// pageAge asks the server when it last heard from the page. It is not known
// from a server too old to say.
func pageAge(health string, timeout time.Duration) (age time.Duration, known bool) {
	client := http.Client{Timeout: timeout}
	res, err := client.Get(health)
	if err != nil {
		return 0, false
	}
	defer res.Body.Close()
	var says struct {
		PageSeconds *int `json:"pageSeconds"`
	}
	if err := json.NewDecoder(res.Body).Decode(&says); err != nil || says.PageSeconds == nil {
		return 0, false
	}
	if *says.PageSeconds < 0 {
		return neverHeard, true
	}
	return time.Duration(*says.PageSeconds) * time.Second, true
}

// adopt takes over a server this app did not start, once it goes away. The
// window can crash and be opened again while its server lives on, and the next
// update stops that server for good if nobody is there to start it.
func adopt(server, health string, stop <-chan struct{}, every time.Duration) {
	for misses := 0; misses < 3; {
		select {
		case <-stop:
			return
		case <-time.After(every):
		}
		if alive(health, 2*time.Second) {
			misses = 0
		} else {
			misses++
		}
	}
	if askedToQuit() {
		return
	}
	log.Printf("the server that was running has gone")
	supervise(server, stop)
}
