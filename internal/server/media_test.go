package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/roast"
)

func TestAStandKeepsItsOwnCopyOfAnEventsImages(t *testing.T) {
	var asked atomic.Int32
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.URL.Path == "/page.png" {
			w.Write([]byte("<html>not an image"))
			return
		}
		w.Write([]byte("GIF89a flyer"))
	}))
	dir := t.TempDir()
	raw := fmt.Sprintf(`{"code":"meetup","name":"Meetup","scenarios":[{"key":"role","lang":"en","art":{"left":"%s/page.png","flyer":"%s/flyer.gif"},
		"questions":[{"text":"Q?","options":[{"text":"a","points":{"x":1}},{"text":"b"}]}],
		"outcomes":[{"key":"x","label":"Ex","verdict":"X."}]}]}`, web.URL, web.URL)
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.EventsDir, cfg.Event, cfg.Pack, cfg.Printer, cfg.Provider = dir, "meetup", roast.Questions, "", "demo"
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json"), Pictures: filepath.Join(t.TempDir(), "pictures")})
	if err != nil {
		t.Fatal(err)
	}
	s.pictures.client = web.Client()
	h := s.Handler()
	at := func(src string) string { return "/media/web?src=" + url.QueryEscape(src) }

	if w := get(t, h, at(web.URL+"/flyer.gif")); w.Code != http.StatusOK || w.Body.String() != "GIF89a flyer" {
		t.Fatalf("got %d %q", w.Code, w.Body)
	}
	if w := get(t, h, at(web.URL+"/page.png")); w.Code != http.StatusFound {
		t.Errorf("something that is no image should not be kept, got %d", w.Code)
	}
	before := asked.Load()
	for _, src := range []string{"", web.URL + "/other.gif", "http://169.254.169.254/", "file:///etc/passwd"} {
		if w := get(t, h, at(src)); w.Code != http.StatusNotFound {
			t.Errorf("%q is in no event and should be refused, got %d", src, w.Code)
		}
	}
	if asked.Load() != before {
		t.Errorf("a refused address was fetched")
	}

	web.Close()
	w := get(t, h, at(web.URL+"/flyer.gif"))
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/gif") {
		t.Errorf("with the internet gone the copy should still show, got %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}
