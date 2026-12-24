// Package update pulls the latest GitHub Release of the public repo and
// swaps it into the folder the running binaries live in, so a stand locked to
// kiosk mode can update itself from the hidden menu instead of an operator
// unlocking the device.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/upgaming/roaster/internal/state"
	"github.com/upgaming/roaster/internal/version"
)

// repo is the public repo a stand pulls builds from. Nothing here reads or
// writes anything private to it.
const repo = "nmbrthirteen/roaster"

// signingPublicKey is the base64 of the 32-byte ed25519 public key that
// verifies SHA256SUMS.sig: the public half of the key stored as the
// UPDATE_SIGNING_KEY secret (see release.yml). An empty or wrong key refuses
// every update, because an unsigned checksum file proves nothing about who
// published the binaries it lists.
var signingPublicKey = "N5a3jWIl/SadI0tqocIFQdxnaMPzRWj1y41M3BzVaDQ="

// apiBase is a var so a test can point it at an httptest server instead of
// the real GitHub API.
var apiBase = "https://api.github.com"

// goos stands in for runtime.GOOS so a test on a non-Windows machine can still
// exercise Apply. Production never sets it.
var goos = runtime.GOOS

// markerFile records the version an update replaced, so the launcher knows a
// fresh install is on trial and can roll it back if it will not stay up.
const markerFile = "update.pending"

// maxAssetSize caps a single downloaded binary. A build of this app is a few
// megabytes; 200MB is headroom against a redirect gone wrong, not an
// expectation.
const maxAssetSize = 200 * 1024 * 1024

// maxSumsSize is generous for a text file of a handful of hash lines.
const maxSumsSize = 1024 * 1024

// maxSigSize is an ed25519 signature with room to spare.
const maxSigSize = 1024

// client never waits forever on a venue network: a connection, a handshake
// or a first byte that does not come fails the step rather than holding the
// install open. A body that stops arriving is caught by stallAfter instead,
// since a whole binary can take minutes on slow Wi-Fi.
var client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   20 * time.Second,
	ResponseHeaderTimeout: 30 * time.Second,
}}

// stallAfter is how long a download may go without a byte before it is given
// up as stalled. A var so a test need not wait that long.
var stallAfter = 45 * time.Second

// Progress is what an install is doing, for the hidden menu to show while it
// runs. Done and Total count bytes of the file named, when downloading.
type Progress struct {
	Step  string `json:"step"`
	File  string `json:"file,omitempty"`
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"`
}

// mu keeps two updates from stepping on the same files at once. The hidden
// menu is the only caller, but a second tap while the first request is still
// in flight must not start a second download.
var mu sync.Mutex

// Release is what the latest GitHub Release offers this machine.
type Release struct {
	Tag        string // the release's tag, such as "v1.4.0"
	Newer      bool   // whether Tag is newer than version.Version
	KioskURL   string
	RoasterURL string
	SumsURL    string
	SigURL     string // the detached signature over the SHA256SUMS file
}

// Result is what Apply did.
type Result struct {
	Version     string // the release now installed
	NeedsReboot bool   // kiosk.exe changed, so the window itself has to restart
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Assets  []ghAsset `json:"assets"`
}

// Check asks GitHub for the latest release and works out whether this machine
// can use it and whether it is newer than what is running.
func Check(ctx context.Context) (Release, error) {
	rel, err := fetchRelease(ctx)
	if err != nil {
		return Release{}, err
	}

	byName := map[string]ghAsset{}
	for _, a := range rel.Assets {
		byName[a.Name] = a
	}

	arch := runtime.GOARCH
	kiosk, ok1 := byName["kiosk-windows-"+arch+".exe"]
	roaster, ok2 := byName["roaster-windows-"+arch+".exe"]
	sums, ok3 := byName["SHA256SUMS"]
	sig, ok4 := byName["SHA256SUMS.sig"]
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return Release{}, fmt.Errorf("release %s has no build for windows/%s", rel.TagName, arch)
	}

	return Release{
		Tag:        rel.TagName,
		Newer:      Newer(version.Version, rel.TagName),
		KioskURL:   kiosk.BrowserDownloadURL,
		RoasterURL: roaster.BrowserDownloadURL,
		SumsURL:    sums.BrowserDownloadURL,
		SigURL:     sig.BrowserDownloadURL,
	}, nil
}

