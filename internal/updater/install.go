package updater

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

// Install downloads, verifies SHA-256, smoke-checks, and atomically replaces
// veratheon (and veratheon-tray if included) from GitHub Releases.
func Install(ctx context.Context, opts InstallOptions) (*InstallResult, error) {
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	asset, err := AssetName(goos, goarch)
	if err != nil {
		return nil, err
	}
	targetBin := opts.TargetBin
	if targetBin == "" {
		targetBin = ResolveTargetBin()
	}
	if ok, why := checkWritableDir(targetBin); !ok {
		return nil, obs.E(obs.BadRequest, why, nil)
	}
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
		client = newSecureClient(2 * time.Minute)
	}

	tag := ""
	if strings.TrimSpace(opts.TargetVersion) != "" {
		tag, err = NormalizeTag(opts.TargetVersion)
		if err != nil {
			return nil, err
		}
		if !opts.Force && opts.CurrentVersion != "" && CompareVersions(opts.CurrentVersion, tag) >= 0 {
			return &InstallResult{
				FromVersion: opts.CurrentVersion,
				ToVersion:   tag,
				TargetBin:   targetBin,
				Installed:   false,
			}, nil
		}
	} else {
		chk, cerr := Check(ctx, CheckOptions{
			CurrentVersion:  opts.CurrentVersion,
			TargetBin:       targetBin,
			GOOS:            goos,
			GOARCH:          goarch,
			HTTPClient:      client,
			ReleasesBaseURL: releasesBase,
			APIBaseURL:      apiBase,
		})
		if cerr != nil {
			return nil, cerr
		}
		tag = chk.Latest
		if !opts.Force && !chk.UpdateAvailable {
			return &InstallResult{
				FromVersion: opts.CurrentVersion,
				ToVersion:   tag,
				TargetBin:   targetBin,
				Installed:   false,
			}, nil
		}
	}

	installDir := filepath.Dir(targetBin)
	workDir, err := os.MkdirTemp(installDir, ".veratheon-update-*")
	if err != nil {
		return nil, obs.E(obs.Internal, "could not create update staging directory", err)
	}
	_ = os.Chmod(workDir, 0o700)
	defer os.RemoveAll(workDir)

	dlBase := releasesBase + "/download/" + tag
	checksumsBody, err := fetchBytes(ctx, client, dlBase+"/checksums.txt", maxChecksumsBytes)
	if err != nil {
		return nil, obs.E(obs.Internal, fmt.Sprintf("could not download checksums.txt for %s", tag), err)
	}
	expectedSum, ok := parseChecksum(string(checksumsBody), asset)
	if !ok {
		return nil, obs.E(obs.NotFound, fmt.Sprintf("checksum for %s not found in %s checksums.txt", asset, tag), nil)
	}

	tarPath := filepath.Join(workDir, asset)
	actualSum, err := downloadAndHash(ctx, client, dlBase+"/"+asset, tarPath, maxTarballBytes)
	if err != nil {
		return nil, obs.E(obs.Internal, fmt.Sprintf("could not download %s", asset), err)
	}
	if !strings.EqualFold(actualSum, expectedSum) {
		return nil, obs.E(obs.BadCredential, fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", asset, expectedSum, actualSum), nil)
	}

	if opts.VerifyAttestation {
		ghBin, gerr := exec.LookPath("gh")
		if gerr != nil {
			return nil, obs.E(obs.BadRequest, "gh CLI is required for --verify-attestation", gerr)
		}
		vCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		cmd := exec.CommandContext(vCtx, ghBin, "attestation", "verify", tarPath, "--repo", DefaultRepo)
		out, verr := cmd.CombinedOutput()
		cancel()
		if verr != nil {
			return nil, obs.E(obs.BadCredential, fmt.Sprintf("SLSA attestation check failed: %s", strings.TrimSpace(string(out))), verr)
		}
	}

	stagedBin, stagedTray, err := extractBinaries(tarPath, workDir)
	if err != nil {
		return nil, err
	}

	verifiedVer := ""
	if !opts.SkipExecCheck {
		vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(vCtx, stagedBin, "version")
		out, verr := cmd.CombinedOutput()
		cancel()
		if verr != nil {
			return nil, obs.E(obs.Internal, fmt.Sprintf("downloaded binary failed version check: %s", strings.TrimSpace(string(out))), verr)
		}
		verifiedVer = strings.TrimSpace(string(out))
		if !strings.Contains(verifiedVer, tag) {
			return nil, obs.E(obs.Internal, fmt.Sprintf("downloaded binary reported %q instead of expected %s", verifiedVer, tag), nil)
		}
	}

	if err := atomicInstall(stagedBin, targetBin); err != nil {
		return nil, obs.E(obs.Internal, "could not install updated veratheon binary", err)
	}
	trayTarget := ""
	if stagedTray != "" {
		trayTarget = filepath.Join(installDir, "veratheon-tray")
		if err := atomicInstall(stagedTray, trayTarget); err != nil {
			return nil, obs.E(obs.Internal, "could not install updated veratheon-tray binary", err)
		}
	}

	return &InstallResult{
		FromVersion:     opts.CurrentVersion,
		ToVersion:       tag,
		TargetBin:       targetBin,
		TrayBin:         trayTarget,
		Checksum:        actualSum,
		Installed:       true,
		VerifiedVersion: verifiedVer,
	}, nil
}

