//go:build windows

package printer

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows has no lp. The RAW datatype is what tells the spooler to hand the
// bytes over untouched.
var (
	winspool             = syscall.NewLazyDLL("winspool.drv")
	procOpenPrinter      = winspool.NewProc("OpenPrinterW")
	procClosePrinter     = winspool.NewProc("ClosePrinter")
	procStartDocPrinter  = winspool.NewProc("StartDocPrinterW")
	procEndDocPrinter    = winspool.NewProc("EndDocPrinter")
	procStartPagePrinter = winspool.NewProc("StartPagePrinter")
	procEndPagePrinter   = winspool.NewProc("EndPagePrinter")
	procWritePrinter     = winspool.NewProc("WritePrinter")
	procGetPrinter       = winspool.NewProc("GetPrinterW")
	procGetJob           = winspool.NewProc("GetJobW")
	procSetJob           = winspool.NewProc("SetJobW")
	procEnumJobs         = winspool.NewProc("EnumJobsW")
)

type docInfo1 struct {
	DocName    *uint16
	OutputFile *uint16
	Datatype   *uint16
}

// jobInfo1 is JOB_INFO_1W.
type jobInfo1 struct {
	ID        uint32
	Printer   *uint16
	Machine   *uint16
	User      *uint16
	Document  *uint16
	Datatype  *uint16
	Text      *uint16
	Status    uint32
	_         [4]uint32 // priority, position, total pages, pages printed
	Submitted [8]uint16
}

const (
	documentName = "Upgaming receipt"
	deleteJob    = 5 // JOB_CONTROL_DELETE
)

type winPrinter struct {
	queue  string
	broken atomic.Bool // the last job stopped part way
}

func (p *winPrinter) Name() string { return "windows " + p.queue }

func (p *winPrinter) Print(job []byte) error {
	if len(job) == 0 {
		return errors.New("nothing to print")
	}
	name, err := syscall.UTF16PtrFromString(p.queue)
	if err != nil {
		return err
	}
	var h syscall.Handle
	if r, _, err := procOpenPrinter.Call(
		uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return fmt.Errorf("open printer %q: %w", p.queue, err)
	}
	defer procClosePrinter.Call(uintptr(h))

	// Only a stand that stopped mid-receipt leaves one of these. It must not
	// come out ahead of this visitor's, and failing to clear it is no reason
	// not to print this one.
	if err := clearLeftovers(h); err != nil {
		log.Printf("clear old receipts from %q: %v", p.queue, err)
	}

	if p.broken.Load() {
		job = append(append(make([]byte, 0, len(clearing)+len(job)), clearing...), job...)
	}
	before := ""
	if st, err := p.Check(); err == nil {
		before = st.Problem
	}
	id, err := spool(h, job)
	if err != nil {
		return err
	}
	started, err := follow(
		func() (jobState, error) { return p.look(h, id, before) },
		func() error { return cancelJob(h, id) },
	)
	if err == nil {
		p.broken.Store(false)
	} else if started {
		p.broken.Store(true)
	}
	return err
}

// spool hands the job to Windows and returns its number in the queue.
func spool(h syscall.Handle, job []byte) (uint32, error) {
	docName, err := syscall.UTF16PtrFromString(documentName)
	if err != nil {
		return 0, err
	}
	datatype, err := syscall.UTF16PtrFromString("RAW")
	if err != nil {
		return 0, err
	}
	info := docInfo1{DocName: docName, Datatype: datatype}
	r, _, err := procStartDocPrinter.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, fmt.Errorf("start document: %w", err)
	}
	id := uint32(r)

	err = writePage(h, job)
	if r, _, endErr := procEndDocPrinter.Call(uintptr(h)); r == 0 && err == nil {
		err = fmt.Errorf("finish document: %w", endErr)
	}
	if err != nil {
		return 0, giveUp(func() error { return cancelJob(h, id) }, err)
	}
	return id, nil
}

func writePage(h syscall.Handle, job []byte) error {
	if r, _, err := procStartPagePrinter.Call(uintptr(h)); r == 0 {
		return fmt.Errorf("start page: %w", err)
	}
	var written uint32
	if r, _, err := procWritePrinter.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&job[0])),
		uintptr(len(job)),
		uintptr(unsafe.Pointer(&written)),
	); r == 0 {
		return fmt.Errorf("write to printer: %w", err)
	}
	if int(written) != len(job) {
		return fmt.Errorf("printer took %d of %d bytes", written, len(job))
	}
	if r, _, err := procEndPagePrinter.Call(uintptr(h)); r == 0 {
		return fmt.Errorf("finish page: %w", err)
	}
	return nil
}

