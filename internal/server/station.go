package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/printer"
	"github.com/upgaming/roaster/internal/receipt"
	"github.com/upgaming/roaster/internal/roast"
)

// station is everything one stand knows about itself. Handlers read it through
// these methods and never touch the fields, so the lock is in one place.
type station struct {
	mu     sync.RWMutex
	cfg    config.Config // what is running, flags included
	saved  config.Config // what the file says; flags must not leak into it
	path   string
	prn    printer.Printer
	events *event.Set

	// Finished roasts, kept so the kiosk can ask for the printable bytes after
	// the audit without sending the whole document back and forth.
	roasts map[string]roast.Roast

	printed     int
	lastError   string
	printFailed bool // the last receipt sent did not reach the printer
	lastRoast   *roast.Roast
}

// note records the last thing that went wrong, so the hidden menu can show it
// without anyone reading a log file on a locked machine.
func (s *station) note(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func (s *station) counted() {
	s.mu.Lock()
	s.printed++
	s.lastError = ""
	s.printFailed = false
	s.mu.Unlock()
}

func (s *station) printFailure(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.printFailed = true
	s.mu.Unlock()
}

func (s *station) lastPrintFailed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.printFailed
}

func (s *station) stats() (int, string, *roast.Roast) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.printed, s.lastError, s.lastRoast
}

