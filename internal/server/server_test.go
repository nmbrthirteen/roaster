package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/linkedin"
	"github.com/upgaming/roaster/internal/roast"
)

// stub answers instantly, so these tests are about the routes rather than about
// how long an audit takes.
type stub struct{}

func (stub) Roast(ctx context.Context, req roast.Request, emit func(roast.Update)) (roast.Roast, error) {
	emit(roast.Update{Phase: roast.PhaseFetch, Label: "Reading public commits"})
	r := roast.Sample(req.Handle)
	r.Code = "abc12"
	emit(roast.Update{Phase: roast.PhaseDone, Roast: &r})
	return r, nil
}

func testServer(t *testing.T) http.Handler {
	t.Helper()
	return testStation(t).Handler()
}

func testStation(t *testing.T) *Server {
	t.Helper()

	cfg := config.Defaults()
	cfg.EventsDir = ""    // the events compiled into the binary
	cfg.AdminPIN = "1379" // the code these tests type
	cfg.Printer = ""      // no hardware to open

	s, err := New(Options{
		Config:   cfg,
		Saved:    cfg,
		Path:     filepath.Join(t.TempDir(), "roaster.json"),
		Provider: stub{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestTheStandAnswers(t *testing.T) {
	h := testServer(t)

	if w := get(t, h, "/health"); w.Code != http.StatusOK {
		t.Errorf("/health is what the launcher polls, got %d", w.Code)
	} else {
		var health struct{ OK bool }
		if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || !health.OK {
			t.Errorf("/health should say it is ok, got %q", w.Body.String())
		}
	}

	w := get(t, h, "/kiosk")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<!doctype html>") {
		t.Errorf("/kiosk should render the page, got %d", w.Code)
	}

	_, boot, _ := strings.Cut(w.Body.String(), `<script type="application/json" id="boot">`)
	boot, _, _ = strings.Cut(boot, "</script>")
	var settings struct {
		Pack      roast.Pack `json:"pack"`
		ShareBase string     `json:"shareBase"`
		TimeZone  string     `json:"timeZone"`
	}
	if err := json.Unmarshal([]byte(boot), &settings); err != nil || settings.Pack.Key == "" || len(settings.Pack.Waiting) == 0 || settings.TimeZone == "" {
		t.Errorf("the kiosk settings should arrive as JSON, got %v from %q", err, boot)
	}

	if w := get(t, h, "/"); w.Code != http.StatusFound || w.Header().Get("Location") != "/kiosk" {
		t.Errorf("the root should land on the kiosk, got %d to %q", w.Code, w.Header().Get("Location"))
	}

	if w := get(t, h, "/preview"); w.Code != http.StatusOK {
		t.Errorf("/preview is the designer, got %d", w.Code)
	}
}

// An audit has to reach the page as it happens, and what it produces has to be
// printable afterwards without sending the document back and forth.
func TestAnAuditStreamsAndLeavesSomethingToPrint(t *testing.T) {
	h := testServer(t)

	w := get(t, h, "/api/roast?handle=nmbrthirteen")
	if w.Code != http.StatusOK {
		t.Fatalf("the audit should stream, got %d", w.Code)
	}
	if got := w.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("the page reads this as events, got %q", got)
	}
	for _, phase := range []string{roast.PhaseFetch, roast.PhaseDone} {
		if !strings.Contains(w.Body.String(), `"phase":"`+phase+`"`) {
			t.Errorf("the stream is missing the %s phase", phase)
		}
	}

	if w := get(t, h, "/receipt.bin?code=abc12"); w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Errorf("the finished roast should be printable, got %d and %d bytes", w.Code, w.Body.Len())
	}
	if w := get(t, h, "/receipt.bin?code=nosuch"); w.Code != http.StatusNotFound {
		t.Errorf("a roast nobody ran should be a 404, got %d", w.Code)
	}
}

func TestTheCodeGuardsEverythingThatChangesTheDevice(t *testing.T) {
	h := testServer(t)

	guarded := []string{
		"/admin/check", "/admin/state", "/admin/settings", "/admin/reprint", "/admin/reboot",
		"/printer", "/print", "/print/test", "/print/photo", "/event", "/events", "/admin/update/back",
	}
	for _, path := range guarded {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s answered %d without the code", path, w.Code)
		}
	}

	// The visitor's own receipt is the one printing route with no code on it.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/receipt/print", nil))
	if w.Code == http.StatusForbidden {
		t.Errorf("a visitor printing their own receipt should not need the code")
	}
}

