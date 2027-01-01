package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
)

func cmdLink(args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	cloudURL := fs.String("url", envOr("VERATHEON_CLOUD_URL", app.DefaultCloudURL), "Veratheon control-plane URL")
	noBrowser := fs.Bool("no-browser", false, "Do not automatically open the browser")
	if err := fs.Parse(args); err != nil {
		return err
	}

	port, servePort := defaultPorts()
	if os.Getenv("VERATHEON_PORT") == "" {
		if ap := readAgentPort(*configDir); ap > 0 {
			port = ap
		}
	}
	tsOrigin, _, err := peers.EnsureTailscaleServeProxy(peers.FindTailscale(), servePort, port, 15*time.Second)
	if err != nil {
		return err
	}

	base, ok := app.ValidateCloudURL(*cloudURL)
	if !ok {
		return fmt.Errorf("invalid cloud URL %q: must use https:// (or http:// on loopback)", *cloudURL)
	}
	h := hostcfg.LoadHost(*configDir)
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	startPayload, _ := json.Marshal(map[string]any{
		"host_id":   h.ID(),
		"host_name": h.Name(),
		"os":        fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
	})
	resp, err := client.Post(base+"/api/device/start", "application/json", bytes.NewReader(startPayload))
	if err != nil {
		return fmt.Errorf("contact %s: %w", base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("device start failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var start struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
		ExpiresIn               int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &start); err != nil || start.DeviceCode == "" {
		return fmt.Errorf("unexpected response from %s", base)
	}

	openTarget := start.VerificationURIComplete
	if !sameOriginURL(openTarget, base) {
		openTarget = base + "/link?code=" + url.QueryEscape(start.UserCode)
	}
	fmt.Printf("Linking host %q (%s) to %s\n\n", h.Name(), h.ID(), base)
	fmt.Printf("  Code: %s\n", start.UserCode)
	fmt.Printf("  URL:  %s\n\n", openTarget)
	if !*noBrowser {
		openBrowserURL(openTarget, base)
	}
	fmt.Println("Waiting for approval in your browser...")

	interval := time.Duration(start.Interval) * time.Second
	if interval < 2*time.Second {
		interval = 2 * time.Second
	}
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	if start.ExpiresIn <= 0 {
		deadline = time.Now().Add(10 * time.Minute)
	}

	pollBody, _ := json.Marshal(map[string]string{"device_code": start.DeviceCode})
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		pr, err := client.Post(base+"/api/device/poll", "application/json", bytes.NewReader(pollBody))
		if err != nil {
			continue
		}
		pb, _ := io.ReadAll(io.LimitReader(pr.Body, 64*1024))
		_ = pr.Body.Close()
		if pr.StatusCode >= 500 || pr.StatusCode == http.StatusTooManyRequests {
			continue
		}

		var poll struct {
			Status string `json:"status"`
			Token  string `json:"token"`
			Email  string `json:"email"`
		}
		if err := json.Unmarshal(pb, &poll); err != nil {
			continue
		}
		switch poll.Status {
		case "pending":
			continue
		case "approved":
			if strings.TrimSpace(poll.Token) == "" {
				return fmt.Errorf("cloud returned approved link without a host token; run `veratheon link` again")
			}
			cfg := app.CloudConfig{
				URL:          base,
				Token:        poll.Token,
				BrowserToken: app.GenerateBrowserToken(),
				Email:        poll.Email,
				HostID:       h.ID(),
			}
			if err := hostcfg.WriteJSON(*configDir, "cloud.json", cfg); err != nil {
				return fmt.Errorf("save cloud.json: %w", err)
			}
			slug := pushImmediateHeartbeat(cfg, h, port, tsOrigin)
			fmt.Printf("Linked %q to %s (%s)\n", h.Name(), base, poll.Email)
			if slug != "" {
				fmt.Printf("Open:      %s/app/%s\n", base, slug)
			}
			fmt.Printf("Dashboard: %s/app\n", base)
			return nil
		default:
			if poll.Status == "" {
				return fmt.Errorf("unexpected link poll response (HTTP %d); run `veratheon link` again", pr.StatusCode)
			}
			return fmt.Errorf("link code %s; run `veratheon link` again", poll.Status)
		}
	}
	return fmt.Errorf("timed out waiting for browser approval")
}

func cmdUnlink(args []string) error {
	fs := flag.NewFlagSet("unlink", flag.ContinueOnError)
	configDir := fs.String("config-dir", hostcfg.DefaultConfigDir(), "Config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, ok := app.LoadCloudConfig(*configDir)
	if !ok {
		fmt.Println("This machine is not linked to Veratheon Cloud.")
		return nil
	}
	req, err := http.NewRequest(http.MethodPost, cfg.URL+"/api/hosts/revoke", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		c := &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, doErr := c.Do(req)
		if doErr != nil {
			fmt.Fprintf(os.Stderr, "warning: could not notify %s to revoke host token (%v); remove this machine from %s/app if it still appears.\n", cfg.URL, doErr, cfg.URL)
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode >= 300 && resp.StatusCode != http.StatusUnauthorized {
				fmt.Fprintf(os.Stderr, "warning: %s returned HTTP %d while revoking host token; remove this machine from %s/app if it still appears.\n", cfg.URL, resp.StatusCode, cfg.URL)
			}
		}
	}
	if err := os.Remove(filepath.Join(*configDir, "cloud.json")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove cloud.json: %w", err)
	}
	fmt.Printf("Unlinked this host from %s.\n", cfg.URL)
	return nil
}

func pushImmediateHeartbeat(cfg app.CloudConfig, h *hostcfg.Host, port int, fallbackOrigin string) string {
	payload := map[string]any{
		"name":          h.Name(),
		"color":         h.Color(),
		"build":         fullBuildID(),
		"os":            fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
		"port":          port,
		"origin":        fallbackOrigin,
		"reach_state":   "serve",
		"browser_token": cfg.BrowserToken,
	}
	// If local server is running, read its live reachability & session counts.
	c := &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/host/overview", port)); err == nil {
		var ov map[string]any
		if json.NewDecoder(resp.Body).Decode(&ov) == nil {
			if r, ok := ov["reach"].(map[string]any); ok {
				if addr, _ := r["address"].(string); addr != "" {
					payload["origin"] = addr
				}
				if st, _ := r["state"].(string); st != "" {
					payload["reach_state"] = st
				}
			}
			if list, ok := ov["sessions"].([]any); ok {
				payload["sessions"] = len(list)
			}
		}
		_ = resp.Body.Close()
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, cfg.URL+"/api/hosts/heartbeat", bytes.NewReader(b))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	resp, err := c.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		Host struct {
			Slug string `json:"slug"`
		} `json:"host"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 32*1024)).Decode(&out)
	return out.Host.Slug
}

func sameOriginURL(raw, expectedBase string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	isLocal := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if scheme != "https" && !(scheme == "http" && isLocal) {
		return false
	}
	baseU, err := url.Parse(strings.TrimSpace(expectedBase))
	if err != nil || baseU.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, baseU.Scheme) && strings.EqualFold(u.Host, baseU.Host)
}

func openBrowserURL(raw, expectedBase string) {
	if !sameOriginURL(raw, expectedBase) {
		return
	}
	clean := strings.TrimSpace(raw)
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("open", "--", clean)
	} else if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		if p, err := exec.LookPath("wslview"); err == nil {
			cmd = exec.Command(p, clean)
		} else if p, err := exec.LookPath("rundll32.exe"); err == nil {
			cmd = exec.Command(p, "url.dll,FileProtocolHandler", clean)
		} else {
			cmd = exec.Command("xdg-open", clean)
		}
	} else {
		cmd = exec.Command("xdg-open", clean)
	}
	if cmd.Start() == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
