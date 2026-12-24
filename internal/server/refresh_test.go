package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// repo plays GitHub: it fails the first few requests, then lists one event.
func repo(t *testing.T, fails int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	var web *httptest.Server
	web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/party.json" {
			fmt.Fprint(w, `{"code":"party","name":"Party","kiosk":{"headline":"New headline"}}`)
			return
		}
		if asked.Add(1) <= fails {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		fmt.Fprintf(w, `[{"name":"party.json","type":"file","download_url":"%s/party.json"}]`, web.URL)
	}))
	t.Cleanup(web.Close)
	return web, &asked
}

type healthSays struct {
	Revision    string `json:"revision"`
	PageSeconds int    `json:"pageSeconds"`
}

func healthOf(t *testing.T, s *Server, path string) healthSays {
	t.Helper()
	var h healthSays
	body := get(t, s.Handler(), path).Body.String()
	if err := json.Unmarshal([]byte(body), &h); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return h
}

func TestAnUpdateBringsItsEventsOnce(t *testing.T) {
	web, asked := repo(t, 2)
	s := testStation(t)
	s.events = web.URL
	s.st.setEventsDir(t.TempDir())
	marker := filepath.Join(t.TempDir(), "events-version")
	before := healthOf(t, s, "/health").Revision

	s.refreshAfterUpdate(t.Context(), "v2.0.0", marker, time.Millisecond)
	if n := asked.Load(); n != 3 {
		t.Errorf("asked %d times, want to go on until the third works", n)
	}
	if _, ok := s.st.eventSet().Get("party"); !ok {
		t.Errorf("the new event is not in use")
	}
	after := healthOf(t, s, "/health").Revision
	if after == before || !strings.Contains(get(t, s.Handler(), "/kiosk?event=party").Body.String(), after) {
		t.Errorf("revision %s to %s: the page has to learn it is out of date, and the new one that it is not", before, after)
	}

	s.refreshAfterUpdate(t.Context(), "v2.0.0", marker, time.Millisecond)
	if n := asked.Load(); n != 3 {
		t.Errorf("a restart of the same version downloaded again")
	}
	s.refreshAfterUpdate(t.Context(), "v2.0.1", marker, time.Millisecond)
	if n := asked.Load(); n != 4 {
		t.Errorf("the next version did not download")
	}
}

func TestADevelopmentBuildLeavesEventsAlone(t *testing.T) {
	web, asked := repo(t, 0)
	s := testStation(t)
	s.events = web.URL
	s.st.setEventsDir(t.TempDir())
	marker := filepath.Join(t.TempDir(), "events-version")
	s.refreshAfterUpdate(t.Context(), "dev", marker, time.Millisecond)
	if _, err := os.Stat(marker); asked.Load() != 0 || err == nil {
		t.Errorf("a build from source must not replace the files being worked on")
	}
}

func TestHealthTellsWhenThePageWasLastHeard(t *testing.T) {
	s := testStation(t)
	if got := healthOf(t, s, "/health").PageSeconds; got != -1 {
		t.Errorf("pageSeconds = %d before any page, want -1", got)
	}
	healthOf(t, s, "/health?page=1")
	if got := healthOf(t, s, "/health").PageSeconds; got != 0 {
		t.Errorf("pageSeconds = %d right after the page asked", got)
	}
}
