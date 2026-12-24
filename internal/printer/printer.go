// Package printer sends a finished ESC/POS job to hardware.
package printer

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// A Printer takes one job at a time. Print returns nil only when nothing says
// the job did not come out, and a job that failed is not left to print later.
type Printer interface {
	Print(job []byte) error
	Name() string
}

// clearing goes ahead of the job after one that broke off part way. The printer
// still counts the rest of a picture then, and would print the new job's
// commands as specks. Zeros fill the widest band of a receipt with white, and
// between commands they do nothing.
var clearing = make([]byte, 72*256)

// Open builds a printer from a spec: tcp:host:9100, win:queue, lp:queue,
// usb:/dev/usb/lp0 or file:path. file: writes the raw job to a file, replacing
// what was there, so a receipt can be inspected without a printer.
func Open(spec string) (Printer, error) {
	kind, target, ok := strings.Cut(spec, ":")
	if !ok || target == "" {
		return nil, fmt.Errorf("printer spec %q: want tcp:host:port, win:queue, lp:queue, usb:device or file:path", spec)
	}
	switch kind {
	case "tcp":
		return &tcpPrinter{addr: target}, nil
	case "usb":
		return usbPrinter{dev: target}, nil
	case "win":
		return openWindows(target)
	case "lp":
		return lpPrinter{queue: target}, nil
	case "file":
		return filePrinter{path: target}, nil
	default:
		return nil, fmt.Errorf("unknown printer transport %q", kind)
	}
}

type usbPrinter struct{ dev string }

func (p usbPrinter) Name() string { return "usb " + p.dev }

func (p usbPrinter) Print(job []byte) error {
	// A device node, not a file: the usual create and truncate flags do the
	// wrong thing to it.
	f, err := os.OpenFile(p.dev, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", p.dev, err)
	}
	defer f.Close()

	if _, err := f.Write(job); err != nil {
		return fmt.Errorf("write to %s: %w", p.dev, err)
	}
	return nil
}

// lpPrinter passes -o raw, which stops the driver reinterpreting ESC/POS as text.
type lpPrinter struct{ queue string }

func (p lpPrinter) Name() string { return "queue " + p.queue }

func (p lpPrinter) Print(job []byte) error {
	cmd := exec.Command("lp", "-d", p.queue, "-o", "raw", "-")
	cmd.Stdin = strings.NewReader(string(job))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("lp: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

type filePrinter struct{ path string }

func (p filePrinter) Name() string { return "file " + p.path }

func (p filePrinter) Print(job []byte) error {
	return os.WriteFile(p.path, job, 0o644)
}
