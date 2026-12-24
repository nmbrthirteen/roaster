package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/upgaming/roaster/internal/printer"
	"github.com/upgaming/roaster/internal/receipt"
)

type slowPrinter struct {
	busy, most, jobs, checks atomic.Int32
	take                     time.Duration
	err                      error
	problem                  atomic.Pointer[string]
}

func (p *slowPrinter) Name() string { return "slow" }

func (p *slowPrinter) Print([]byte) error {
	if n := p.busy.Add(1); n > p.most.Load() {
		p.most.Store(n)
	}
	defer p.busy.Add(-1)
	time.Sleep(p.take)
	p.jobs.Add(1)
	return p.err
}

func (p *slowPrinter) Check() (printer.Status, error) {
	p.checks.Add(1)
	if s := p.problem.Load(); s != nil {
		return printer.Status{Problem: *s}, nil
	}
	return printer.Status{}, nil
}

func (s *Server) use(p printer.Printer) {
	s.st.mu.Lock()
	s.st.prn, s.st.cfg.Printer = p, "win:Receipt"
	s.st.mu.Unlock()
}

func TestReceiptsGoToThePrinterOneAtATime(t *testing.T) {
	s, p := testStation(t), &slowPrinter{take: 50 * time.Millisecond}
	s.use(p)
	done := make(chan int, 3)
	for range 3 {
		go func() {
			w := httptest.NewRecorder()
			s.send(w, &receipt.Doc{}, "receipt")
			done <- w.Code
		}()
	}
	for range 3 {
		if code := <-done; code != http.StatusOK {
			t.Errorf("status %d", code)
		}
	}
	if p.most.Load() != 1 || p.jobs.Load() != 3 {
		t.Errorf("%d at once, %d printed; want 1 at once and all 3", p.most.Load(), p.jobs.Load())
	}
}

func TestAWedgedPrinterTellsTheNextVisitorItIsBusy(t *testing.T) {
	was := waitForPrinter
	waitForPrinter = 20 * time.Millisecond
	defer func() { waitForPrinter = was }()

	s, p := testStation(t), &slowPrinter{take: 300 * time.Millisecond}
	s.use(p)
	first := make(chan bool)
	go func() { first <- s.send(httptest.NewRecorder(), &receipt.Doc{}, "receipt") }()
	time.Sleep(50 * time.Millisecond)

	w := httptest.NewRecorder()
	if s.send(w, &receipt.Doc{}, "receipt") || w.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want busy", w.Code)
	}
	if s.printerProblem(time.Now()); p.checks.Load() != 0 {
		t.Errorf("the status check cut in on a receipt that was printing")
	}
	if !<-first {
		t.Errorf("the first receipt should still print")
	}
}

func TestAFailedReceiptPrintsOnTheNextTry(t *testing.T) {
	s, p := testStation(t), &slowPrinter{err: errors.New("Out of paper")}
	s.use(p)
	w := httptest.NewRecorder()
	if s.send(w, &receipt.Doc{}, "receipt") || !strings.Contains(w.Body.String(), "Out of paper") {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
	p.err = nil
	if !s.send(httptest.NewRecorder(), &receipt.Doc{}, "receipt") {
		t.Errorf("the retry should print")
	}
}

func TestHealthSaysWhenThePrinterNeedsAHand(t *testing.T) {
	s, p := testStation(t), &slowPrinter{}
	s.use(p)
	out := "Out of paper"
	p.problem.Store(&out)
	wait := func(want string) {
		t.Helper()
		var body string
		for range 100 {
			body = get(t, s.Handler(), "/health").Body.String()
			if strings.Contains(body, want) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Errorf("health = %s, want %s", body, want)
	}
	wait(`"printerProblem":"Out of paper"`)

	p.problem.Store(nil)
	s.trouble.checked.Store(0) // the next question asks the printer again
	wait(`"printerProblem":""`)
}