func fetchRelease(ctx context.Context) (ghRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		apiBase+"/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return ghRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "roaster-kiosk-update")

	res, err := client.Do(req)
	if err != nil {
		return ghRelease{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ghRelease{}, fmt.Errorf("github: %s", res.Status)
	}

	var rel ghRelease
	if err := json.NewDecoder(res.Body).Decode(&rel); err != nil {
		return ghRelease{}, fmt.Errorf("github: %w", err)
	}
	return rel, nil
}

// semver is the three numbers a tag like "v1.2.3" carries. Nothing here reads
// pre-release or build suffixes; a stand only ever compares releases this
// project cuts itself.
type semver struct{ major, minor, patch int }

func parseSemver(tag string) (semver, bool) {
	tag = strings.TrimPrefix(tag, "v")
	parts := strings.SplitN(tag, ".", 3)
	if len(parts) != 3 {
		return semver{}, false
	}
	patch := parts[2]
	if i := strings.IndexAny(patch, "-+"); i >= 0 {
		patch = patch[:i]
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	p, err3 := strconv.Atoi(patch)
	if err1 != nil || err2 != nil || err3 != nil {
		return semver{}, false
	}
	return semver{major, minor, p}, true
}

// Newer says whether latest is a later release than current. An unparsable
// current, "dev" included, counts as older than any real release: a build
// made straight from source has no version of its own to defend. An
// unparsable latest is never newer, so a malformed tag cannot trigger an
// update.
func Newer(current, latest string) bool {
	lv, ok := parseSemver(latest)
	if !ok {
		return false
	}
	cv, ok := parseSemver(current)
	if !ok {
		return true
	}
	if lv.major != cv.major {
		return lv.major > cv.major
	}
	if lv.minor != cv.minor {
		return lv.minor > cv.minor
	}
	return lv.patch > cv.patch
}

type binary struct {
	installed string // the name it runs under, e.g. "kiosk.exe"
	asset     string // the name it ships under in the release
	url       string
}

// Apply downloads rel into dir, the folder the running binaries live in, and
// swaps them in. It refuses outright on anything that is not Windows or on a
// folder it cannot write to, and it leaves the running install untouched on
// any failure after that: a partial update on a locked stand is worse than no
// update.
func Apply(ctx context.Context, rel Release, dir string) (Result, error) {
	return ApplyWith(ctx, rel, dir, nil)
}

// ApplyWith is Apply, telling report each step as it starts and each
// download as it comes in. report may be nil.
func ApplyWith(ctx context.Context, rel Release, dir string, report func(Progress)) (Result, error) {
	if report == nil {
		report = func(Progress) {}
	}
	if goos != "windows" {
		return Result{}, errors.New("Updates are only built for Windows.")
	}
	if !state.Writable(dir) {
		return Result{}, errors.New("The install folder is read-only for this account. Run scripts\\kioskmode.bat again as administrator.")
	}

	mu.Lock()
	defer mu.Unlock()

	report(Progress{Step: "checking the signature"})
	sumBytes, err := fetchBytes(ctx, rel.SumsURL, maxSumsSize)
	if err != nil {
		return Result{}, fmt.Errorf("checksums: %w", err)
	}
	sigBytes, err := fetchBytes(ctx, rel.SigURL, maxSigSize)
	if err != nil {
		return Result{}, fmt.Errorf("signature: %w", err)
	}
	if err := verifySums(sumBytes, sigBytes); err != nil {
		return Result{}, err
	}
	sums := parseSums(sumBytes)

	arch := runtime.GOARCH
	binaries := []binary{
		{installed: "kiosk.exe", asset: "kiosk-windows-" + arch + ".exe", url: rel.KioskURL},
		{installed: "roaster.exe", asset: "roaster-windows-" + arch + ".exe", url: rel.RoasterURL},
	}

	hashes := make(map[string]string, len(binaries))
	for _, b := range binaries {
		want, ok := sums[b.asset]
		if !ok {
			return Result{}, fmt.Errorf("SHA256SUMS has no entry for %s", b.asset)
		}
		dest := filepath.Join(dir, b.installed+".new")
		got, err := downloadAsset(ctx, b.url, dest, func(done, total int64) {
			report(Progress{Step: "downloading", File: b.installed, Done: done, Total: total})
		})
		if err != nil {
			return Result{}, err
		}
		if !strings.EqualFold(got, want) {
			os.Remove(dest)
			return Result{}, fmt.Errorf("%s failed its checksum; nothing was installed", b.installed)
		}
		hashes[b.installed] = got
	}

	// A failure part way through must not leave one new binary beside one old
	// one, so every swap made so far is undone before the error is returned.
	var swapped []string
	fail := func(err error) (Result, error) {
		for i := len(swapped) - 1; i >= 0; i-- {
			installedPath := filepath.Join(dir, swapped[i])
			os.Remove(installedPath)
			os.Rename(installedPath+".old", installedPath)
		}
		for _, b := range binaries {
			os.Remove(filepath.Join(dir, b.installed+".new"))
		}
		return Result{}, err
	}

	report(Progress{Step: "swapping the files"})
	needsReboot := false
	for _, b := range binaries {
		newPath := filepath.Join(dir, b.installed+".new")
		installedPath := filepath.Join(dir, b.installed)

		if sameHash(installedPath, hashes[b.installed]) {
			os.Remove(newPath)
			continue
		}

		oldPath := installedPath + ".old"
		if err := os.Remove(oldPath); err != nil && !os.IsNotExist(err) {
			return fail(errors.New("An earlier update is still running. Reboot the device, then update again."))
		}
		// Renaming a running exe works on Windows; the file stays open under its
		// old name until whatever is running it exits.
		if err := os.Rename(installedPath, oldPath); err != nil {
			return fail(fmt.Errorf("could not step %s aside: %w", b.installed, err))
		}
		if err := os.Rename(newPath, installedPath); err != nil {
			os.Rename(oldPath, installedPath)
			return fail(fmt.Errorf("could not install %s: %w", b.installed, err))
		}
		swapped = append(swapped, b.installed)
		if b.installed == "kiosk.exe" {
			needsReboot = true
		}
	}

	if err := os.WriteFile(filepath.Join(dir, markerFile), []byte(version.Version), 0o644); err != nil {
		return fail(fmt.Errorf("could not record the update: %w", err))
	}

	return Result{Version: rel.Tag, NeedsReboot: needsReboot}, nil
}

// Previous says whether the build an update replaced is still here to go back
// to. Both halves have to be: one new and one old binary were never tested
// together.
func Previous(dir string) bool {
	for _, name := range []string{"kiosk.exe", "roaster.exe"} {
		if _, err := os.Stat(filepath.Join(dir, name+".old")); err != nil {
			return false
		}
	}
	return true
}

// Rollback puts back whatever an update stepped aside. It is what the
// launcher calls on itself when the build it just installed will not stay up.
func Rollback(dir string) error {
	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"kiosk.exe", "roaster.exe"} {
		oldPath := filepath.Join(dir, name+".old")
		if _, err := os.Stat(oldPath); err != nil {
			continue
		}
		installedPath := filepath.Join(dir, name)
		badPath := installedPath + ".bad"

		if err := os.Remove(badPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("could not clear %s: %w", filepath.Base(badPath), err)
		}
		if err := os.Rename(installedPath, badPath); err != nil {
			return fmt.Errorf("could not set %s aside: %w", name, err)
		}
		if err := os.Rename(oldPath, installedPath); err != nil {
			return fmt.Errorf("could not restore %s: %w", name, err)
		}
	}
	os.Remove(filepath.Join(dir, markerFile))
	return nil
}

// Pending says an update in dir has not proven itself yet.
func Pending(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, markerFile))
	return err == nil
}