func TestTheMenuOpensWithTheCode(t *testing.T) {
	h := testServer(t)

	req := httptest.NewRequest(http.MethodGet, "/admin/state", nil)
	req.Header.Set("X-Admin-Pin", "1379")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("the menu should open with the code, got %d", w.Code)
	}
	var state adminState
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatalf("the menu reads this as JSON: %v", err)
	}
	if state.Terminal != config.Defaults().Terminal {
		t.Errorf("the menu should report the terminal, got %q", state.Terminal)
	}
	if len(state.Events) == 0 {
		t.Errorf("the menu should list the events it can switch to")
	}
}

func TestCheckingForUpdatesNeedsTheCode(t *testing.T) {
	h := testServer(t)

	if w := get(t, h, "/admin/update"); w.Code != http.StatusForbidden {
		t.Errorf("/admin/update without the code should be forbidden, got %d", w.Code)
	}
}

// A settings route that only takes POST must say so rather than half-working.
func TestChangingSettingsIsAPost(t *testing.T) {
	h := testServer(t)

	req := httptest.NewRequest(http.MethodGet, "/printer", nil)
	req.Header.Set("X-Admin-Pin", "1379")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a GET should be turned away, got %d", w.Code)
	}
}

func TestWrongCodesLockTheGuardOut(t *testing.T) {
	s := testStation(t)
	h := s.Handler()
	clock := time.Now()
	s.now = func() time.Time { return clock }

	try := func(code string) int {
		req := httptest.NewRequest(http.MethodGet, "/admin/check", nil)
		req.Header.Set("X-Admin-Pin", code)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}

	for i := 0; i < pinAttempts; i++ {
		if got := try("0000"); got != http.StatusForbidden {
			t.Fatalf("wrong code %d answered %d", i+1, got)
		}
	}
	if got := try("1379"); got != http.StatusTooManyRequests {
		t.Errorf("the right code during a lockout answered %d, want 429", got)
	}

	clock = clock.Add(pinLockout + time.Second)
	if got := try("1379"); got != http.StatusNoContent {
		t.Errorf("the right code after the lockout answered %d, want 204", got)
	}
}

func TestAServiceAddressNeedsHTTPSOffTheMachine(t *testing.T) {
	s := testStation(t).st
	for _, v := range []string{"https://roast.example.com/roast", "http://localhost:8080/roast", "http://127.0.0.1:8080/roast"} {
		if err := s.setRemoteURL(v); err != nil {
			t.Errorf("%s refused: %v", v, err)
		}
	}
	for _, v := range []string{"http://roast.example.com/roast", "ftp://localhost/roast", "roast.example.com"} {
		if err := s.setRemoteURL(v); err == nil {
			t.Errorf("%s accepted", v)
		}
	}
}

func TestTheStandSearchesWhenItsPackLooksPeopleUp(t *testing.T) {
	s := testStation(t)
	s.provider = roast.Router{roast.LinkedIn: linkedin.Audit{Source: linkedin.Demo{}}}
	if err := s.st.setPack(roast.LinkedIn); err != nil {
		t.Fatal(err)
	}

	var reply struct {
		Candidates []roast.Candidate `json:"candidates"`
		Error      string            `json:"error"`
	}
	res := get(t, s.Handler(), "/api/search?q=Jordan+Sample")
	if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Error != "" || len(reply.Candidates) == 0 || reply.Candidates[0].Name != "Jordan Sample" {
		t.Errorf("got %+v", reply)
	}

	page := get(t, s.Handler(), "/kiosk").Body.String()
	if !strings.Contains(page, "Enter your first and last name") || strings.Contains(page, "Enter your GitHub username") {
		t.Errorf("the entry screen should ask for a name when the stand roasts LinkedIn")
	}
}

func TestASearchOnAHandlePackIsRefusedInWords(t *testing.T) {
	var reply struct {
		Error string `json:"error"`
	}
	res := get(t, testServer(t), "/api/search?q=Jordan+Sample")
	json.Unmarshal(res.Body.Bytes(), &reply)
	if reply.Error == "" {
		t.Errorf("a GitHub stand cannot search by name, and should say so")
	}
}