func fetchBytes(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "veratheon-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, obs.E(obs.Internal, fmt.Sprintf("HTTP %d from %s", resp.StatusCode, rawURL), nil)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, obs.E(obs.TooLarge, "response exceeded size cap", nil)
	}
	return data, nil
}

func parseChecksum(text, asset string) (string, bool) {
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == asset && len(fields[0]) == 64 {
			if _, err := hex.DecodeString(fields[0]); err == nil {
				return strings.ToLower(fields[0]), true
			}
		}
	}
	return "", false
}

func downloadAndHash(ctx context.Context, client *http.Client, rawURL, destPath string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "veratheon-updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", obs.E(obs.Internal, fmt.Sprintf("HTTP %d from %s", resp.StatusCode, rawURL), nil)
	}
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, limit+1))
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n > limit {
		return "", obs.E(obs.TooLarge, "release archive exceeded size cap", nil)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractBinaries(tarPath, workDir string) (binPath, trayPath string, err error) {
	f, err := os.Open(tarPath)
	if err != nil {
		return "", "", obs.E(obs.Internal, "could not open release archive", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", obs.E(obs.BadRequest, "invalid gzip release archive", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", obs.E(obs.BadRequest, "corrupt tar release archive", err)
		}
		clean := filepath.ToSlash(filepath.Clean(strings.TrimPrefix(hdr.Name, "./")))
		if clean != "veratheon" && clean != "veratheon-tray" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return "", "", obs.E(obs.BadRequest, fmt.Sprintf("unexpected non-file entry %q in archive", clean), nil)
		}
		if hdr.Size <= 0 || hdr.Size > maxBinaryBytes {
			return "", "", obs.E(obs.TooLarge, fmt.Sprintf("unexpected binary size for %s", clean), nil)
		}
		dest := filepath.Join(workDir, clean+".staged")
		out, oerr := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if oerr != nil {
			return "", "", obs.E(obs.Internal, "could not stage binary", oerr)
		}
		n, cerr := io.Copy(out, io.LimitReader(tr, maxBinaryBytes+1))
		clErr := out.Close()
		if cerr != nil || clErr != nil || n > maxBinaryBytes {
			return "", "", obs.E(obs.Internal, "could not extract binary", cerr)
		}
		if clean == "veratheon" {
			binPath = dest
		} else {
			trayPath = dest
		}
	}
	if binPath == "" {
		return "", "", obs.E(obs.NotFound, "release archive did not contain veratheon binary", nil)
	}
	return binPath, trayPath, nil
}

func atomicInstall(stagedPath, targetPath string) error {
	if err := os.Chmod(stagedPath, 0o755); err != nil {
		return err
	}
	return os.Rename(stagedPath, targetPath)
}
