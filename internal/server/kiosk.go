package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/roast"
	"github.com/upgaming/roaster/internal/ui"
)

// stand is what a visitor reaches: the page, the audit behind it, and the
// receipt that comes out. Nothing here asks for the code, because nothing here
// can change the device.
func (s *Server) stand(mux *http.ServeMux) {
	mux.Handle("/assets/", http.FileServer(http.FS(ui.FS)))
	mux.Handle("/fonts/", http.FileServer(http.FS(ui.FS)))

	// The manifest is what lets a browser install this as an application with
	// its own icon and window rather than a tab.
	mux.HandleFunc("/manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		raw, _ := ui.FS.ReadFile("manifest.webmanifest")
		w.Write(raw)
	})

	mux.HandleFunc("/qr", qr)
	mux.HandleFunc("/kiosk", s.page)
	mux.HandleFunc("/api/roast", s.audit)
	mux.HandleFunc("/api/search", s.search)
	mux.HandleFunc("/receipt.bin", s.receiptBytes)
	mux.HandleFunc("/receipt/print", s.printReceipt)
	mux.HandleFunc("/receipt/printed", s.receiptPrinted)
	mux.HandleFunc("/receipt/failed", s.receiptFailed)
	mux.HandleFunc("/camera/failed", s.cameraFailed)
	mux.HandleFunc("/health", s.health)
	mux.HandleFunc("GET /media/web", s.webMedia)
	mux.HandleFunc("GET /media/{name}", s.media)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/kiosk", http.StatusFound)
	})
}

// media serves a scenario's images from the events folder's media folder.
// Only a plain file name an event may name gets through, so a request can
// never reach outside that folder.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" || !event.MediaOK(name) || strings.HasPrefix(name, "https://") {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(s.st.config().EventsDir, "media", name))
}

type kioskPage struct {
	event.Event
	Pack     roast.Pack
	Headline string
	Lede     string
	Lang     string
	TimeZone string
	Snow     bool // the page still checks the season and reduced motion
	Camera   cameraSettings
	Revision string // the page reloads when /health gives another

	// Asked is the scenario a questions stand runs; nil on any other pack.
	Asked *event.Scenario
}

// stockHeadline is the event default. It names GitHub, so a stand set to
// another social swaps in that pack's headline.
const stockHeadline = "Roast your GitHub"

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	ev := s.pick(r)
	pack := roast.PackFor(s.st.config().Pack)
	headline := ev.Kiosk.Headline
	if headline == stockHeadline {
		headline = pack.Headline
	}
	page := kioskPage{Event: ev, Pack: pack, Headline: headline, Lede: pack.Lede, Lang: "en", TimeZone: s.st.config().Zone().String(), Snow: s.st.config().Snow != "off", Camera: s.camera(), Revision: s.pageRevision()}
	if pack.Lookup == roast.LookupQuestions {
		page.Headline = pack.Headline
		page.Lede = "This event has no questions yet. Ask anyone at the stand."
		if sc, ok := ev.Scenario(s.st.config().Scenario); ok {
			page.Asked = &sc
			page.Headline, page.Lede, page.Lang = sc.Headline, sc.Lede, sc.Lang
		}
	}
	if err := s.kiosk.Execute(w, page); err != nil {
		log.Printf("kiosk: %v", err)
	}
}

// audit streams the roast as it happens. Every stage is sent the moment it
// lands, so the screen fills while the work is still going on rather than
// holding a queue in front of a spinner.
func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	req := roast.Request{
		Handle:        strings.TrimSpace(r.URL.Query().Get("handle")),
		Pack:          roast.PackFor(s.st.config().Pack).Key,
		Terminal:      s.st.config().Terminal,
		Offset:        standOffset(s.st.config().Zone()),
		ModelProvider: s.st.config().ModelProvider,
	}
	ev := s.pick(r)
	req.Event, req.EventName = ev.Code, ev.Name
	if req.Pack == roast.Questions {
		sc, ok := ev.Scenario(s.st.config().Scenario)
		answers, err := parseAnswers(r.URL.Query().Get("answers"))
		if !ok || err != nil {
			http.Error(w, "missing scenario or answers", http.StatusBadRequest)
			return
		}
		// A scenario with a pool sends only the questions this visitor drew.
		var picks []int
		if q := r.URL.Query().Get("questions"); q != "" {
			if picks, err = parseAnswers(q); err != nil {
				http.Error(w, "bad questions", http.StatusBadRequest)
				return
			}
		}
		if sc, err = sc.Draw(picks); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// The scenario's key stands in for a handle: there is no account.
		req.Handle, req.Scenario, req.Answers = sc.Key, &sc, answers
	}
	if req.Handle == "" {
		http.Error(w, "missing handle", http.StatusBadRequest)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	enc := json.NewEncoder(w)
	finished := false
	emit := func(u roast.Update) {
		// Kept before the page hears of it: the page hangs up on the finished
		// roast, and that can end the provider's call with an error.
		if u.Phase == roast.PhaseDone && u.Roast != nil && u.Roast.Code != "" {
			result := *u.Roast
			// The stand's own clock, so the receipt prints the time in the room
			// rather than the roast server's zone.
			result.At = time.Now().In(s.st.config().Zone())
			s.st.keep(result)
			finished = true
		}
		fmt.Fprint(w, "data: ")
		enc.Encode(u)
		fmt.Fprint(w, "\n")
		flusher.Flush()
	}

	provider, err := s.source()
	if err != nil {
		s.st.note("Roast source: " + err.Error())
		emit(roast.Update{Phase: roast.PhaseError, Error: errNotSetUp.Error()})
		return
	}
	if _, err := provider.Roast(r.Context(), req, emit); err != nil {
		if finished {
			log.Printf("audit: the stream ended after the roast finished: %v", err)
			return
		}
		s.st.note("Last audit: " + err.Error())
		emit(roast.Update{Phase: roast.PhaseError, Error: err.Error()})
	}
}

