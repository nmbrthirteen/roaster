package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/upgaming/roaster/internal/camera"
	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/netconf"
	"github.com/upgaming/roaster/internal/printer"
	"github.com/upgaming/roaster/internal/receipt"
	"github.com/upgaming/roaster/internal/roast"
	"github.com/upgaming/roaster/internal/secret"
	"github.com/upgaming/roaster/internal/state"
	"github.com/upgaming/roaster/internal/update"
	"github.com/upgaming/roaster/internal/version"
)

// quitFile tells the launcher an operator asked to leave, so the supervisor
// stands down instead of reopening the stand.
const quitFile = ".quit"

// The hidden menu. A device locked to this one app still has to be
// serviceable, so everything an operator would otherwise open Windows for lives
// here: the printer, the network, the event, a reprint, a reboot.

type adminState struct {
	Terminal      string              `json:"terminal"`
	Pack          string              `json:"pack"`
	Packs         []roast.Pack        `json:"packs"`
	Scenario      string              `json:"scenario"`
	Snow          string              `json:"snow"`
	Scenarios     []scenarioChoice    `json:"scenarios"`
	EventCode     string              `json:"event"`
	Events        []event.Event       `json:"events"`
	Printer       string              `json:"printer"`
	PrinterStatus string              `json:"printerStatus"`
	Columns       int                 `json:"columns"`
	Text          string              `json:"text"`
	Printers      []printer.Candidate `json:"printers"`
	Provider      string              `json:"provider"`
	RemoteURL     string              `json:"remoteUrl"`
	ModelProvider string              `json:"modelProvider"`
	TokenSet      bool                `json:"tokenSet"`
	Problems      []string            `json:"problems"`
	Wifi          netconf.Status      `json:"wifi"`
	Uptime        int                 `json:"uptimeSeconds"`
	Printed       int                 `json:"printed"`
	LastError     string              `json:"lastError,omitempty"`
	Reprint       bool                `json:"canReprint"`
	Platform      string              `json:"platform"`
	Version       string              `json:"version"`
	Camera        cameraSettings      `json:"camera"`
	CanGoBack     bool                `json:"canGoBack"`
}

func snowSetting(v string) string {
	if v == "off" {
		return "off"
	}
	return "season"
}

