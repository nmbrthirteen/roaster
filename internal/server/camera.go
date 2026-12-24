package server

import (
	"cmp"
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

// testPhotos is the most portraits one test print holds, one for each look.
const testPhotos = 4

// cameraSettings is what the page needs to take a portrait this stand prints.
type cameraSettings struct {
	On     bool   `json:"on"`
	At     string `json:"at"`
	Turn   int    `json:"turn"`
	Look   string `json:"look"`
	Print  string `json:"print"`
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
	return cameraSettings{On: cfg.Camera, At: at, Turn: cfg.CameraTurn, Look: cmp.Or(cfg.CameraLook, "medium"), Print: cmp.Or(string(receipt.HowPhotosPrint()), "fine"), Width: w, Height: h}
}

// readPhoto takes the portrait's dots off a print request, nil when there is
// none. The dots live as long as the request does and are written nowhere.
func readPhoto(r *http.Request) (*receipt.Raster, error) {
	v := r.PostFormValue("photo")
	if v == "" {
		return nil, nil
	}
	return decodePhoto(v)
}

func decodePhoto(v string) (*receipt.Raster, error) {
	bits, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, errors.New("the photo did not arrive whole")
	}
	return receipt.NewPhoto(bits)
}

// printPhotoTest prints portraits on their own from the hidden menu, so the
// lens, the light and the paper can be checked without answering questions.
// Several at once, each with its label, compare the looks on the real paper.
func (s *Server) printPhotoTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, testPhotos*photoBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the photos did not arrive whole", http.StatusBadRequest)
		return
	}
	photos, labels, prints := r.PostForm["photo"], r.PostForm["label"], r.PostForm["print"]
	if len(photos) == 0 {
		http.Error(w, "Take a test photo first.", http.StatusBadRequest)
		return
	}
	if len(photos) > testPhotos {
		http.Error(w, fmt.Sprintf("at most %d test photos at once", testPhotos), http.StatusBadRequest)
		return
	}
	d := &receipt.Doc{}
	for i, v := range photos {
		photo, err := decodePhoto(v)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		label := "Camera test"
		if i < len(labels) {
			label = string([]rune(labels[i])[:min(40, len([]rune(labels[i])))])
		}
		how := receipt.HowPhotosPrint()
		if i < len(prints) {
			how = receipt.PhotoPrint(strings.TrimPrefix(prints[i], "fine"))
			if !how.Valid() {
				http.Error(w, "a photo prints fine, big or loaded", http.StatusBadRequest)
				return
			}
		}
		d.Add(
			receipt.Feed{Lines: 1},
			receipt.Photo{Raster: *photo, Stamp: "TEST", Print: how},
			receipt.Text{Value: label, Style: receipt.Style{Align: receipt.AlignCenter}},
		)
	}
	d.Add(receipt.Cut{})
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