// Settle marks the update in dir as good: it ran long enough that the
// launcher trusts it and will not roll it back.
func Settle(dir string) {
	os.Remove(filepath.Join(dir, markerFile))
}

// verifySums fails closed: no key, a malformed key or a bad signature all
// refuse the update.
func verifySums(sums, sig []byte) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signingPublicKey))
	if signingPublicKey == "" || err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("This build has no valid update signing key, so it cannot check an update. Install a release by hand.")
	}
	if !ed25519.Verify(key, sums, sig) {
		return errors.New("SHA256SUMS is not signed by the release key; nothing was installed")
	}
	return nil
}

func sameHash(path, want string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == want
}

func fetchBytes(ctx context.Context, url string, cap int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, cap+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > cap {
		return nil, fmt.Errorf("%s is larger than expected", url)
	}
	return data, nil
}

// downloadAsset streams url into dest while hashing it, so a 200MB file is
// never held twice over in memory. dest is removed on any failure, including
// the file coming in over the cap or going stallAfter without a byte.
func downloadAsset(ctx context.Context, url, dest string, progress func(done, total int64)) (string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", filepath.Base(dest), res.Status)
	}

	name := strings.TrimSuffix(filepath.Base(dest), ".new")
	stalled := fmt.Errorf("the download of %s stopped for %s; check the network and try again", name, stallAfter)
	watchdog := time.AfterFunc(stallAfter, func() { cancel(stalled) })
	defer watchdog.Stop()
	body := &counting{r: res.Body, tick: func(n int64) {
		watchdog.Reset(stallAfter)
		progress(n, res.ContentLength)
	}}

	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxAssetSize+1))
	closeErr := f.Close()

	if copyErr != nil {
		os.Remove(dest)
		if cause := context.Cause(ctx); errors.Is(cause, stalled) {
			return "", stalled
		}
		return "", copyErr
	}
	if closeErr != nil {
		os.Remove(dest)
		return "", closeErr
	}
	if n > maxAssetSize {
		os.Remove(dest)
		return "", fmt.Errorf("%s is larger than the 200MB update limit", filepath.Base(dest))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// counting reports the running total of what has been read through it.
type counting struct {
	r    io.Reader
	n    int64
	tick func(int64)
}

func (c *counting) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n += int64(n)
		c.tick(c.n)
	}
	return n, err
}

// parseSums reads sha256sum's own format: a hex digest, two spaces (or one,
// or a binary-mode "*"), then the filename.
func parseSums(data []byte) map[string]string {
	sums := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		sums[strings.TrimPrefix(fields[1], "*")] = fields[0]
	}
	return sums
}
