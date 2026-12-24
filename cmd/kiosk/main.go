// Command kiosk is the stand. It is a Windows application that owns the screen
// and draws the kiosk page in its own window, so there is no browser to close,
// no address bar to reach and one icon to open.
//
// It also starts the server it shows and keeps it running, which is why this is
// the only thing anyone has to launch.
//
// A printer is reached through the server's own transports. Newer WebView2
// runtimes also offer Web Serial and older ones do not, so the page feature
// detects it and uses it only after someone presses Connect printer in the
// hidden menu.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/netconf"
	"github.com/upgaming/roaster/internal/state"
	"github.com/upgaming/roaster/internal/update"
	"github.com/upgaming/roaster/internal/version"
)

const (
	restartDelay = 3 * time.Second

	// A server that dies this fast died on startup, and it will do it again.
	briefRun = 15 * time.Second

	// Written by the server when an operator leaves through the hidden menu.
	quitFile = ".quit"

	// watchedEnv tells a window that watch opens it again whenever it closes.
	watchedEnv = "ROASTER_WATCHED"
	// reopenedEnv tells a window that the one before it is still closing.
	reopenedEnv = "ROASTER_REOPENED"
)

// session is what the window is asked to show.
type session struct {
	url   string
	title string

	// window opens with a title bar, at a size someone can work in. The stand
	// fills the screen instead.
	window bool

	// shell means Windows starts this instead of the desktop, so leaving has to
	// put the desktop back.
	shell bool

	stop <-chan struct{}
}

func main() {
	configPath := flag.String("config", "roaster.json", "settings file, read for kioskUrl")
	rawURL := flag.String("url", "", "address to open, overriding the settings file")
	preview := flag.Bool("preview", false, "open the receipt designer instead of the stand")
	window := flag.Bool("window", false, "open with a title bar instead of filling the screen")
	shell := flag.Bool("shell", false, "this is running as the Windows shell, so leaving starts the desktop")
	watched := flag.Bool("watch", false, "keep the window open: start it again whenever it closes")
	flag.Parse()

	logTo("kiosk.log")
	netconf.RetryDropped()
	if *watched {
		watch(withoutWatch(os.Args[1:]))
		return
	}

	page, title := "/kiosk", "Roaster"
	if *preview {
		// The designer is worked in rather than walked up to.
		page, title, *window = "/preview", "Roaster receipt designer", true
	}

	target := *rawURL
	if target == "" {
		target = at(readURL(*configPath), page)
	}
	log.Printf("target %s", target)

	stop := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		log.Printf("shutting down")
		close(stop)
	}()

	// The window opens before the server answers on purpose. Waiting first would
	// leave a locked screen black for as long as the wait, and the window has a
	// page of its own to show meanwhile.
	if err := serve(target, stop); err != nil {
		fail("%v", err)
	}

	// Closing the app is a decision an operator makes in the hidden menu, so a
	// leftover marker from last time must not end this run early.
	clearQuit()

	if err := show(session{
		url:    target,
		title:  title,
		window: *window,
		shell:  *shell,
		stop:   stop,
	}); err != nil {
		fail("%v", err)
	}
}

// serve makes the app answer and keeps it answering. A server someone else is
// already running is left alone, and a remote address has nothing to start.
//
// Only an address that cannot be parsed stops the stand here. Everything else
// is something that may yet come good: a server still booting, venue wifi that
// is not up. The window opens and waits rather than quitting on a locked device
// with nobody in front of it.
func serve(target string, stop <-chan struct{}) error {
	u, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("%q is not a valid address: %w", target, err)
	}
	if alive(health(target), time.Second) {
		log.Printf("server already running")
		if server, err := serverPath(); err == nil && isLoopback(u.Hostname()) {
			go adopt(server, health(target), stop, 2*time.Second)
		}
		return nil
	}
	if !isLoopback(u.Hostname()) {
		log.Printf("%s is not answering yet; waiting for it", target)
		return nil
	}

	server, err := serverPath()
	if err != nil {
		log.Printf("%v; waiting for something else to answer on %s", err, target)
		return nil
	}
	go supervise(server, stop)
	return nil
}

