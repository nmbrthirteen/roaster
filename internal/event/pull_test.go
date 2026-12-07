package event

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodEvent = `{"code":"meetup","name":"Meetup","scenarios":[{"key":"role",
	"questions":[{"text":"Q","options":[{"text":"a","points":{"x":1}},{"text":"b"}]}],
	"outcomes":[{"key":"x","label":"X","verdict":"V"}]}]}`

// repo serves a GitHub contents listing and the files it names.
func repo(t *testing.T, files map[string]string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/list" {
			var list []map[string]string
			for name := range files {
				list = append(list, map[string]string{"name": name, "type": "file", "download_url": srv.URL + "/raw/" + name})
			}
			list = append(list, map[string]string{"name": "notes", "type": "dir"})
			json.NewEncoder(w).Encode(list)
			return
		}
		body, ok := files[strings.TrimPrefix(r.URL.Path, "/raw/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAPullSavesWhatRunsAndKeepsTheStandsCopyOfTheRest(t *testing.T) {
	dir := t.TempDir()
	// The stand's working copy, which a broken file in the repo must not replace.
	os.WriteFile(filepath.Join(dir, "summit.json"), []byte(`{"code":"summit","name":"Old but working"}`), 0o644)

	srv := repo(t, map[string]string{
		"meetup.json":   goodEvent,
		"summit.json":   `{"code":"summit","scenarios":[{"key":"broken","questions":[]}]}`,
		"notes.json":    `not json`,
		"Bad Name.json": goodEvent,
	})
	got, err := Pull(context.Background(), srv.Client(), srv.URL+"/list", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Saved) != 1 || got.Saved[0] != "meetup.json" || len(got.Skipped) != 3 {
		t.Fatalf("want meetup saved and three skipped, got %+v", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "summit.json")); !strings.Contains(string(raw), "Old but working") {
		t.Errorf("a broken file must not replace the stand's copy, got %s", raw)
	}
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ev, ok := set.Get("meetup"); !ok || len(ev.Scenarios) != 1 {
		t.Errorf("the pulled event should load with its scenario, got %+v", ev)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".pull-*")); len(leftovers) != 0 {
		t.Errorf("no temporary files should be left, got %v", leftovers)
	}
}

func TestAPullThatCannotListChangesNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()
	if _, err := Pull(context.Background(), srv.Client(), srv.URL, t.TempDir()); err == nil {
		t.Errorf("a refused listing should be an error")
	}
	if _, err := Pull(context.Background(), srv.Client(), srv.URL, ""); err == nil {
		t.Errorf("a stand with no events folder should be told so")
	}
}
