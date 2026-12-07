package event

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Source is where a stand pulls event files from: the events folder of the
// public roaster repo, listed through GitHub's contents API. A stand already
// trusts this repo for its updates.
const Source = "https://api.github.com/repos/nmbrthirteen/roaster/contents/events?ref=main"

const (
	maxFiles     = 50
	maxFileBytes = 256 << 10
)

var fileName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.json$`)

// Pulled is what a pull did, file by file.
type Pulled struct {
	Saved   []string
	Skipped []string // "name: why"; the stand keeps its own copy of these
}

// Pull downloads every event file listed at listURL into dir. A file is
// saved only when it reads as an event and every scenario in it passes
// Check, so a mistake in the repo never replaces a working file on a stand.
func Pull(ctx context.Context, client *http.Client, listURL, dir string) (Pulled, error) {
	var got Pulled
	if dir == "" {
		return got, fmt.Errorf("this stand has no events folder")
	}
	var list []struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		DownloadURL string `json:"download_url"`
	}
	raw, err := fetch(ctx, client, listURL, 1<<20)
	if err != nil {
		return got, err
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return got, fmt.Errorf("the list of event files could not be read")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return got, err
	}

	for _, f := range list {
		if f.Type != "file" || !strings.HasSuffix(f.Name, ".json") {
			continue
		}
		if !fileName.MatchString(f.Name) {
			got.Skipped = append(got.Skipped, f.Name+": the name must be lowercase letters, digits and hyphens")
			continue
		}
		if len(got.Saved)+len(got.Skipped) >= maxFiles {
			got.Skipped = append(got.Skipped, fmt.Sprintf("%s: more than %d files, the rest were left", f.Name, maxFiles))
			break
		}
		if err := pullOne(ctx, client, f.Name, f.DownloadURL, dir); err != nil {
			got.Skipped = append(got.Skipped, fmt.Sprintf("%s: %v", f.Name, err))
			continue
		}
		got.Saved = append(got.Saved, f.Name)
	}
	return got, nil
}

func pullOne(ctx context.Context, client *http.Client, name, url, dir string) error {
	raw, err := fetch(ctx, client, url, maxFileBytes)
	if err != nil {
		return err
	}
	ev, err := decode(name, raw)
	if err != nil {
		return err
	}
	for _, sc := range ev.Scenarios {
		if err := sc.Check(); err != nil {
			return err
		}
	}
	// Written beside the target and renamed over it, so a stand that loses
	// power mid-write never boots on half a file.
	tmp, err := os.CreateTemp(dir, ".pull-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func fetch(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("larger than %d KB", limit>>10)
	}
	return raw, nil
}