// search finds the people a visitor's name matches, for a pack that looks
// people up by name. The reply is always JSON, an error included, so the page
// can say what went wrong in the same place the faces would have been.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	reply := struct {
		Candidates []roast.Candidate `json:"candidates"`
		Error      string            `json:"error,omitempty"`
	}{Candidates: []roast.Candidate{}}
	defer func() { json.NewEncoder(w).Encode(reply) }()

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		reply.Error = "type a first and last name"
		return
	}
	provider, err := s.source()
	if err != nil {
		s.st.note("Roast source: " + err.Error())
		reply.Error = errNotSetUp.Error()
		return
	}
	searcher, ok := provider.(roast.Searcher)
	if !ok {
		reply.Error = "this stand cannot search by name"
		return
	}
	found, err := searcher.Search(r.Context(), roast.Search{
		Query:    query,
		Pack:     roast.PackFor(s.st.config().Pack).Key,
		Terminal: s.st.config().Terminal,
	})
	if err != nil {
		s.st.note("Last search: " + err.Error())
		reply.Error = err.Error()
		return
	}
	if found != nil {
		reply.Candidates = found
	}
}

const noSuchRoast = "This result is no longer on the stand. Start again to get a new one."

// receiptBytes hands the raw job to a page printing over Web Serial.
func (s *Server) receiptBytes(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, photoBody)
	rst, ok := s.st.recall(r.FormValue("code"))
	if !ok {
		http.Error(w, noSuchRoast, http.StatusNotFound)
		return
	}
	photo, err := readPhoto(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// rst is this request's copy: the one kept for a reprint has no photo.
	rst.Photo = photo
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(rst.Doc(s.pick(r), s.st.config().Terminal).ESCPOS(s.assets))
}

// printReceipt is the visitor's own receipt, so it is the one printing route
// with no code on it.
func (s *Server) printReceipt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, photoBody)
	rst, ok := s.st.recall(r.FormValue("code"))
	if !ok {
		http.Error(w, noSuchRoast, http.StatusNotFound)
		return
	}
	photo, err := readPhoto(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// rst is this request's copy: the one kept for a reprint has no photo.
	rst.Photo = photo
	if s.send(w, rst.Doc(s.pick(r), s.st.config().Terminal), "receipt") {
		s.printed(rst.Code)
	}
}

// receiptPrinted is the page saying it printed a receipt itself, over Web
// Serial, where the server never sees the paper come out.
func (s *Server) receiptPrinted(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	rst, ok := s.st.recall(r.FormValue("code"))
	if !ok {
		http.Error(w, noSuchRoast, http.StatusNotFound)
		return
	}
	s.printed(rst.Code)
	w.WriteHeader(http.StatusNoContent)
}

// receiptFailed is the page saying a print failed before or after it reached
// this server, so the hidden menu can say why instead of nothing.
func (s *Server) receiptFailed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if reason == "" {
		reason = "no reason given"
	}
	if n := []rune(reason); len(n) > 200 {
		reason = string(n[:200])
	}
	log.Printf("print on the stand: %s", reason)
	s.st.printFailure("On the stand: " + reason)
	w.WriteHeader(http.StatusNoContent)
}

// health is what the page and the launcher both poll to decide this is alive.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("page") {
		now := time.Now()
		s.pageSeen.Store(&now)
	}
	_, spec := s.st.printer()
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"ok":true,"uptimeSeconds":%d,"printer":%q,"printerProblem":%q,"revision":%q,"pageSeconds":%d,"event":%q,"terminal":%q}`+"\n",
		int(time.Since(s.started).Seconds()), spec, s.knownTrouble(), s.pageRevision(), s.pageSeconds(), s.st.config().Event, s.st.config().Terminal)
}

func qr(w http.ResponseWriter, r *http.Request) {
	data := r.URL.Query().Get("d")
	if data == "" {
		http.Error(w, "missing d", http.StatusBadRequest)
		return
	}
	mod := 6
	if m := r.URL.Query().Get("m"); m != "" {
		n, err := strconv.Atoi(m)
		if err != nil {
			http.Error(w, "m must be a whole number", http.StatusBadRequest)
			return
		}
		mod = min(max(n, 1), 12)
	}
	png, err := qrcode.Encode(data, qrcode.Medium, mod*37)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(png)
}

// parseAnswers reads the option picked for each question, as "0,2,1". The
// questions a visitor drew from a pool come the same way.
func parseAnswers(v string) ([]int, error) {
	if v == "" {
		return nil, fmt.Errorf("no answers")
	}
	parts := strings.Split(v, ",")
	if len(parts) > event.MaxQuestions {
		return nil, fmt.Errorf("too many answers")
	}
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

func standOffset(zone *time.Location) int {
	_, off := time.Now().In(zone).Zone()
	return off
}
