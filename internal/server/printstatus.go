package server

import (
	"cmp"
	"log"
	"sync/atomic"
	"time"

	"github.com/upgaming/roaster/internal/printer"
)

// A receipt takes a second or two to leave the queue. One still there after
// this has stuck behind a printer that is not taking it.
const stuckAfter = 20 * time.Second

// printerProblem is the one line the menu shows when the printer needs a hand,
// and an empty one when it does not.
func (s *Server) printerProblem(now time.Time) string {
	prn, spec := s.st.printer()
	if spec == "" {
		return "No printer selected"
	}
	if prn == nil {
		return "Printer not available"
	}

	if problem := s.hardwareProblem(prn, now); problem != "" {
		return problem
	}

	if s.st.lastPrintFailed() {
		return "Last receipt did not print"
	}
	return ""
}

// hardwareProblem asks the printer itself. It leaves a printer busy with a
// receipt alone: a network printer takes one connection at a time.
func (s *Server) hardwareProblem(prn printer.Printer, now time.Time) string {
	c, ok := prn.(printer.Checker)
	if !ok {
		return ""
	}
	select {
	case s.printing <- struct{}{}:
		defer func() { <-s.printing }()
	default:
		return ""
	}
	st, err := c.Check()
	// Asked every few seconds, so a printer that never answers is logged once.
	said := ""
	if err != nil {
		said = err.Error()
	}
	if was := s.trouble.failed.Swap(&said); said != "" && (was == nil || *was != said) {
		log.Printf("printer status: %s", said)
	}
	if st.Problem != "" {
		return st.Problem
	}
	if s.stuck(st.Waiting, now) {
		return "Receipt stuck in the print queue"
	}
	return ""
}

// printerTrouble remembers what the printer last said, so that /health answers
// at once. The page takes a slow answer there for a server that has gone away.
type printerTrouble struct {
	checked atomic.Int64 // Unix nanoseconds
	asking  atomic.Bool
	problem atomic.Pointer[string]
	failed  atomic.Pointer[string] // why the last check got no answer
}

const troubleFresh = 4 * time.Second

// knownTrouble is the printer's last known problem. It asks again in the
// background when that answer is getting old.
func (s *Server) knownTrouble() string {
	t := &s.trouble
	if time.Since(time.Unix(0, t.checked.Load())) > troubleFresh && t.asking.CompareAndSwap(false, true) {
		go func() {
			defer t.asking.Store(false)
			problem := ""
			if prn, _ := s.st.printer(); prn != nil {
				problem = s.hardwareProblem(prn, time.Now())
			}
			if was := t.problem.Swap(&problem); (was == nil && problem != "") || (was != nil && *was != problem) {
				log.Printf("printer: %s", cmp.Or(problem, "ready"))
			}
			t.checked.Store(time.Now().UnixNano())
		}()
	}
	if p := t.problem.Load(); p != nil {
		return *p
	}
	return ""
}

func (s *Server) stuck(waiting int, now time.Time) bool {
	if waiting == 0 {
		s.queued.Store(0)
		return false
	}
	s.queued.CompareAndSwap(0, now.UnixNano())
	return now.Sub(time.Unix(0, s.queued.Load())) >= stuckAfter
}
