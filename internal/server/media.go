package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/upgaming/roaster/internal/event"
)

const (
	pictureBytes   = 10 << 20
	pictureTimeout = 20 * time.Second
)

// pictures keeps a copy of every web image the events use, so a stand shows
// them at once and goes on showing them when the venue's internet drops.
type pictures struct {
	dir    string
	client *http.Client

	mu    sync.Mutex
	locks map[string]*sync.Mutex // one a file, so asking twice downloads once
}

func newPictures(dir string) *pictures {
	return &pictures{
		dir: dir,
		client: &http.Client{
			Timeout: pictureTimeout,
			CheckRedirect: func(r *http.Request, via []*http.Request) error {
				if r.URL.Scheme != "https" || len(via) >= 5 {
					return errors.New("redirected somewhere it should not go")
				}
				return nil
			},
		},
		locks: map[string]*sync.Mutex{},
	}
}

// file is the local copy of the image at src, downloaded if there is none. A
// changed image has a changed address, so a copy never goes stale.
func (p *pictures) file(ctx context.Context, src string) (string, error) {
	name := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	path := filepath.Join(p.dir, name)

	p.mu.Lock()
	lock := p.locks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		p.locks[name] = lock
	}
	p.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()

	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	raw, err := p.download(ctx, src)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return "", err
	}
	// Renamed into place, so a stand that loses power never keeps half an image.
	tmp, err := os.CreateTemp(p.dir, ".get-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", err
	}
	return path, os.Rename(tmp.Name(), path)
}

func (p *pictures) download(ctx context.Context, src string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the image host answered %s", res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, pictureBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > pictureBytes {
		return nil, fmt.Errorf("larger than %d MB", pictureBytes>>20)
	}
	if !isPicture(raw) {
		return nil, errors.New("not a PNG, JPEG, GIF or WebP image")
	}
	return raw, nil
}

func isPicture(raw []byte) bool {
	return slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, http.DetectContentType(raw))
}

// webMedia serves the stand's copy of an image one of its events names. Any
// other address is refused, so the route cannot be used to fetch things.
func (s *Server) webMedia(w http.ResponseWriter, r *http.Request) {
	src := r.URL.Query().Get("src")
	if !s.usesPicture(src) {
		http.NotFound(w, r)
		return
	}
	// Not the request's context: a page that reloads should not lose the
	// download it started.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), pictureTimeout)
	defer cancel()
	path, err := s.pictures.file(ctx, src)
	if err != nil {
		// The browser may still reach it, or hold a copy of its own.
		log.Printf("image %s: %v", src, err)
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, src, http.StatusFound)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFile(w, r, path)
}

func (s *Server) usesPicture(src string) bool {
	if len(src) < 9 || src[:8] != "https://" {
		return false
	}
	return slices.ContainsFunc(all(s.st.eventSet()), func(ev event.Event) bool {
		return slices.ContainsFunc(ev.Scenarios, func(sc event.Scenario) bool {
			return slices.Contains(sc.Pictures(), src)
		})
	})
}