// A questions stand asks its event's scenario and prints what the answers earn.
func TestAQuestionsStandAsksTheEventsScenario(t *testing.T) {
	dir := t.TempDir()
	raw := `{"code":"meetup","name":"Meetup","scenarios":[{"key":"role","name":"როლი","lang":"ka","headline":"რომელი როლი?","start":"დაწყება",
		"questions":[{"text":"როგორ იწყებ?","options":[{"text":"კოდით","points":{"b":1}},{"text":"ესკიზით","points":{"f":1}}]}],
		"outcomes":[{"key":"b","label":"ბექენდი","verdict":"ეკრანს მიღმა."},{"key":"f","label":"ფრონტენდი","verdict":"ეკრანზე."}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.EventsDir, cfg.Event, cfg.Pack, cfg.Printer, cfg.Provider = dir, "meetup", roast.Questions, "", "demo"
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json")})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	page := get(t, h, "/kiosk").Body.String()
	for _, want := range []string{`<html lang="ka">`, "რომელი როლი?", `id="begin"`, "დაწყება", `"asked":`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page should carry %q", want)
		}
	}

	w := get(t, h, "/api/roast?answers=1")
	if !strings.Contains(w.Body.String(), `"phase":"done"`) || !strings.Contains(w.Body.String(), "ფრონტენდი") {
		t.Fatalf("the answers should come back as a result, got %s", w.Body.String())
	}
	_, done, _ := strings.Cut(w.Body.String(), `"phase":"done","roast":`)
	var r struct{ Code string }
	json.NewDecoder(strings.NewReader(done)).Decode(&r)
	if w := get(t, h, "/receipt.bin?code="+r.Code); w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Errorf("the result should be printable, got %d", w.Code)
	}

	for _, bad := range []string{"/api/roast", "/api/roast?answers=7", "/api/roast?answers=x"} {
		if w := get(t, h, bad); w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"phase":"error"`) {
			t.Errorf("%s should be refused, got %d %s", bad, w.Code, w.Body.String())
		}
	}
}

// A scenario with a pool scores the questions the visitor drew, in the order
// they were shown, and refuses picks that do not fit the pool.
func TestAPoolStandScoresTheQuestionsTheVisitorDrew(t *testing.T) {
	dir := t.TempDir()
	raw := `{"code":"meetup","name":"Meetup","scenarios":[{"key":"pool","lang":"en","ask":2,
		"questions":[
			{"text":"One?","options":[{"text":"a","points":{"x":1}},{"text":"b","points":{"y":1}}]},
			{"text":"Two?","options":[{"text":"a","points":{"x":1}},{"text":"b","points":{"y":1}}]},
			{"text":"Three?","options":[{"text":"a","points":{"x":5}},{"text":"b","points":{"y":5}}]}],
		"outcomes":[{"key":"x","label":"Ex","verdict":"X."},{"key":"y","label":"Why","verdict":"Y."}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.EventsDir, cfg.Event, cfg.Pack, cfg.Printer, cfg.Provider = dir, "meetup", roast.Questions, "", "demo"
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json")})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	// Three? weighs 5, so its answer decides the outcome only if the draw
	// put it first.
	w := get(t, h, "/api/roast?questions=2,0&answers=1,0")
	body := w.Body.String()
	if !strings.Contains(body, `"phase":"done"`) || !strings.Contains(body, `"Why"`) || !strings.Contains(body, "Three?") {
		t.Fatalf("the drawn answers should land on Why and list Three?, got %s", body)
	}
	if strings.Contains(body, "Two?") {
		t.Errorf("a question the visitor never saw is on the result: %s", body)
	}

	for _, bad := range []string{
		"/api/roast?answers=0,0",
		"/api/roast?questions=0&answers=0",
		"/api/roast?questions=1,1&answers=0,0",
		"/api/roast?questions=0,3&answers=0,0",
		"/api/roast?questions=x,1&answers=0,0",
	} {
		if w := get(t, h, bad); w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"phase":"error"`) {
			t.Errorf("%s should be refused, got %d %s", bad, w.Code, w.Body.String())
		}
	}
}

// Snow is on until the hidden menu turns it off, and the switch sticks.
func TestTheMenuTurnsTheSnowOff(t *testing.T) {
	h := testServer(t)
	if !strings.Contains(get(t, h, "/kiosk").Body.String(), `<canvas id="snow"`) {
		t.Fatalf("a new stand should draw the snow canvas")
	}

	for _, v := range []string{"blizzard", "off"} {
		req := httptest.NewRequest(http.MethodPost, "/admin/settings", strings.NewReader("snow="+v))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Admin-Pin", "1379")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if want := map[string]int{"blizzard": http.StatusBadRequest, "off": http.StatusOK}[v]; w.Code != want {
			t.Errorf("snow=%s: got %d, want %d", v, w.Code, want)
		}
	}
	if strings.Contains(get(t, h, "/kiosk").Body.String(), `<canvas id="snow"`) {
		t.Errorf("the snow should be gone once the menu turns it off")
	}
}

