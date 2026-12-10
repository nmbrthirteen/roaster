//go:build windows

package printer

import (
	"fmt"
	"log"
	"syscall"
	"time"
	"unsafe"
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

// docName is how this stand's jobs are known in the queue, so Withdraw never
// touches anyone else's.
const docName = "Upgaming receipt"

type docInfo1 struct {
	DocName    *uint16
	OutputFile *uint16
	Datatype   *uint16
}

type winPrinter struct{ queue string }

func (p winPrinter) Name() string { return "windows " + p.queue }

func (p winPrinter) open() (syscall.Handle, error) {
	name, err := syscall.UTF16PtrFromString(p.queue)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	if r, _, err := procOpenPrinter.Call(
		uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&h)), 0); r == 0 {
		return 0, fmt.Errorf("open printer %q: %w", p.queue, err)
	}
	return h, nil
}

func (p winPrinter) Print(job []byte) error {
	h, err := p.open()
	if err != nil {
		return err
	}
	defer procClosePrinter.Call(uintptr(h))
	_, err = submit(h, job)
	return err
}

// submit spools one job and gives back its id. The document is ended before
// it returns, so the spooler starts sending it at once.
func submit(h syscall.Handle, job []byte) (uint32, error) {
	name, _ := syscall.UTF16PtrFromString(docName)
	datatype, _ := syscall.UTF16PtrFromString("RAW")
	info := docInfo1{DocName: name, Datatype: datatype}
	id, _, err := procStartDocPrinter.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&info)))
	if id == 0 {
		return 0, fmt.Errorf("start document: %w", err)
	}
	defer procEndDocPrinter.Call(uintptr(h))

	if r, _, err := procStartPagePrinter.Call(uintptr(h)); r == 0 {
		return 0, fmt.Errorf("start page: %w", err)
	}
	var written uint32
	r, _, err := procWritePrinter.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&job[0])),
		uintptr(len(job)),
		uintptr(unsafe.Pointer(&written)),
	)
	procEndPagePrinter.Call(uintptr(h))
	if r == 0 {
		return 0, fmt.Errorf("write to printer: %w", err)
	}
	if int(written) != len(job) {
		return 0, fmt.Errorf("printer took %d of %d bytes", written, len(job))
	}
	return uint32(id), nil
}

// jobInfo1 is JOB_INFO_1W.
type jobInfo1 struct {
	ID       uint32
	_        [3]*uint16 // printer, machine and user name
	Document *uint16
	_        [2]*uint16 // datatype and status text
	Status   uint32
	_        [4]uint32 // priority, position, total and printed pages
	_        [8]uint16 // submitted
}

// The job status flags that mean it will not print without a hand.
var jobProblems = []struct {
	flag uint32
	say  string
}{
	{0x40, "Out of paper"},
	{0x20, "Printer offline"},
	{0x200, "Printer not available"},
	{0x400, "Printer needs attention"},
	{0x2, "Printer error"},
	{0x1, "Receipt paused in the queue"},
}

const (
	jobDone             = 0x80 | 0x100 | 0x1000 // printed, deleted, complete
	jobControlDelete    = 5
	errInvalidParameter = syscall.Errno(87)
)

func (p winPrinter) PrintConfirmed(job []byte, wait time.Duration) error {
	h, err := p.open()
	if err != nil {
		return err
	}
	defer procClosePrinter.Call(uintptr(h))
	id, err := submit(h, job)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(wait)
	for {
		status, gone, err := jobStatus(h, id)
		switch {
		case err != nil:
			// The job may still print; withdrawing it on a failed read would
			// throw away a receipt that was on its way.
			return err
		case gone || status&jobDone != 0:
			return nil
		}
		for _, pr := range jobProblems {
			if status&pr.flag != 0 {
				withdraw(h, id)
				return fmt.Errorf("%w: %s", ErrNotPrinted, pr.say)
			}
		}
		if time.Now().After(deadline) {
			withdraw(h, id)
			return fmt.Errorf("%w: still in the queue after %s", ErrNotPrinted, wait)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// jobStatus reads one job. A job the spooler no longer has is gone, which for
// a job this stand just sent means it printed.
func jobStatus(h syscall.Handle, id uint32) (status uint32, gone bool, err error) {
	var need uint32
	r, _, e := procGetJob.Call(uintptr(h), uintptr(id), 1, 0, 0, uintptr(unsafe.Pointer(&need)))
	if r == 0 && e == errInvalidParameter {
		return 0, true, nil
	}
	if r == 0 && e != syscall.ERROR_INSUFFICIENT_BUFFER {
		return 0, false, fmt.Errorf("job status: %w", e)
	}
	if need < uint32(unsafe.Sizeof(jobInfo1{})) {
		return 0, false, fmt.Errorf("job %d gave no status", id)
	}
	buf := make([]byte, need)
	if r, _, e := procGetJob.Call(uintptr(h), uintptr(id), 1,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(need), uintptr(unsafe.Pointer(&need))); r == 0 {
		if e == errInvalidParameter {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("job status: %w", e)
	}
	return (*jobInfo1)(unsafe.Pointer(&buf[0])).Status, false, nil
}

func withdraw(h syscall.Handle, id uint32) {
	if r, _, err := procSetJob.Call(uintptr(h), uintptr(id), 0, 0, jobControlDelete); r == 0 {
		log.Printf("withdraw receipt %d: %v", id, err)
	}
}

func (p winPrinter) Withdraw() (int, error) {
	h, err := p.open()
	if err != nil {
		return 0, err
	}
	defer procClosePrinter.Call(uintptr(h))

	var need, count uint32
	procEnumJobs.Call(uintptr(h), 0, 255, 1, 0, 0, uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count)))
	if need == 0 {
		return 0, nil
	}
	buf := make([]byte, need)
	if r, _, err := procEnumJobs.Call(uintptr(h), 0, 255, 1, uintptr(unsafe.Pointer(&buf[0])), uintptr(need),
		uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count))); r == 0 {
		return 0, fmt.Errorf("list the queue: %w", err)
	}
	jobs := unsafe.Slice((*jobInfo1)(unsafe.Pointer(&buf[0])), count)
	n := 0
	for _, j := range jobs {
		if utf16At(j.Document) == docName {
			withdraw(h, j.ID)
			n++
		}
	}
	return n, nil
}

func utf16At(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		s = append(s, *(*uint16)(ptr))
	}
	return syscall.UTF16ToString(s)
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

func (p winPrinter) Check() (Status, error) {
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

func openWindows(queue string) (Printer, error) { return winPrinter{queue: queue}, nil }
