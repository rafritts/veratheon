package updater

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

const (
	DefaultRepo           = "rafritts/veratheon"
	defaultReleasesWebURL = "https://github.com/" + DefaultRepo + "/releases"
	defaultAPIBaseURL     = "https://api.github.com/repos/" + DefaultRepo
	maxChecksumsBytes     = 1 << 20
	maxTarballBytes       = 100 << 20
	maxBinaryBytes        = 80 << 20
)

var versionTagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// CheckResult reports whether a newer official GitHub Release is available.
type CheckResult struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
	Asset           string `json:"asset,omitempty"`
	CheckedAt       int64  `json:"checkedAt"`
	CanUpdate       bool   `json:"canUpdate"`
	Reason          string `json:"reason,omitempty"`
}

// CheckOptions configures a release check.
type CheckOptions struct {
	CurrentVersion  string
	TargetBin       string
	GOOS            string
	GOARCH          string
	HTTPClient      *http.Client
	ReleasesBaseURL string
	APIBaseURL      string
}

// InstallOptions configures a verified binary update.
type InstallOptions struct {
	CurrentVersion    string
	TargetVersion     string
	TargetBin         string
	Force             bool
	VerifyAttestation bool
	GOOS              string
	GOARCH            string
	HTTPClient        *http.Client
	ReleasesBaseURL   string
	APIBaseURL        string
	SkipExecCheck     bool
}

// InstallResult describes the outcome of Install.
type InstallResult struct {
	FromVersion     string `json:"from"`
	ToVersion       string `json:"to"`
	TargetBin       string `json:"targetBin"`
	TrayBin         string `json:"trayBin,omitempty"`
	Checksum        string `json:"checksum,omitempty"`
	Installed       bool   `json:"installed"`
	VerifiedVersion string `json:"verifiedVersion,omitempty"`
}

// AssetName returns the GitHub Release tarball filename for the given OS/arch.
func AssetName(goos, goarch string) (string, error) {
	if (goos != "darwin" && goos != "linux") || (goarch != "amd64" && goarch != "arm64") {
		return "", obs.E(obs.BadRequest, fmt.Sprintf("unsupported platform %s/%s (darwin/linux on amd64/arm64 supported)", goos, goarch), nil)
	}
	return fmt.Sprintf("veratheon_%s_%s.tar.gz", goos, goarch), nil
}

// NormalizeTag validates and canonicalizes a SemVer release tag (adding leading "v").
func NormalizeTag(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", obs.E(obs.BadRequest, "version cannot be empty", nil)
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !versionTagRe.MatchString(v) {
		return "", obs.E(obs.BadRequest, fmt.Sprintf("invalid release version %q (expected e.g. v0.1.5)", raw), nil)
	}
	return v, nil
}

type semVer struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemVer(raw string) semVer {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semVer{}
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semVer{}
	}
	return semVer{major: maj, minor: min, patch: pat, pre: pre, valid: true}
}

// CompareVersions returns -1 if a < b, 0 if equal, +1 if a > b.
// Non-SemVer versions (like "dev") sort older than any valid release tag.
func CompareVersions(a, b string) int {
	va, vb := parseSemVer(a), parseSemVer(b)
	if !va.valid && !vb.valid {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if !va.valid {
		return -1
	}
	if !vb.valid {
		return 1
	}
	if va.major != vb.major {
		if va.major < vb.major {
			return -1
		}
		return 1
	}
	if va.minor != vb.minor {
		if va.minor < vb.minor {
			return -1
		}
		return 1
	}
	if va.patch != vb.patch {
		if va.patch < vb.patch {
			return -1
		}
		return 1
	}
	if va.pre == vb.pre {
		return 0
	}
	if va.pre == "" {
		return 1
	}
	if vb.pre == "" {
		return -1
	}
	return comparePrerelease(va.pre, vb.pre)
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na < nb {
				return -1
			}
			return 1
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			return strings.Compare(pa[i], pb[i])
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return 0
}

func resolveRealPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil && r != "" {
		return r
	}
	return p
}

// ResolveTargetBin returns the stable path of the installed veratheon executable.
func ResolveTargetBin() string {
	exe, _ := os.Executable()
	var exeInfo os.FileInfo
	if exe != "" {
		exe = resolveRealPath(exe)
		exeInfo, _ = os.Stat(exe)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "veratheon")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			if exeInfo == nil || os.SameFile(exeInfo, st) || strings.Contains(exe, "go-build") || strings.HasPrefix(exe, os.TempDir()) {
				return resolveRealPath(cand)
			}
		}
	}
	if exe != "" && !strings.Contains(exe, "go-build") && !strings.HasPrefix(exe, os.TempDir()) {
		return exe
	}
	if p, err := exec.LookPath("veratheon"); err == nil {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			return resolveRealPath(abs)
		}
		return resolveRealPath(p)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "bin", "veratheon")
	}
	return ""
}

func allowedReleaseRedirectHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "github.com" || h == "api.github.com" ||
		strings.HasSuffix(h, ".githubusercontent.com") ||
		strings.HasSuffix(h, ".github.com")
}

func newSecureClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return obs.E(obs.Internal, "too many redirects", nil)
			}
			if !strings.EqualFold(req.URL.Scheme, "https") || !allowedReleaseRedirectHost(req.URL.Hostname()) {
				return obs.E(obs.BadRequest, fmt.Sprintf("refused redirect to untrusted host %q", req.URL.Host), nil)
			}
			return nil
		},
	}
}

func checkWritableDir(targetBin string) (bool, string) {
	if targetBin == "" {
		return false, "could not locate installed veratheon binary"
	}
	dir := filepath.Dir(targetBin)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Sprintf("install directory %s is not writable", dir)
	}
	tmp, err := os.CreateTemp(dir, ".veratheon-writecheck-*")
	if err != nil {
		return false, fmt.Sprintf("install directory %s is not writable", dir)
	}
	name := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(name)
	return true, ""
}

// Check queries GitHub Releases for the latest Veratheon version.
func Check(ctx context.Context, opts CheckOptions) (*CheckResult, error) {
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	targetBin := opts.TargetBin
	if targetBin == "" {
		targetBin = ResolveTargetBin()
	}
	asset, assetErr := AssetName(goos, goarch)
	releasesBase := strings.TrimRight(opts.ReleasesBaseURL, "/")
	if releasesBase == "" {
		releasesBase = defaultReleasesWebURL
	}
	apiBase := strings.TrimRight(opts.APIBaseURL, "/")
	if apiBase == "" {
		apiBase = defaultAPIBaseURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = newSecureClient(15 * time.Second)
	}

	latest, err := resolveLatestTag(ctx, client, releasesBase, apiBase)
	if err != nil {
		return nil, err
	}
	canUpdate := assetErr == nil
	reason := ""
	if assetErr != nil {
		reason = assetErr.Error()
	} else if ok, why := checkWritableDir(targetBin); !ok {
		canUpdate = false
		reason = why
	}

	cur := strings.TrimSpace(opts.CurrentVersion)
	avail := CompareVersions(cur, latest) < 0
	return &CheckResult{
		Current:         cur,
		Latest:          latest,
		UpdateAvailable: avail,
		ReleaseURL:      releasesBase + "/tag/" + latest,
		Asset:           asset,
		CheckedAt:       time.Now().UnixMilli(),
		CanUpdate:       canUpdate,
		Reason:          reason,
	}, nil
}

func resolveLatestTag(ctx context.Context, baseClient *http.Client, releasesBase, apiBase string) (string, error) {
	// First try GitHub's web redirect /releases/latest -> /releases/tag/vX.Y.Z,
	// which avoids the unauthenticated 60 req/hr API rate limit.
	noFollow := *baseClient
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, releasesBase+"/latest", nil)
	if err == nil {
		req.Header.Set("User-Agent", "veratheon-updater")
		if resp, rerr := noFollow.Do(req); rerr == nil {
			_ = resp.Body.Close()
			if loc := resp.Header.Get("Location"); loc != "" {
				if tag := extractTagFromLocation(loc); tag != "" {
					return tag, nil
				}
			}
		}
	}

	// Fallback to the GitHub Releases REST API.
	apiReq, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/releases/latest", nil)
	if err != nil {
		return "", obs.E(obs.Internal, "could not build release check request", err)
	}
	apiReq.Header.Set("Accept", "application/vnd.github+json")
	apiReq.Header.Set("User-Agent", "veratheon-updater")
	resp, err := baseClient.Do(apiReq)
	if err != nil {
		return "", obs.E(obs.Internal, "could not reach GitHub Releases", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", obs.E(obs.Internal, fmt.Sprintf("GitHub Releases returned HTTP %d", resp.StatusCode), nil)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxChecksumsBytes)).Decode(&payload); err != nil {
		return "", obs.E(obs.Internal, "could not decode GitHub Releases response", err)
	}
	return NormalizeTag(payload.TagName)
}

func extractTagFromLocation(loc string) string {
	idx := strings.LastIndex(loc, "/releases/tag/")
	if idx < 0 {
		return ""
	}
	raw := loc[idx+len("/releases/tag/"):]
	if q := strings.IndexAny(raw, "?#/"); q >= 0 {
		raw = raw[:q]
	}
	tag, err := NormalizeTag(raw)
	if err != nil {
		return ""
	}
	return tag
}
