package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/upgaming/roaster/internal/update"
)

// The menu follows an install by polling, so the job has to say what it is
// doing at every point and how it ended, and refuse a second install.
func TestAnInstallJobReportsItsWayThrough(t *testing.T) {
	var j installJob
	if !j.start("v9.9.9") || j.start("v9.9.9") {
		t.Fatal("the first start should claim the job and a second should be refused")
	}
	j.report(update.Progress{Step: "downloading", File: "kiosk.exe", Done: 512, Total: 1024})
	if s := j.snapshot(); !s.Running || s.File != "kiosk.exe" || s.Done != 512 || s.Total != 1024 {
		t.Errorf("mid download: %+v", s)
	}
	j.fail(errors.New("the download of kiosk.exe stopped"))
	if s := j.snapshot(); s.Running || s.Error == "" {
		t.Errorf("after a failure: %+v", s)
	}
	if !j.start("v9.9.9") {
		t.Fatal("a failed install should free the job for another try")
	}
	if s := j.snapshot(); s.Error != "" || s.Step != "starting" {
		t.Errorf("a new try should start clean, got %+v", s)
	}
}

func TestTheInstallProgressIsBehindTheMenuCode(t *testing.T) {
	h := testServer(t)
	if w := get(t, h, "/admin/update/progress"); w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
		t.Errorf("without the code: got %d", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/admin/update/progress", nil)
	req.Header.Set("X-Admin-Pin", "1379")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var s installState
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != http.StatusOK || s.Running {
		t.Errorf("an idle stand should answer not running, got %d %s", w.Code, w.Body.String())
	}
}
