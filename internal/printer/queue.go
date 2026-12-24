package printer

import (
	"errors"
	"fmt"
	"time"
)

// How long a job in the Windows queue is given. A printer waking up or a lid
// being closed clears a problem in seconds. A slow printer reports none, so it
// gets the time a long receipt takes.
const (
	lookEvery    = 200 * time.Millisecond
	troubleFor   = 12 * time.Second
	startWithin  = 20 * time.Second
	finishWithin = time.Minute
)

// jobState is one look at a job in the Windows print queue.
type jobState struct {
	Started bool   // the printer has begun taking it
	Done    bool   // it has left the queue, or is kept there as printed
	Problem string // why it is not moving, when Windows knows
	Hint    string // what the printer was already complaining of before the job
}

// printerSays adds what the printer reports to a job that gives no reason of its
// own. Some drivers report a problem all the time and print anyway, so one that
// was there before the job only explains a job that fails for another reason.
func (st jobState) printerSays(problem, before string) jobState {
	switch {
	case st.Done || st.Problem != "":
	case problem == before:
		st.Hint = problem
	default:
		st.Problem = problem
	}
	return st
}

// Windows' JOB_STATUS flags, the most useful to an operator first.
var jobProblems = []struct {
	flag uint32
	say  string
}{
	{0x40, "Out of paper"},
	{0x20, "Printer offline"},
	{0x400, "Printer needs attention"},
	{0x200, "Printer driver cannot print the receipt"},
	{0x4 | 0x100, "Receipt cancelled in the print queue"},
	{0x1, "Receipt paused in the print queue"},
	{0x2, "Printer error"},
}

func readJob(flags uint32) jobState {
	st := jobState{Started: flags&0x10 != 0, Done: flags&(0x80|0x1000) != 0}
	if st.Done {
		return st
	}
	for _, p := range jobProblems {
		if flags&p.flag != 0 {
			st.Problem = p.say
			break
		}
	}
	return st
}

// follow watches a job until it has printed. Windows accepts a job for a printer
// that is switched off and prints it whenever the printer returns, which is a
// stranger's receipt by then. So a job that is not printing is cancelled and
// reported. started says whether the printer had taken part of it.
func follow(look func() (jobState, error), cancel func() error) (started bool, err error) {
	sent := time.Now()
	var trouble time.Time // when the present problem was first seen
	for {
		st, err := look()
		if err != nil {
			return started, giveUp(cancel, fmt.Errorf("follow the receipt in the print queue: %w", err))
		}
		started = started || st.Started
		if st.Done {
			return started, nil
		}

		now := time.Now()
		if st.Problem == "" {
			trouble = time.Time{}
		} else if trouble.IsZero() {
			trouble = now
		}
		switch {
		case !trouble.IsZero() && now.Sub(trouble) >= troubleFor:
			return started, giveUp(cancel, errors.New(st.Problem))
		case !started && trouble.IsZero() && now.Sub(sent) >= startWithin:
			return started, giveUp(cancel, errors.New(withHint("Printer did not take the receipt", st.Hint)))
		case now.Sub(sent) >= finishWithin:
			return started, giveUp(cancel, errors.New(withHint("Printer did not finish the receipt", st.Hint)))
		}
		time.Sleep(lookEvery)
	}
}

func withHint(why, hint string) string {
	if hint == "" {
		return why
	}
	return why + ": " + hint
}

func giveUp(cancel func() error, why error) error {
	if err := cancel(); err != nil {
		return fmt.Errorf("%w (and it is still in the print queue: %w)", why, err)
	}
	return why
}