func supervise(server string, stop <-chan struct{}) {
	name := filepath.Base(server)
	dir := filepath.Dir(mustExe())
	brief := 0

	for {
		log.Printf("starting %s", name)
		// Read before the run: the run that ends by installing an update lasts
		// long, and must not vouch for the build it just put in place.
		trial := update.Pending(dir)
		started := time.Now()
		run(server, nil)
		lasted := time.Since(started)

		// A server that dies on startup will do it again, so the retry slows
		// down. It never stops: a stand has to come back by itself from a
		// failure nobody is standing there to fix.
		wait := restartDelay
		if lasted < briefRun {
			brief++
		} else {
			brief = 0
			if trial {
				// It ran long enough to trust; the launcher stops watching for
				// a reason to put the previous build back.
				update.Settle(dir)
			}
		}

		if askedToQuit() {
			return
		}

		// Three quick deaths in a row on a build an update just installed means
		// that build cannot run here. Nobody is standing at a locked stand to
		// undo it, so the launcher does.
		if brief >= 3 && trial {
			log.Printf("%s would not stay up after an update; rolling it back", name)
			if err := update.Rollback(dir); err != nil {
				log.Printf("rollback: %v", err)
			}
			brief = 0
			continue
		}
		if brief > 3 {
			wait = time.Minute
		}

		log.Printf("%s exited after %s, starting it again in %s",
			name, lasted.Round(time.Second), wait)
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
	}
}

// watch keeps the stand's window open. A restricted kiosk starts one program
// at sign-in and never again, so a crash would otherwise leave an empty screen
// until someone restarts the device. Only a close asked for in the hidden menu
// ends it.
func watch(args []string) {
	self := mustExe()
	wait := restartDelay
	for {
		started := time.Now()
		window := exec.Command(self, args...)
		window.Env = append(os.Environ(), watchedEnv+"=1")
		if err := window.Run(); err != nil {
			log.Printf("window: %v", err)
		}
		if askedToQuit() {
			log.Printf("window closed from the menu; not opening it again")
			return
		}
		lasted := time.Since(started)
		// A window that dies on opening will do it again, so the retry slows
		// down, but never stops.
		if lasted < briefRun {
			wait = min(wait*2, time.Minute)
		} else {
			wait = restartDelay
		}
		log.Printf("window closed after %s, opening it again in %s", lasted.Round(time.Second), wait)
		time.Sleep(wait)
	}
}

func withoutWatch(args []string) []string {
	var out []string
	for _, a := range args {
		if a != "-watch" && a != "--watch" && a != "-watch=true" && a != "--watch=true" {
			out = append(out, a)
		}
	}
	return out
}

func quitPath() string { return state.Path(quitFile) }

func askedToQuit() bool {
	_, err := os.Stat(quitPath())
	return err == nil
}

func clearQuit() { _ = os.Remove(quitPath()) }

func run(name string, args []string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = filepath.Dir(name)
	quiet(cmd)
	if err := cmd.Run(); err != nil {
		log.Printf("%s: %v", filepath.Base(name), err)
	}
}

// at pins the path. The stand must land on the kiosk whatever a stale settings
// file says, and the designer is only ever reached on purpose.
func at(target, page string) string {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return target
	}
	u.Path, u.RawQuery, u.Fragment = page, "", ""
	return u.String()
}

// sameOrigin compares what the browser compares: scheme, host and port.
func sameOrigin(a, b string) bool {
	x, err := url.Parse(a)
	if err != nil || x.Host == "" {
		return false
	}
	y, err := url.Parse(b)
	return err == nil && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

func health(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/health"
}

func readURL(path string) string {
	state.Seed(path)
	path = state.Resolve(path)

	cfg, err := config.Load(path)
	if err != nil {
		fail("could not read %s: %v", path, err)
	}
	return cfg.KioskURL
}

func alive(health string, timeout time.Duration) bool {
	if health == "" {
		return false
	}
	client := http.Client{Timeout: timeout}
	res, err := client.Get(health)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func isLoopback(host string) bool {
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func serverPath() (string, error) {
	name := "roaster"
	if runtime.GOOS == "windows" {
		name = "roaster.exe"
	}
	p := filepath.Join(filepath.Dir(mustExe()), name)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%s is not beside the launcher", name)
	}
	return p, nil
}

func mustExe() string {
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("could not locate the launcher: %v", err)
	}
	return exe
}

// logTo writes to the folder the app keeps its state in, because an application
// started by double click has no console anyone will read.
func logTo(name string) {
	path := state.Path(name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(f)
	log.Printf("--- kiosk %s starting, %s/%s ---", version.Version, runtime.GOOS, runtime.GOARCH)
	log.Printf("state: %s", state.Dir())
}

func fail(format string, args ...any) {
	log.Printf(format, args...)
	os.Exit(1)
}