// scenarioChoice is one of the event's scenarios, as the menu lists it.
type scenarioChoice struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (s *Server) adminRoutes(mux *http.ServeMux) {
	// check answers at once, so the page can tell a right code from a wrong
	// one before the state, which takes seconds to gather, comes back.
	mux.HandleFunc("/admin/check", s.guard(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("/admin/state", s.guard(s.adminState))
	mux.HandleFunc("/admin/settings", s.post(s.adminSettings))
	mux.HandleFunc("/admin/service", s.guard(s.adminService))
	mux.HandleFunc("/admin/reprint", s.post(s.adminReprint))
	mux.HandleFunc("/admin/events/pull", s.post(s.adminPullEvents))
	mux.HandleFunc("/admin/wifi/scan", s.guard(s.wifiScan))
	mux.HandleFunc("/admin/wifi/connect", s.post(s.wifiConnect))
	mux.HandleFunc("/admin/wifi/forget", s.post(s.wifiForget))
	mux.HandleFunc("/admin/wifi/internet", s.guard(s.wifiInternet))
	mux.HandleFunc("/admin/restart", s.post(s.adminRestart))
	mux.HandleFunc("/admin/quit", s.post(s.adminQuit))
	mux.HandleFunc("/admin/reboot", s.post(s.adminReboot))
	mux.HandleFunc("/admin/shutdown", s.post(s.adminShutdown))
	mux.HandleFunc("/admin/signout", s.post(s.adminSignOut))
	mux.HandleFunc("/admin/update", s.guard(s.adminUpdate))
	mux.HandleFunc("/admin/update/back", s.post(s.adminGoBack))
	mux.HandleFunc("/admin/update/progress", s.guard(s.adminUpdateProgress))
}

func (s *Server) adminState(w http.ResponseWriter, r *http.Request) {
	cfg := s.st.config()
	_, spec := s.st.printer()
	printed, lastErr, last := s.st.stats()
	wifi, _ := netconf.Current()
	ev := s.pick(r)
	var choices []scenarioChoice
	for _, sc := range ev.Scenarios {
		choices = append(choices, scenarioChoice{Key: sc.Key, Name: sc.Name})
	}
	asked, _ := ev.Scenario(cfg.Scenario)

	writeJSON(w, adminState{
		Terminal:      cfg.Terminal,
		Pack:          roast.PackFor(cfg.Pack).Key,
		Packs:         roast.All(),
		Scenario:      asked.Key,
		Snow:          snowSetting(cfg.Snow),
		Scenarios:     choices,
		EventCode:     ev.Code,
		Events:        all(s.st.eventSet()),
		Printer:       spec,
		PrinterStatus: s.printerProblem(time.Now()),
		Columns:       receipt.Width(),
		Text:          textMode(),
		Printers:      printer.Discover(),
		Provider:      cfg.Provider,
		RemoteURL:     cfg.RemoteURL,
		ModelProvider: cfg.ModelProvider,
		TokenSet:      tokenSet(),
		Problems:      s.problemList(),
		Wifi:          wifi,
		Uptime:        int(time.Since(s.started).Seconds()),
		Printed:       printed,
		LastError:     lastErr,
		Reprint:       last != nil,
		Platform:      runtime.GOOS,
		Version:       version.Version,
		Camera:        s.camera(),
		CanGoBack:     previousBuild(),
	})
}

func (s *Server) adminSettings(w http.ResponseWriter, r *http.Request) {
	if v := r.FormValue("terminal"); v != "" {
		if err := s.st.setTerminal(v); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if v := r.FormValue("pack"); v != "" {
		if err := s.st.setPack(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("scenario"); v != "" {
		if err := s.st.setScenario(v); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if v := r.FormValue("snow"); v != "" {
		if err := s.st.setSnow(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("camera"); v != "" {
		if v != "on" && v != "off" {
			http.Error(w, "camera is on or off", http.StatusBadRequest)
			return
		}
		if v == "on" {
			if err := camera.Allow(); err != nil {
				http.Error(w, "Windows did not allow the camera: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if err := s.st.setCamera(v == "on"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if v := r.FormValue("cameraAt"); v != "" {
		if err := s.st.setCameraAt(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("cameraLook"); v != "" {
		if err := s.st.setCameraLook(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("cameraTurn"); v != "" {
		if err := s.st.setCameraTurn(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("columns"); v != "" {
		n, _ := strconv.Atoi(v)
		if err := s.st.setColumns(n); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("text"); v != "" {
		if err := s.st.setText(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("remoteUrl"); v != "" {
		if err := s.st.setRemoteURL(strings.TrimSpace(v)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("token"); v != "" {
		if err := secret.Store(v); err != nil {
			http.Error(w, "Could not store the token: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if v := r.FormValue("adminPin"); v != "" {
		if err := s.st.setPIN(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("provider"); v != "" {
		if err := s.st.setProvider(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if v := r.FormValue("modelProvider"); v != "" {
		if err := s.st.setModelProvider(v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	fmt.Fprint(w, "Saved.")
}

// adminPullEvents downloads the event files from the repo into the stand's
// events folder, so new questions reach a locked stand with one press.
func (s *Server) adminPullEvents(w http.ResponseWriter, r *http.Request) {
	source := s.events
	if source == "" {
		source = event.Source
	}
	dir := state.Resolve(s.st.config().EventsDir)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	got, err := event.Pull(ctx, &http.Client{Timeout: 15 * time.Second}, source, dir)
	if err != nil {
		http.Error(w, "Could not download the event files ("+err.Error()+"). Check the internet and try again.", http.StatusBadGateway)
		return
	}
	s.st.setEventsDir(dir)
	if err := s.st.reloadEvents(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	msg := fmt.Sprintf("Downloaded %d event files.", len(got.Saved))
	if len(got.Saved) == 1 {
		msg = "Downloaded 1 event file."
	}
	for _, skip := range got.Skipped {
		msg += " Skipped " + skip + "."
	}
	fmt.Fprint(w, msg)
}

// adminService tests the roast source as the settings stand now.
func (s *Server) adminService(w http.ResponseWriter, r *http.Request) {
	msg, err := s.checkService(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fmt.Fprint(w, msg)
}

// problemList is checked fresh each time the menu opens, so a fix clears its
// warning without a restart.
func (s *Server) problemList() []string {
	var out []string
	if !s.st.settingsReadable() {
		out = append(out, "The settings file is damaged, so the stand is running on defaults. Saving any setting here rewrites it.")
	}
	for _, f := range s.st.eventSet().Skipped {
		out = append(out, "Event file skipped: "+f)
	}
	if _, err := s.source(); err != nil {
		out = append(out, err.Error())
	}
	if roast.PackFor(s.st.config().Pack).Key == roast.Questions {
		set := s.st.eventSet()
		ev, ok := set.Get(s.st.config().Event)
		if !ok {
			ev = set.First()
		}
		if len(ev.Scenarios) == 0 {
			out = append(out, "This event has no questions yet. Add scenarios to its event file, or pick another event.")
		}
	}
	if s.st.config().Camera {
		if note := camera.Blocked(); note != "" {
			out = append(out, note)
		}
	}
	if note := networkNotes[s.network()]; note != "" {
		out = append(out, note)
	}
	return out
}

func tokenSet() bool {
	t, err := secret.Load()
	return err == nil && t != ""
}

// reprint matters more than it sounds. Paper jams, and the person whose roast
// it was is still standing there.
func (s *Server) adminReprint(w http.ResponseWriter, r *http.Request) {
	_, _, last := s.st.stats()
	if last == nil {
		http.Error(w, "Nothing has been printed yet.", http.StatusNotFound)
		return
	}
	if s.send(w, last.Doc(s.pick(r), s.st.config().Terminal), "reprint") {
		s.printed(last.Code)
	}
}

func (s *Server) wifiScan(w http.ResponseWriter, r *http.Request) {
	networks, err := netconf.Scan()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, networks)
}

func (s *Server) wifiConnect(w http.ResponseWriter, r *http.Request) {
	if err := netconf.Connect(r.FormValue("ssid"), r.FormValue("password")); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fmt.Fprintf(w, "Connected to %s.", r.FormValue("ssid"))
}

func (s *Server) wifiInternet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, netconf.CheckInternet(r.Context()))
}

func (s *Server) wifiForget(w http.ResponseWriter, r *http.Request) {
	if err := netconf.Forget(r.FormValue("ssid")); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fmt.Fprintf(w, "Forgot %s.", r.FormValue("ssid"))
}

func (s *Server) adminRestart(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, "Restarting.")
	go exitSoon()
}

func (s *Server) adminQuit(w http.ResponseWriter, r *http.Request) {
	if err := touchQuit(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprint(w, "Closing.")
	go exitSoon()
}

func (s *Server) adminReboot(w http.ResponseWriter, r *http.Request) {
	s.power(w, "/r", "Rebooting.")
}

func (s *Server) adminShutdown(w http.ResponseWriter, r *http.Request) {
	s.power(w, "/s", "Shutting down.")
}

// adminSignOut ends the kiosk account's session, which leaves the device on
// the Windows sign-in screen. An administrator signs in there with no keyboard
// shortcut, and a restart brings the stand back.
func (s *Server) adminSignOut(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		http.Error(w, "Only wired up for Windows.", http.StatusNotImplemented)
		return
	}
	// shutdown /l takes no delay, so the reply goes first.
	fmt.Fprint(w, "Signing out.")
	go func() {
		time.Sleep(400 * time.Millisecond)
		if err := exec.Command("shutdown", "/l").Run(); err != nil {
			s.st.note("Sign out: " + err.Error())
		}
	}()
}

var errNotWindows = errors.New("only wired up for Windows")

func (s *Server) power(w http.ResponseWriter, flag, message string) {
	if err := shutdown(flag); err != nil {
		if errors.Is(err, errNotWindows) {
			http.Error(w, "Only wired up for Windows.", http.StatusNotImplemented)
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	fmt.Fprint(w, message)
}

// shutdown is the one place that calls Windows' own shutdown.exe, so a
// reboot asked for through the Power section and one forced by installing
// kiosk.exe run the same command. It waits for shutdown.exe's answer, which
// comes at once: a kiosk account Windows will not let reboot gets "Access is
// denied" back, where starting it and walking away reported success.
func shutdown(flag string) error {
	if runtime.GOOS != "windows" {
		return errNotWindows
	}
	out, err := exec.Command("shutdown", flag, "/t", "0").CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("Windows refused: %s", msg)
		}
		return fmt.Errorf("Windows refused: %w", err)
	}
	return nil
}

// adminUpdate answers to both a GET, checking for a release, and a POST,
// installing it. The hidden menu already gates both behind the same code, and
// a check and an install differ in nothing but whether they touch disk.
func (s *Server) adminUpdate(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.adminUpdateCheck(w, r)
	case http.MethodPost:
		s.adminUpdateApply(w, r)
	default:
		http.Error(w, "get or post only", http.StatusMethodNotAllowed)
	}
}

func (s *Server) adminUpdateCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	rel, err := update.Check(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, struct {
		Current   string `json:"current"`
		Latest    string `json:"latest"`
		Available bool   `json:"available"`
	}{
		Current:   version.Version,
		Latest:    rel.Tag,
		Available: rel.Newer,
	})
}

// adminUpdateApply starts the install and answers at once. A download can
// take minutes on venue Wi-Fi, longer than anyone watches a request, so the
// menu follows it on /admin/update/progress instead of holding a request open.
func (s *Server) adminUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.install.busy() {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "Already installing.")
		return
	}
	checkCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	rel, err := update.Check(checkCtx)
	cancel()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if !rel.Newer {
		fmt.Fprintf(w, "Already on %s.", version.Version)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !s.install.start(rel.Tag) {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "Already installing.")
		return
	}
	go s.runInstall(rel, filepath.Dir(exe))
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, "Installing %s.", rel.Tag)
}

func (s *Server) adminUpdateProgress(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.install.snapshot())
}

// runInstall downloads and swaps the release, then reboots or restarts onto
// it. It outlives the request that started it on purpose.
func (s *Server) runInstall(rel update.Release, dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	log.Printf("update: installing %s into %s", rel.Tag, dir)
	res, err := update.ApplyWith(ctx, rel, dir, s.install.report)
	if err != nil {
		log.Printf("update: %s failed: %v", rel.Tag, err)
		s.install.fail(err)
		return
	}
	if res.NeedsReboot {
		log.Printf("update: %s installed, rebooting", res.Version)
		s.install.finish(fmt.Sprintf("Updated to %s. Rebooting.", res.Version))
		// Long enough for the menu's next poll to show the line above.
		time.Sleep(2 * time.Second)
		rebootSoon()
		return
	}
	log.Printf("update: %s installed, restarting", res.Version)
	s.install.finish(fmt.Sprintf("Updated to %s. Restarting.", res.Version))
	time.Sleep(2 * time.Second)
	exitSoon()
}

// exitSoon lets the reply reach the browser before the process goes away. The
// launcher restarts it, which is the point.
func exitSoon() {
	time.Sleep(400 * time.Millisecond)
	os.Exit(0)
}

// rebootSoon waits for the same reason. Rebooting first closed the window
// before the reply landed, so a good install read as a failed one. A reboot
// Windows refuses still restarts the server onto the new build, so the menu
// shows the new version; the new window waits for the next reboot.
func rebootSoon() {
	time.Sleep(400 * time.Millisecond)
	if err := shutdown("/r"); err != nil {
		log.Printf("update installed, reboot failed: %v; restarting the server only", err)
	}
	os.Exit(0)
}

func touchQuit() error {
	return os.WriteFile(state.Path(quitFile), []byte("quit\n"), 0o644)
}

func previousBuild() bool {
	exe, err := os.Executable()
	return err == nil && update.Previous(filepath.Dir(exe))
}

// adminGoBack puts back the build the last update replaced and reboots onto
// it, for a release that runs but is not wanted at an event.
func (s *Server) adminGoBack(w http.ResponseWriter, r *http.Request) {
	if s.install.busy() {
		http.Error(w, "An install is running. Wait for it to finish.", http.StatusConflict)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	dir := filepath.Dir(exe)
	if !update.Previous(dir) {
		http.Error(w, "There is no previous version on this device.", http.StatusNotFound)
		return
	}
	if err := update.Rollback(dir); err != nil {
		log.Printf("go back: %v", err)
		http.Error(w, "Could not go back: "+err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("went back from %s, rebooting", version.Version)
	fmt.Fprint(w, "The previous version is back. Rebooting.")
	go rebootSoon()
}
