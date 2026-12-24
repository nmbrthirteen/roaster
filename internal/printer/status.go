package printer

// Status is what a printer says about itself. Problem is empty when it is
// ready, and Waiting counts jobs it has been sent and not yet printed.
type Status struct {
	Problem string
	Waiting int
}

// Checker is a printer that can be asked how it is. Not every transport can
// answer: a device node and lp only take bytes.
type Checker interface {
	Check() (Status, error)
}

func escposProblem(printer, offline, paper byte) string {
	switch {
	case paper&0x60 != 0 || offline&0x20 != 0:
		return "Out of paper"
	case offline&0x04 != 0:
		return "Cover open"
	case offline&0x40 != 0:
		return "Printer error"
	case printer&0x08 != 0:
		return "Printer offline"
	}
	return ""
}
