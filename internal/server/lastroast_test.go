package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/roast"
)

// hangsUp is the roast service as the stand meets it: the page closes the
// stream on the finished roast, which cancels the request that carried it.
type hangsUp struct{}

func (hangsUp) Roast(_ context.Context, req roast.Request, emit func(roast.Update)) (roast.Roast, error) {
	r := roast.Sample(req.Handle)
	r.Code = "abc12"
	emit(roast.Update{Phase: roast.PhaseDone, Roast: &r})
	return roast.Roast{}, context.Canceled
}

func stationAt(t *testing.T, path string, p roast.Provider) *Server {
	t.Helper()
	cfg := config.Defaults()
	cfg.EventsDir, cfg.AdminPIN, cfg.Printer = "", "1379", ""
	s, err := New(Options{Config: cfg, Saved: cfg, Path: path, Provider: p})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAResultOnScreenPrintsWhenThePageHangsUpFirst(t *testing.T) {
	s := stationAt(t, filepath.Join(t.TempDir(), "roaster.json"), hangsUp{})
	h := s.Handler()

	if body := get(t, h, "/api/roast?handle=octocat").Body.String(); strings.Contains(body, `"phase":"error"`) {
		t.Errorf("a finished roast should not end in an error, got %s", body)
	}
	if w := get(t, h, "/receipt.bin?code=abc12"); w.Code != http.StatusOK {
		t.Errorf("the receipt should print, got %d %s", w.Code, w.Body)
	}
	if _, last, _ := s.st.stats(); last != "" {
		t.Errorf("the menu should show no error, got %q", last)
	}
}

func TestTheLastReceiptPrintsAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roaster.json")
	before := stationAt(t, path, stub{}).Handler()
	get(t, before, "/api/roast?handle=octocat")
	want := get(t, before, "/receipt.bin?code=abc12").Body.String()

	after := stationAt(t, path, stub{}).Handler()
	r := httptest.NewRequest(http.MethodGet, "/admin/state", nil)
	r.Header.Set("X-Admin-Pin", "1379")
	w := httptest.NewRecorder()
	after.ServeHTTP(w, r)
	var state struct {
		LastCode string `json:"lastCode"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.LastCode != "abc12" {
		t.Fatalf("the menu should know the last receipt, got %q", state.LastCode)
	}
	if got := get(t, after, "/receipt.bin?code="+state.LastCode); got.Code != http.StatusOK || got.Body.String() != want {
		t.Errorf("the same receipt should print after a restart, got %d", got.Code)
	}
}

func TestADamagedLastReceiptDoesNotStopTheStand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roaster.json")
	if err := os.WriteFile(lastRoastPath(path), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, last := stationAt(t, path, stub{}).st.stats(); last != nil {
		t.Errorf("a damaged file holds no receipt, got %+v", last)
	}
}

// Every result gets the next number, a restart included, and a reprint keeps it.
func TestTicketsAreNumberedInOrderAcrossARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roaster.json")
	st := stationAt(t, path, stub{}).st
	st.keep(roast.Roast{Code: "one"})
	st.keep(roast.Roast{Code: "two"})

	st = stationAt(t, path, stub{}).st
	st.keep(roast.Roast{Code: "three"})
	for code, want := range map[string]int{"two": 2, "three": 3} {
		if r, ok := st.recall(code); !ok || r.Number != want {
			t.Errorf("ticket %s is number %d, want %d", code, r.Number, want)
		}
	}
}
