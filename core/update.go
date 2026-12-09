package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Updates come from the releases of the public repository, which GitHub Actions builds.
const releasesAPI = "https://api.github.com/repos/Jeffrey-Lang/foreverlogged-companion/releases/latest"

// Release is a newer version that can be installed.
type Release struct {
	Version string
	asset   string
	url     string
	sums    string
}

// assetName is the release file for this system: the installer on Windows, the zipped app on a Mac.
func assetName() string {
	switch runtime.GOOS {
	case "windows":
		return "ForeverLogged-Companion-Setup.exe"
	case "darwin":
		return "ForeverLogged-Companion-mac.zip"
	}
	return ""
}

// Newer reports whether version a is higher than b ("1.10.0" over "1.9.3").
func Newer(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func get(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ForeverLogged-Companion/"+Version)
	c := &http.Client{Timeout: 5 * time.Minute}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	return res, nil
}

// CheckUpdate asks GitHub for the latest release. It answers nil when this version is current.
func CheckUpdate() (*Release, error) {
	name := assetName()
	if name == "" {
		return nil, nil
	}
	res, err := get(releasesAPI)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var latest struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&latest); err != nil {
		return nil, err
	}
	if !Newer(latest.Tag, Version) {
		return nil, nil
	}
	r := &Release{Version: strings.TrimPrefix(latest.Tag, "v"), asset: name}
	for _, a := range latest.Assets {
		switch a.Name {
		case name:
			r.url = a.URL
		case "checksums.txt":
			r.sums = a.URL
		}
	}
	// A release without our file or its checksum is not one we can install.
	if r.url == "" || r.sums == "" {
		return nil, nil
	}
	return r, nil
}

// Download fetches the release file and checks it against the checksum published with the release.
func (r *Release) Download() (string, error) {
	res, err := get(r.sums)
	if err != nil {
		return "", err
	}
	list, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	if err != nil {
		return "", err
	}
	want := ""
	for _, line := range strings.Split(string(list), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.asset {
			want = strings.ToLower(f[0])
		}
	}
	if len(want) != 64 {
		return "", fmt.Errorf("no checksum for %s", r.asset)
	}

	dir, err := os.MkdirTemp("", "foreverlogged-update")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, r.asset)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	res, err = get(r.url)
	if err != nil {
		out.Close()
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(res.Body, 200<<20))
	res.Body.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = os.Remove(path)
		return "", fmt.Errorf("the download does not match its checksum")
	}
	return path, nil
}
