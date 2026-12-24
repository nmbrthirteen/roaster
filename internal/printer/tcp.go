package printer

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync/atomic"
	"time"
)

// Set shorter by tests.
var (
	dialPause     = 700 * time.Millisecond
	answerWithin  = time.Second
	confirmWithin = 15 * time.Second
)

const (
	dialTries   = 4
	dialWithin  = 2 * time.Second
	stallAfter  = 10 * time.Second
	writeWithin = 40 * time.Second
	piece       = 4096
)

// tcpPrinter opens a fresh connection per job, so a printer unplugged between
// receipts recovers on the next one instead of wedging the queue.
type tcpPrinter struct {
	addr      string
	broken    atomic.Bool // the last job stopped part way
	noConfirm atomic.Bool // it answers questions but does not confirm jobs
}

func (p *tcpPrinter) Name() string { return "tcp " + p.addr }

func (p *tcpPrinter) Print(job []byte) error {
	conn, err := p.dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	// Nothing has been sent yet, so a printer that cannot print is not left
	// holding a receipt.
	st, err := ask(conn)
	talks := err == nil
	if st.Problem != "" {
		return errors.New(st.Problem)
	}

	if p.broken.Load() {
		job = append(append(make([]byte, 0, len(clearing)+len(job)), clearing...), job...)
	}
	if err := feed(conn, job); err != nil {
		p.broken.Store(true)
		conn.Close()
		if st, checkErr := p.Check(); checkErr == nil && st.Problem != "" {
			return fmt.Errorf("%s: %w", st.Problem, err)
		}
		return fmt.Errorf("write to %s: %w", p.addr, err)
	}
	p.broken.Store(false)

	if talks && !p.noConfirm.Load() {
		return p.confirm(conn)
	}
	p.finish(conn)
	return nil
}

// dial tries for a few seconds. A printer waking up, or still letting go of the
// last connection, turns the first try away, and nothing has been sent yet.
func (p *tcpPrinter) dial() (net.Conn, error) {
	var err error
	for try := range dialTries {
		if try > 0 {
			time.Sleep(dialPause)
		}
		var conn net.Conn
		if conn, err = net.DialTimeout("tcp", p.addr, dialWithin); err == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("Printer not reachable: %w", err)
}

// feed sends the job in pieces. A printer with a small buffer takes data only as
// fast as it prints, so what counts is whether it is still taking any.
func feed(conn net.Conn, job []byte) error {
	last := time.Now().Add(writeWithin)
	for len(job) > 0 {
		by := time.Now().Add(stallAfter)
		if by.After(last) {
			by = last
		}
		if err := conn.SetWriteDeadline(by); err != nil {
			return err
		}
		n, err := conn.Write(job[:min(piece, len(job))])
		if err != nil {
			return err
		}
		job = job[n:]
	}
	return nil
}

// confirm asks for the paper status in line behind the job, with GS r, so the
// answer comes only once the printer has worked through the receipt.
func (p *tcpPrinter) confirm(conn net.Conn) error {
	if err := conn.SetDeadline(time.Now().Add(confirmWithin)); err != nil {
		return err
	}
	_, err := conn.Write([]byte{0x1D, 'r', 1})
	if err == nil {
		_, err = readByte(conn, func(b byte) bool { return b&0x90 == 0 })
	}
	if err == nil {
		return nil
	}

	st, askErr := ask(conn)
	if askErr != nil {
		return fmt.Errorf("Printer stopped answering during the receipt: %w", askErr)
	}
	if st.Problem != "" {
		return errors.New(st.Problem)
	}
	// Well, and never going to say so. The next receipt does not wait for it.
	p.noConfirm.Store(true)
	p.finish(conn)
	return nil
}

// finish closes without cutting the job short. Closing with an unread answer
// waiting resets the connection, which can drop what the printer has not read.
// The printer has every byte by now, and some always hang up abruptly, so an
// error here is logged and not called a failed receipt.
func (p *tcpPrinter) finish(conn net.Conn) {
	err := conn.SetReadDeadline(time.Now().Add(answerWithin))
	if c, ok := conn.(*net.TCPConn); ok && err == nil {
		err = c.CloseWrite()
	}
	if err == nil {
		_, err = io.Copy(io.Discard, conn)
	}
	if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		log.Printf("closing the connection to %s: %v", p.addr, err)
	}
}

func (p *tcpPrinter) Check() (Status, error) {
	conn, err := net.DialTimeout("tcp", p.addr, dialWithin)
	if err != nil {
		return Status{Problem: "Printer not reachable"}, nil
	}
	defer conn.Close()
	st, err := ask(conn)
	if err != nil {
		// A printer that takes jobs but keeps quiet about itself.
		return Status{}, fmt.Errorf("no status from %s: %w", p.addr, err)
	}
	return st, nil
}

// ask puts the ESC/POS real time questions, DLE EOT n, which a printer answers
// with one byte each even in the middle of a job.
func ask(conn net.Conn) (Status, error) {
	if err := conn.SetDeadline(time.Now().Add(answerWithin)); err != nil {
		return Status{}, err
	}
	var got [3]byte
	for i, about := range []byte{1, 2, 4} { // the printer, why it is offline, the paper
		if _, err := conn.Write([]byte{0x10, 0x04, about}); err != nil {
			return Status{}, err
		}
		b, err := readByte(conn, func(b byte) bool { return b&0x93 == 0x12 })
		if err != nil {
			return Status{}, err
		}
		got[i] = b
	}
	return Status{Problem: escposProblem(got[0], got[1], got[2])}, nil
}

// readByte skips bytes that are not the answer asked for: some printers also
// report their state unasked, and a late answer can follow a missed one.
func readByte(conn net.Conn, want func(byte) bool) (byte, error) {
	var b [1]byte
	for {
		if _, err := io.ReadFull(conn, b[:]); err != nil {
			return 0, err
		}
		if want(b[0]) {
			return b[0], nil
		}
	}
}
