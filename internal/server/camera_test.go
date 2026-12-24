package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/upgaming/roaster/internal/config"
	"github.com/upgaming/roaster/internal/receipt"
	"github.com/upgaming/roaster/internal/roast"
)

func postForm(h http.Handler, path, pin string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if pin != "" {
		req.Header.Set("X-Admin-Pin", pin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// aPhoto is a portrait of the right size, black all over.
func aPhoto() string {
	w, h := receipt.PhotoSize()
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xFF}, w/8*h))
}

func TestTheCameraIsOffUntilTheMenuTurnsItOn(t *testing.T) {
	s := testStation(t)
	h := s.Handler()
	if page := get(t, h, "/kiosk").Body.String(); !strings.Contains(page, `"camera": {"on":false,"at":"left"`) {
		t.Fatalf("a new stand should not take photos")
	}

	for _, bad := range []url.Values{
		{"camera": {"yes"}}, {"cameraAt": {"behind"}}, {"cameraTurn": {"45"}}, {"cameraTurn": {"x"}}, {"cameraLook": {"sepia"}}, {"cameraPrint": {"twice"}},
	} {
		if w := postForm(h, "/admin/settings", "1379", bad); w.Code != http.StatusBadRequest {
			t.Errorf("%v: got %d, want it refused", bad, w.Code)
		}
	}

	good := url.Values{"camera": {"on"}, "cameraAt": {"top"}, "cameraTurn": {"90"}, "cameraLook": {"original"}, "cameraPrint": {"loaded"}}
	defer receipt.SetHowPhotosPrint(receipt.PhotoFine)
	if w := postForm(h, "/admin/settings", "1379", good); w.Code != http.StatusOK {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if page := get(t, h, "/kiosk").Body.String(); !strings.Contains(page, `"camera": {"on":true,"at":"top","turn":90,"look":"original","print":"loaded",`) {
		t.Errorf("the page should have the menu's settings")
	}
	saved, err := config.Load(s.st.path)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Camera || saved.CameraAt != "top" || saved.CameraTurn != 90 || saved.CameraLook != "original" || saved.CameraPrint != "loaded" {
		t.Errorf("a restart would lose the settings: %+v", saved)
	}
}

func TestAPhotoPrintsOnceAndIsNotKept(t *testing.T) {
	dir := t.TempDir()
	raw := `{"code":"meetup","name":"Meetup","scenarios":[{"key":"role","lang":"ka","result":{"receipt":"short"},
		"questions":[{"text":"Q?","options":[{"text":"a","points":{"x":1}},{"text":"b","points":{"y":1}}]}],
		"outcomes":[{"key":"x","label":"Ex","verdict":"X."},{"key":"y","label":"Why","verdict":"Y."}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "meetup.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.EventsDir, cfg.Event, cfg.Pack, cfg.Printer, cfg.Provider = dir, "meetup", roast.Questions, "", "demo"
	s, err := New(Options{Config: cfg, Saved: cfg, Path: filepath.Join(t.TempDir(), "roaster.json")})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	_, done, ok := strings.Cut(get(t, h, "/api/roast?answers=0").Body.String(), `"phase":"done","roast":`)
	var r struct{ Code string }
	if err := json.NewDecoder(strings.NewReader(done)).Decode(&r); !ok || err != nil {
		t.Fatalf("no result to print: %v", err)
	}

	plain := get(t, h, "/receipt.bin?code="+r.Code).Body.Bytes()
	with := postForm(h, "/receipt.bin", "", url.Values{"code": {r.Code}, "photo": {aPhoto()}})
	if with.Code != http.StatusOK || with.Body.Len() <= len(plain) {
		t.Fatalf("the photo should be on the receipt: %d, %d bytes against %d", with.Code, with.Body.Len(), len(plain))
	}
	if again := get(t, h, "/receipt.bin?code="+r.Code).Body.Bytes(); !bytes.Equal(again, plain) {
		t.Errorf("a later print should not have the photo")
	}

	for name, photo := range map[string]string{
		"not base64": "%%%",
		"too small":  base64.StdEncoding.EncodeToString([]byte{1, 2, 3}),
		"too big":    strings.Repeat("A", photoBody+4),
	} {
		for _, path := range []string{"/receipt.bin", "/receipt/print"} {
			if w := postForm(h, path, "", url.Values{"code": {r.Code}, "photo": {photo}}); w.Code < 400 || w.Code >= 500 {
				t.Errorf("%s with a photo %s: got %d, want it refused", path, name, w.Code)
			}
		}
	}
}

func TestTheMenuPrintsATestPhoto(t *testing.T) {
	h := testServer(t)
	if w := postForm(h, "/print/photo", "1379", nil); w.Code != http.StatusBadRequest {
		t.Errorf("with no photo: got %d", w.Code)
	}
	w := postForm(h, "/print/photo", "1379", url.Values{"photo": {aPhoto()}, "via": {"browser"}})
	if w.Code != http.StatusOK || w.Body.Len() < 10_000 {
		t.Errorf("the browser should get the job to print: %d, %d bytes", w.Code, w.Body.Len())
	}
	one := w.Body.Len()
	sheet := url.Values{"photo": {aPhoto(), aPhoto(), aPhoto(), aPhoto()}, "label": {"Original", "Soft"}, "via": {"browser"}}
	if w := postForm(h, "/print/photo", "1379", sheet); w.Code != http.StatusOK || w.Body.Len() < 3*one {
		t.Errorf("four looks should print on one sheet: %d, %d bytes", w.Code, w.Body.Len())
	}
	ways := url.Values{"photo": {aPhoto(), aPhoto(), aPhoto()}, "print": {"fine", "big", "loaded"}, "via": {"browser"}}
	if w := postForm(h, "/print/photo", "1379", ways); w.Code != http.StatusOK || w.Body.Len() <= one || w.Body.Len() >= 2*one {
		t.Errorf("one photo in full and two in big dots should print: %d, %d bytes", w.Code, w.Body.Len())
	}
	ways["print"][1] = "huge"
	if w := postForm(h, "/print/photo", "1379", ways); w.Code != http.StatusBadRequest {
		t.Errorf("an unknown way to print should be refused, got %d", w.Code)
	}
	sheet.Add("photo", aPhoto())
	if w := postForm(h, "/print/photo", "1379", sheet); w.Code != http.StatusBadRequest {
		t.Errorf("a fifth photo should be refused, got %d", w.Code)
	}
}

func TestACameraThatDidNotOpenReachesTheMenu(t *testing.T) {
	s := testStation(t)
	w := postForm(s.Handler(), "/camera/failed", "", url.Values{"reason": {"The camera did not answer."}})
	if w.Code != http.StatusNoContent {
		t.Fatalf("got %d", w.Code)
	}
	if _, last, _ := s.st.stats(); !strings.Contains(last, "The camera did not answer.") {
		t.Errorf("the menu should show the page's reason, got %q", last)
	}
}

func TestGoingBackNeedsAPreviousBuild(t *testing.T) {
	if w := postForm(testServer(t), "/admin/update/back", "1379", nil); w.Code != http.StatusNotFound {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
