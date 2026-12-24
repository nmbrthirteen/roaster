package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/upgaming/roaster/internal/event"
	"github.com/upgaming/roaster/internal/state"
)

const (
	refreshAgain = time.Minute
	refreshMost  = 10 * time.Minute
)

// pullEvents downloads the event files and shows them. The start screen reloads
// itself when it sees the new revision.
func (s *Server) pullEvents(ctx context.Context) (event.Pulled, error) {
	source := s.events
	if source == "" {
		source = event.Source
	}
	dir := state.Resolve(s.st.config().EventsDir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	got, err := event.Pull(ctx, &http.Client{Timeout: 15 * time.Second}, source, dir)
	if err != nil {
		return got, err
	}
	s.st.setEventsDir(dir)
	if err := s.st.reloadEvents(); err != nil {
		return got, err
	}
	s.revision.Add(1)
	return got, nil
}

// RefreshAfterUpdate downloads the event files once for each version the stand
// runs, so an update brings its questions and pictures along. The version last
// refreshed for is kept in marker. A venue's internet can come up long after
// the stand, so it keeps trying until it gets through.
func (s *Server) RefreshAfterUpdate(ctx context.Context, version, marker string) {
	s.refreshAfterUpdate(ctx, version, marker, refreshAgain)
}

func (s *Server) refreshAfterUpdate(ctx context.Context, version, marker string, again time.Duration) {
	if version == "dev" || s.st.config().EventsDir == "" {
		return
	}
	// Unreadable is the same as never written: refresh.
	if raw, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(raw)) == version {
		return
	}
	for {
		got, err := s.pullEvents(ctx)
		if err == nil {
			log.Printf("events refreshed for %s: %d files", version, len(got.Saved))
			for _, skip := range got.Skipped {
				log.Printf("events: skipped %s", skip)
			}
			if err := os.WriteFile(marker, []byte(version+"\n"), 0o644); err != nil {
				log.Printf("events: %v (they refresh again at the next start)", err)
			}
			return
		}
		log.Printf("events: could not refresh for %s, trying again in %s: %v", version, again, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(again):
		}
		again = min(again*2, refreshMost)
	}
}

// pageRevision changes when the page on screen is out of date: the server
// started again, or the events changed.
func (s *Server) pageRevision() string { return strconv.FormatInt(s.revision.Load(), 10) }

// pageSeconds is how long ago the stand's page last asked for /health, and -1
// when it never has. The app reopens a page that has gone quiet.
func (s *Server) pageSeconds() int {
	at := s.pageSeen.Load()
	if at == nil {
		return -1
	}
	return int(time.Since(*at).Seconds())
}
