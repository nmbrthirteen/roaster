package printer

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// queued plays a print queue: what the job says at each moment after it is sent.
func queued(at func(time.Duration) jobState) (look func() (jobState, error), cancelled *int, cancel func() error) {
	start, n := time.Now(), 0
	return func() (jobState, error) { return at(time.Since(start)), nil }, &n, func() error { n++; return nil }
}

func TestAJobInTheWindowsQueue(t *testing.T) {
	const s = time.Second
	for _, c := range []struct {
		name string
		at   func(time.Duration) jobState
		want string // in the error; empty when it printed
		took time.Duration
	}{
		{"prints", func(d time.Duration) jobState { return jobState{Started: true, Done: d > 3*s} }, "", 4 * s},
		{"slow printer still going", func(d time.Duration) jobState { return jobState{Started: true, Done: d > 40*s} }, "", 41 * s},
		{"printer wakes up", func(d time.Duration) jobState {
			if d < 8*s {
				return jobState{Problem: "Printer offline"}
			}
			return jobState{Started: true, Done: d > 11*s}
		}, "", 12 * s},
		{"printer switched off", func(time.Duration) jobState { return jobState{Problem: "Printer offline"} }, "Printer offline", 13 * s},
		{"paper runs out half way", func(d time.Duration) jobState {
			st := jobState{Started: true}
			if d > 2*s {
				st.Problem = "Out of paper"
			}
			return st
		}, "Out of paper", 15 * s},
		{"slow receipt on a printer that always complains", func(d time.Duration) jobState {
			return jobState{Started: true, Done: d > 30*s}.printerSays("Printer offline", "Printer offline")
		}, "", 31 * s},
		{"always complains and never takes it", func(time.Duration) jobState {
			return jobState{}.printerSays("Printer offline", "Printer offline")
		}, "Printer offline", 21 * s},
		{"starts complaining during the receipt", func(time.Duration) jobState {
			return jobState{Started: true}.printerSays("Out of paper", "")
		}, "Out of paper", 13 * s},
		{"never picked up, no reason given", func(time.Duration) jobState { return jobState{} }, "did not take", 21 * s},
		{"stops without a word", func(time.Duration) jobState { return jobState{Started: true} }, "did not finish", 61 * s},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				look, cancelled, cancel := queued(c.at)
				_, err := follow(look, cancel)
				if took := time.Since(start); took > c.took {
					t.Errorf("answered after %s, want within %s", took, c.took)
				}
				if c.want == "" {
					if err != nil || *cancelled != 0 {
						t.Errorf("err = %v, cancelled %d times", err, *cancelled)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("err = %v, want %q", err, c.want)
				}
				if *cancelled != 1 {
					t.Errorf("cancelled %d times; a job left behind prints for the next visitor", *cancelled)
				}
			})
		})
	}
}

func TestABrokenOffJobIsReportedAsStarted(t *testing.T) {
	for _, started := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			look, _, cancel := queued(func(time.Duration) jobState {
				return jobState{Started: started, Problem: "Out of paper"}
			})
			if got, _ := follow(look, cancel); got != started {
				t.Errorf("started = %v, want %v", got, started)
			}
		})
	}
}

func TestAQueueThatCannotBeReadIsNotCalledPrinted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broken := errors.New("the spooler stopped")
		_, err := follow(func() (jobState, error) { return jobState{}, broken }, func() error { return broken })
		if !errors.Is(err, broken) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestWindowsJobStatus(t *testing.T) {
	for flags, want := range map[uint32]jobState{
		0x0:           {},
		0x8:           {},
		0x10:          {Started: true},
		0x10 | 0x40:   {Started: true, Problem: "Out of paper"},
		0x2 | 0x20:    {Problem: "Printer offline"},
		0x10 | 0x2:    {Started: true, Problem: "Printer error"},
		0x1:           {Problem: "Receipt paused in the print queue"},
		0x80:          {Done: true},
		0x1000 | 0x10: {Started: true, Done: true},
		0x4:           {Problem: "Receipt cancelled in the print queue"},
	} {
		if got := readJob(flags); got != want {
			t.Errorf("readJob(%#x) = %+v, want %+v", flags, got, want)
		}
	}
}