// look reads the job's state, and the printer's when the job gives no reason
// for waiting.
func (p *winPrinter) look(h syscall.Handle, id uint32, before string) (jobState, error) {
	var need uint32
	r, _, err := procGetJob.Call(uintptr(h), uintptr(id), 1, 0, 0, uintptr(unsafe.Pointer(&need)))
	// Windows forgets a job once it has printed, and then calls its number an
	// invalid parameter.
	if r == 0 && errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return jobState{Done: true}, nil
	}
	if need < uint32(unsafe.Sizeof(jobInfo1{})) {
		return jobState{}, fmt.Errorf("job %d: %w", id, err)
	}
	// Room to spare, as the status text can grow between the two calls.
	buf := make([]byte, need+1024)
	r, _, err = procGetJob.Call(uintptr(h), uintptr(id), 1,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return jobState{Done: true}, nil
		}
		return jobState{}, fmt.Errorf("job %d: %w", id, err)
	}

	st := readJob((*jobInfo1)(unsafe.Pointer(&buf[0])).Status)
	if !st.Done && st.Problem == "" {
		// A driver that will not describe its printer can still print, and the
		// time limits cover a job it never finishes.
		if printer, err := p.Check(); err == nil {
			st = st.printerSays(printer.Problem, before)
		}
	}
	return st, nil
}

func cancelJob(h syscall.Handle, id uint32) error {
	r, _, err := procSetJob.Call(uintptr(h), uintptr(id), 0, 0, deleteJob)
	// Gone already is what cancelling was for.
	if r == 0 && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return fmt.Errorf("cancel job %d: %w", id, err)
	}
	return nil
}

// clearLeftovers cancels this machine's receipts still in the queue. Another
// stand can share the printer, and its receipts are its own.
func clearLeftovers(h syscall.Handle) error {
	host, err := windows.ComputerName()
	if err != nil {
		return err
	}
	const most = 256
	var need, count uint32
	r, _, err := procEnumJobs.Call(uintptr(h), 0, most, 1, 0, 0,
		uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count)))
	if need == 0 {
		if r == 0 {
			return fmt.Errorf("list jobs: %w", err)
		}
		return nil
	}
	buf := make([]byte, need)
	if r, _, err := procEnumJobs.Call(uintptr(h), 0, most, 1,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count))); r == 0 {
		return fmt.Errorf("list jobs: %w", err)
	}
	if count == 0 {
		return nil
	}

	var failed []error
	for _, job := range unsafe.Slice((*jobInfo1)(unsafe.Pointer(&buf[0])), count) {
		from := strings.TrimLeft(windows.UTF16PtrToString(job.Machine), `\`)
		if windows.UTF16PtrToString(job.Document) != documentName || !strings.EqualFold(from, host) || readJob(job.Status).Done {
			continue
		}
		log.Printf("cancelling an old receipt left in the print queue, job %d", job.ID)
		if err := cancelJob(h, job.ID); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// printerInfo2 is PRINTER_INFO_2W: thirteen pointers, then the numbers.
type printerInfo2 struct {
	_          [13]uintptr
	Attributes uint32
	_          [4]uint32 // priority, default priority, start and until time
	Status     uint32
	Jobs       uint32
	_          uint32 // average pages a minute
}

const workOffline = 0x400

// The spooler's status flags, worst first. A driver reports only what the
// printer tells it, so a cheap thermal printer may never say it is out of
// paper; its jobs stay in the queue instead, which Waiting shows.
var spoolerProblems = []struct {
	flag uint32
	say  string
}{
	{0x10, "Out of paper"},
	{0x8, "Paper jam"},
	{0x40, "Paper problem"},
	{0x400000, "Cover open"},
	{0x80, "Printer offline"},
	{0x1000, "Printer not available"},
	{0x1, "Printer paused"},
	{0x100000, "Printer needs attention"},
	{0x2, "Printer error"},
}

func (p *winPrinter) Check() (Status, error) {
	name, err := syscall.UTF16PtrFromString(p.queue)
	if err != nil {
		return Status{}, err
	}
	var h syscall.Handle
	if r, _, _ := procOpenPrinter.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return Status{Problem: "Printer not found"}, nil
	}
	defer procClosePrinter.Call(uintptr(h))

	var need uint32
	procGetPrinter.Call(uintptr(h), 2, 0, 0, uintptr(unsafe.Pointer(&need)))
	if need < uint32(unsafe.Sizeof(printerInfo2{})) {
		return Status{}, fmt.Errorf("printer %q gave no status", p.queue)
	}
	buf := make([]byte, need)
	if r, _, err := procGetPrinter.Call(uintptr(h), 2,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(need), uintptr(unsafe.Pointer(&need))); r == 0 {
		return Status{}, fmt.Errorf("printer status: %w", err)
	}
	info := (*printerInfo2)(unsafe.Pointer(&buf[0]))

	st := Status{Waiting: int(info.Jobs)}
	for _, pr := range spoolerProblems {
		if info.Status&pr.flag != 0 {
			st.Problem = pr.say
			return st, nil
		}
	}
	if info.Attributes&workOffline != 0 {
		st.Problem = "Printer set to work offline"
	}
	return st, nil
}

func openWindows(queue string) (Printer, error) { return &winPrinter{queue: queue}, nil }