func (s *station) setTerminal(v string) error {
	s.mu.Lock()
	s.cfg.Terminal, s.saved.Terminal = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setPack is the hidden menu's choice. Visitors never pick a social.
func (s *station) setPack(v string) error {
	if !roast.Known(v) {
		return fmt.Errorf("no pack called %q in this build", v)
	}
	s.mu.Lock()
	s.cfg.Pack, s.saved.Pack = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setScenario is the hidden menu's choice of questions. Any key is kept: an
// event without it falls back to its first scenario.
func (s *station) setScenario(v string) error {
	s.mu.Lock()
	s.cfg.Scenario, s.saved.Scenario = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setSnow is the hidden menu's snow switch: "season" snows from 25 November
// to 10 January, "off" never does.
func (s *station) setSnow(v string) error {
	if v != "season" && v != "off" {
		return fmt.Errorf("snow is season or off")
	}
	if v == "season" {
		v = ""
	}
	s.mu.Lock()
	s.cfg.Snow, s.saved.Snow = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

func (s *station) setCamera(on bool) error {
	s.mu.Lock()
	s.cfg.Camera, s.saved.Camera = on, on
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setCameraAt is where the lens sits, so the page can point at it.
func (s *station) setCameraAt(v string) error {
	if v != "left" && v != "right" && v != "top" {
		return fmt.Errorf("the camera is at the left, right or top")
	}
	s.mu.Lock()
	s.cfg.CameraAt, s.saved.CameraAt = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setCameraSize is how big the photo prints.
func (s *station) setCameraSize(v string) error {
	if !receipt.SetPhotoSize(v) {
		return fmt.Errorf("the photo size is large, medium or small")
	}
	s.mu.Lock()
	s.cfg.CameraSize, s.saved.CameraSize = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setCameraLook is how the photo is drawn for the paper.
func (s *station) setCameraLook(v string) error {
	if v != "original" && v != "soft" && v != "medium" && v != "strong" {
		return fmt.Errorf("the photo look is original, soft, medium or strong")
	}
	s.mu.Lock()
	s.cfg.CameraLook, s.saved.CameraLook = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setCameraTurn straightens the picture on a stand whose device is mounted on
// its side.
func (s *station) setCameraTurn(v string) error {
	n, err := strconv.Atoi(v)
	if err != nil || (n != 0 && n != 90 && n != 180 && n != 270) {
		return fmt.Errorf("the picture turns by 0, 90, 180 or 270 degrees")
	}
	s.mu.Lock()
	s.cfg.CameraTurn, s.saved.CameraTurn = n, n
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// settingsReadable is false for a file that exists and will not parse. A
// missing file is fine: the stand runs on defaults until something is saved.
func (s *station) settingsReadable() bool {
	s.mu.RLock()
	path := s.path
	s.mu.RUnlock()
	_, err := config.Load(path)
	return err == nil
}

// loopback is the one place plain http is safe: the traffic never leaves the
// machine.
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *station) setRemoteURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || u.Scheme == "http" && loopback(u.Hostname())) {
		return fmt.Errorf("The service address must start with https://")
	}
	s.mu.Lock()
	s.cfg.RemoteURL, s.saved.RemoteURL = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setPIN keeps to what the entry screen can type and still recognise as a code.
func (s *station) setPIN(v string) error {
	if !pinRule.MatchString(v) {
		return fmt.Errorf("The code must be 4 to 8 digits.")
	}
	s.mu.Lock()
	s.cfg.AdminPIN, s.saved.AdminPIN = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

var pinRule = regexp.MustCompile(`^\d{4,8}$`)

// setColumns follows the printer's head: 48 on most 80mm printers, 42 on a
// narrow one, 32 on 58mm paper.
func (s *station) setColumns(n int) error {
	if !receipt.SetWidth(n) {
		return fmt.Errorf("A printer line is 48, 42 or 32 characters.")
	}
	s.mu.Lock()
	s.cfg.Columns, s.saved.Columns = n, n
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// setText picks who draws the letters: "image" draws them here and sends a
// picture, "font" sends characters for the printer's own font. Some printers
// print every letter of their font as a black block.
func (s *station) setText(v string) error {
	if v != "image" && v != "font" {
		return fmt.Errorf("text is printed as image or font")
	}
	receipt.SetTextAsImage(v == "image")
	s.mu.Lock()
	s.cfg.Text, s.saved.Text = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

func (s *station) setProvider(v string) error {
	if v != "demo" && v != "remote" {
		return fmt.Errorf("provider must be demo or remote")
	}
	s.mu.Lock()
	s.cfg.Provider, s.saved.Provider = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

func (s *station) setModelProvider(v string) error {
	if v != "openai-terra" && v != "openai-luna" && v != "openai-mini" && v != "grok" && v != "anthropic" && v != "jev" {
		return fmt.Errorf("unknown roast model %q", v)
	}
	s.mu.Lock()
	s.cfg.ModelProvider, s.saved.ModelProvider = v, v
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

// keep numbers a finished roast and holds it for its receipt. The last one is also written
// down, so it still prints after the app restarts. A photo is never encoded.
func (s *station) keep(r roast.Roast) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Number = 1
	if s.lastRoast != nil {
		r.Number = s.lastRoast.Number + 1
	}
	s.roasts[r.Code] = r
	s.lastRoast = &r
	raw, err := json.Marshal(r)
	if err == nil {
		err = os.WriteFile(lastRoastPath(s.path), raw, 0o600)
	}
	if err != nil {
		log.Printf("the last receipt will not survive a restart: %v", err)
	}
}

// restore brings back the last roast from before a restart.
func (s *station) restore() {
	raw, err := os.ReadFile(lastRoastPath(s.path))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var r roast.Roast
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err == nil && r.Code == "" {
		err = errors.New("it has no code")
	}
	if err != nil {
		log.Printf("the last receipt could not be read: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roasts[r.Code] = r
	s.lastRoast = &r
}

// lastRoastPath is beside the settings file.
func lastRoastPath(settings string) string {
	return filepath.Join(filepath.Dir(settings), "last-receipt.json")
}

func (s *station) recall(code string) (roast.Roast, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.roasts[code]
	return r, ok
}

func (s *station) config() config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *station) eventSet() *event.Set {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.events
}

func (s *station) reloadEvents() error {
	set, err := event.Load(s.config().EventsDir)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.events = set
	s.mu.Unlock()
	return nil
}

func (s *station) setEvent(code string) error {
	if _, ok := s.eventSet().Get(code); !ok {
		return fmt.Errorf("no event %q", code)
	}
	s.mu.Lock()
	s.cfg.Event, s.saved.Event = code, code
	saved, path := s.saved, s.path
	s.mu.Unlock()
	return config.Save(path, saved)
}

func (s *station) setEventsDir(dir string) {
	s.mu.Lock()
	s.cfg.EventsDir, s.saved.EventsDir = dir, dir
	s.mu.Unlock()
}

func (s *station) printer() (printer.Printer, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.prn, s.cfg.Printer
}

func (s *station) setPrinter(spec string) error {
	var p printer.Printer
	if spec != "" {
		opened, err := printer.Open(spec)
		if err != nil {
			return err
		}
		p = opened
	}

	s.mu.Lock()
	s.prn = p
	s.cfg.Printer, s.saved.Printer = spec, spec
	saved, path := s.saved, s.path
	s.mu.Unlock()

	return config.Save(path, saved)
}