// Refresh events brings a new event and its questions onto a running stand.
func TestRefreshEventsPullsNewQuestionsOntoTheStand(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list" {
			fmt.Fprintf(w, `[{"name":"meetup.json","type":"file","download_url":"%s/raw"}]`, srv.URL)
			return
		}
		fmt.Fprint(w, `{"code":"meetup","name":"Meetup","scenarios":[{"key":"role",
			"questions":[{"text":"Q","options":[{"text":"a","points":{"x":1}},{"text":"b"}]}],
			"outcomes":[{"key":"x","label":"X","verdict":"V"}]}]}`)
	}))
	defer srv.Close()

	cfg := config.Defaults()
	cfg.EventsDir, cfg.AdminPIN, cfg.Printer = t.TempDir(), "1379", ""
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json"), Provider: stub{}, Events: srv.URL + "/list"})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	req := httptest.NewRequest(http.MethodPost, "/admin/events/pull", nil)
	req.Header.Set("X-Admin-Pin", "1379")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Downloaded 1 event file.") {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	if ev, ok := s.st.eventSet().Get("meetup"); !ok || len(ev.Scenarios) != 1 {
		t.Errorf("the stand should run the pulled event at once, got %+v", ev)
	}
}

// A print that fails on the page, before or after reaching the server, still
// shows its reason in the hidden menu.
func TestAPrintFailedOnThePageReachesTheMenu(t *testing.T) {
	s := testStation(t)
	h := s.Handler()
	req := httptest.NewRequest(http.MethodPost, "/receipt/failed", strings.NewReader("reason=AbortSignal.timeout is not a function"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("got %d", w.Code)
	}
	_, last, _ := s.st.stats()
	if !strings.Contains(last, "AbortSignal.timeout is not a function") || !s.st.lastPrintFailed() {
		t.Errorf("the menu should show the page's reason, got %q", last)
	}
}

// One question from each category, in category order, scored by level.
func TestACategoryStandDrawsOnePerCategoryAndScoresByLevel(t *testing.T) {
	dir := t.TempDir()
	raw := `{"code":"meetup","name":"Meetup","scenarios":[{"key":"levels","lang":"en","ask":2,
		"questions":[
			{"text":"Ideas one?","category":"ideas","options":[{"text":"safe"},{"text":"wild","score":2}]},
			{"text":"Ideas two?","category":"ideas","options":[{"text":"safe"},{"text":"wild","score":2}]},
			{"text":"Nerve one?","category":"nerve","options":[{"text":"safe"},{"text":"wild","score":2}]}],
		"levels":[{"max":1,"outcomes":["calm"]},{"max":4,"outcomes":["wild"]}],
		"outcomes":[{"key":"calm","label":"Calm","verdict":"C."},{"key":"wild","label":"Wild","verdict":"W.","comment":"Told you."}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "media", "wild.gif"), []byte("GIF89a"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.EventsDir, cfg.Event, cfg.Pack, cfg.Printer, cfg.Provider = dir, "meetup", roast.Questions, "", "demo"
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json")})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	body := get(t, h, "/api/roast?questions=1,2&answers=1,1").Body.String()
	if !strings.Contains(body, `"Wild"`) || !strings.Contains(body, `"outcome":"wild"`) || !strings.Contains(body, `"comment":"Told you."`) {
		t.Fatalf("two wild answers score 4 and land on Wild with its comment, got %s", body)
	}
	if body := get(t, h, "/api/roast?questions=0,2&answers=0,0").Body.String(); !strings.Contains(body, `"Calm"`) {
		t.Errorf("two safe answers score 0 and land on Calm, got %s", body)
	}
	for _, bad := range []string{
		"/api/roast?questions=0,1&answers=0,0", // two from one category
		"/api/roast?questions=2,0&answers=0,0", // categories out of order
	} {
		if w := get(t, h, bad); w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"phase":"error"`) {
			t.Errorf("%s should be refused, got %d %s", bad, w.Code, w.Body.String())
		}
	}

	if w := get(t, h, "/media/wild.gif"); w.Code != http.StatusOK || w.Body.String() != "GIF89a" {
		t.Errorf("a media file should be served, got %d", w.Code)
	}
	for _, bad := range []string{"/media/..%2Fmeetup.json", "/media/meetup.json", "/media/Wild.GIF"} {
		if w := get(t, h, bad); w.Code != http.StatusNotFound {
			t.Errorf("%s should not be served, got %d", bad, w.Code)
		}
	}
}
