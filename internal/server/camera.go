package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/upgaming/roaster/internal/receipt"
)

// photoBody bounds a print request. The largest portrait is 42 KB encoded.
const photoBody = 128 << 10

// cameraSettings is what the page needs to take a portrait this stand prints.
type cameraSettings struct {
	On     bool   `json:"on"`
	At     string `json:"at"`
	Turn   int    `json:"turn"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (s *Server) camera() cameraSettings {
	cfg := s.st.config()
	at := cfg.CameraAt
	if at == "" {
		at = "left"
	}
	w, h := receipt.PhotoSize()
	return cameraSettings{On: cfg.Camera, At: at, Turn: cfg.CameraTurn, Width: w, Height: h}
}

// readPhoto takes the portrait's dots off a print request, nil when there is
// none. The dots live as long as the request does and are written nowhere.
func readPhoto(r *http.Request) (*receipt.Raster, error) {
	v := r.PostFormValue("photo")
	if v == "" {
		return nil, nil
	}
	bits, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, errors.New("the photo did not arrive whole")
	}
	return receipt.NewPhoto(bits)
}

// printPhotoTest prints a portrait on its own from the hidden menu, so the
// lens, the light and the paper can be checked without answering questions.
func (s *Server) printPhotoTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, photoBody)
	photo, err := readPhoto(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if photo == nil {
		http.Error(w, "Take a test photo first.", http.StatusBadRequest)
		return
	}
	d := &receipt.Doc{}
	d.Add(
		receipt.Feed{Lines: 1},
		receipt.Photo{Raster: *photo, Stamp: "TEST"},
		receipt.Text{Value: "Camera test", Style: receipt.Style{Align: receipt.AlignCenter}},
		receipt.Cut{},
	)
	if r.PostFormValue("via") == "browser" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(d.ESCPOS(s.assets))
		return
	}
	s.send(w, d, "test photo")
}

// cameraFailed is the page saying a visitor went without a photo because the
// camera did not open, so the hidden menu can say why.
func (s *Server) cameraFailed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	reason := []rune(strings.TrimSpace(r.PostFormValue("reason")))
	if len(reason) == 0 {
		reason = []rune("no reason given")
	}
	msg := fmt.Sprintf("Camera: %s", string(reason[:min(len(reason), 200)]))
	log.Print(msg)
	s.st.note(msg)
	w.WriteHeader(http.StatusNoContent)
}
