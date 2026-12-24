package printer

import (
	"bytes"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePrinter is a network printer that answers status questions out of the
// middle of a job, the way ESC/POS printers do.
type fakePrinter struct {
	ln net.Listener

	mu  sync.Mutex
	got []byte

	mute    bool // takes jobs and never answers
	paper   func(received int) byte
	confirm bool // answers GS r once everything before it is printed
	dieAt   int  // closes the connection after this many bytes
}

func (f *fakePrinter) start(t *testing.T, addr string) *tcpPrinter {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	f.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			f.serve(conn)
		}
	}()
	return &tcpPrinter{addr: ln.Addr().String()}
}

func (f *fakePrinter) serve(conn net.Conn) {
	defer conn.Close()
	one := make([]byte, 1)
	var tail []byte
	received := 0
	for {
		if _, err := io.ReadFull(conn, one); err != nil {
			return
		}
		tail = append(tail, one[0])
		if len(tail) < 3 && (tail[0] == 0x10 || tail[0] == 0x1D) {
			continue
		}
		switch {
		case len(tail) == 3 && tail[0] == 0x10 && tail[1] == 0x04:
			if !f.mute {
				reply := byte(0x12)
				if tail[2] == 4 && f.paper != nil {
					reply = f.paper(received)
				}
				conn.Write([]byte{reply})
			}
		case len(tail) == 3 && tail[0] == 0x1D && tail[1] == 'r':
			if f.confirm {
				conn.Write([]byte{0x00})
			}
		default:
			f.mu.Lock()
			f.got = append(f.got, tail...)
			f.mu.Unlock()
			received += len(tail)
			if f.dieAt > 0 && received >= f.dieAt {
				return
			}
		}
		tail = tail[:0]
	}
}

func (f *fakePrinter) received() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return bytes.Clone(f.got)
}

func quick(t *testing.T) {
	t.Helper()
	answer, finish, pause := answerWithin, confirmWithin, dialPause
	answerWithin, confirmWithin, dialPause = 100*time.Millisecond, 300*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { answerWithin, confirmWithin, dialPause = answer, finish, pause })
}

func TestAPrinterOutOfPaperIsNeverSentTheReceipt(t *testing.T) {
	quick(t)
	f := &fakePrinter{paper: func(int) byte { return 0x72 }}
	err := f.start(t, "127.0.0.1:0").Print([]byte("receipt"))
	if err == nil || !strings.Contains(err.Error(), "Out of paper") {
		t.Fatalf("err = %v, want out of paper", err)
	}
	if got := f.received(); len(got) != 0 {
		t.Errorf("printer was sent %q, which would come out for the next visitor", got)
	}
}

func TestPaperRunningOutDuringAReceiptIsAFailure(t *testing.T) {
	quick(t)
	f := &fakePrinter{paper: func(n int) byte {
		if n > 0 {
			return 0x72
		}
		return 0x12
	}}
	err := f.start(t, "127.0.0.1:0").Print([]byte("receipt"))
	if err == nil || !strings.Contains(err.Error(), "Out of paper") {
		t.Fatalf("err = %v, want out of paper", err)
	}
}

func TestAReceiptArrivesWholeAndOnce(t *testing.T) {
	quick(t)
	job := bytes.Repeat([]byte("abcdefg "), 20000)
	for name, f := range map[string]*fakePrinter{
		"confirms the job":        {confirm: true},
		"answers but no confirm":  {},
		"never says a thing back": {mute: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := f.start(t, "127.0.0.1:0")
			for range 2 {
				if err := p.Print(job); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Add(2 * time.Second)
			for len(f.received()) < 2*len(job) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if got := f.received(); !bytes.Equal(got, append(bytes.Clone(job), job...)) {
				t.Errorf("printer got %d bytes, want the %d sent", len(got), 2*len(job))
			}
		})
	}
}

func TestAPrinterComingBackIsWaitedFor(t *testing.T) {
	quick(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	f := &fakePrinter{confirm: true}
	done := make(chan error, 1)
	go func() { done <- (&tcpPrinter{addr: addr}).Print([]byte("receipt")) }()
	time.Sleep(30 * time.Millisecond)
	f.start(t, addr)
	if err := <-done; err != nil {
		t.Fatalf("a printer back within a moment should print: %v", err)
	}
	if got := f.received(); string(got) != "receipt" {
		t.Errorf("printer got %q", got)
	}
}

// The printer still expects the rest of a picture when a job breaks off, and
// would print the next receipt's first commands as black specks.
func TestTheReceiptAfterABrokenOneStartsClean(t *testing.T) {
	quick(t)
	dies := &fakePrinter{dieAt: 5000}
	p := dies.start(t, "127.0.0.1:0")
	if err := p.Print(bytes.Repeat([]byte("x"), 8<<20)); err == nil {
		t.Fatal("a connection cut during the job should fail")
	}
	dies.ln.Close()

	back := &fakePrinter{confirm: true}
	back.start(t, p.addr)
	want := string(clearing)
	for _, job := range []string{"next", "last"} {
		if err := p.Print([]byte(job)); err != nil {
			t.Fatal(err)
		}
		want += job
		if got := string(back.received()); got != want {
			t.Errorf("printer got %d bytes, want %d", len(got), len(want))
		}
	}
}
