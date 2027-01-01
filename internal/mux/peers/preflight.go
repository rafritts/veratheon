package peers

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
)

const (
	LinksDNS      = "https://login.tailscale.com/admin/dns"
	LinksDownload = "https://tailscale.com/download"
)

// CheckTailscale verifies that the system Tailscale CLI is installed, the daemon
// is running and signed in, and MagicDNS is active for this machine.
func CheckTailscale(tsBin string, timeout time.Duration) (string, *TailscaleStatusData, error) {
	if strings.TrimSpace(tsBin) == "" {
		return "", nil, obs.E(
			obs.TailscaleUnavailable,
			"Tailscale is required but was not found on this machine. Install Tailscale ("+LinksDownload+") and sign in with `tailscale up`, then try again.",
			nil,
		)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	st := TailscaleStatus(tsBin, timeout)
	if st == nil {
		return "", nil, obs.E(
			obs.TailscaleUnavailable,
			"Tailscale is installed but not answering. Start the Tailscale app/daemon and sign in (`tailscale up`), then try again.",
			nil,
		)
	}
	switch st.BackendState {
	case "Running":
	case "NeedsLogin":
		return "", st, obs.E(
			obs.TailscaleUnavailable,
			"Tailscale is not signed in. Sign in via the Tailscale app or run `tailscale up`, then try again.",
			nil,
		)
	case "NeedsMachineAuth":
		return "", st, obs.E(
			obs.TailscaleUnavailable,
			"This device is waiting for Tailscale approval. Approve it at "+LinksMachines+", then try again.",
			nil,
		)
	default:
		return "", st, obs.Ef(
			obs.TailscaleUnavailable,
			nil,
			"Tailscale is not running (state: %s). Start Tailscale or run `tailscale up`, then try again.",
			st.BackendState,
		)
	}
	selfDNS := ""
	if st.Self != nil {
		selfDNS = DNSName(st.Self.DNSName)
	}
	if selfDNS == "" {
		return "", st, obs.E(
			obs.TailscaleUnavailable,
			"Tailscale MagicDNS is not enabled on this tailnet. Turn on MagicDNS at "+LinksDNS+", then try again.",
			nil,
		)
	}
	if st.Self != nil && len(st.Self.Tags) > 0 {
		return "", st, obs.Ef(
			obs.TailscaleUnavailable,
			nil,
			"this machine uses Tailscale tags (%s), which have no single user owner. Veratheon requires an untagged, user-owned Tailscale node so remote access stays locked to your account.",
			strings.Join(st.Self.Tags, ", "),
		)
	}
	return selfDNS, st, nil
}

// EnsureTailscaleServe verifies system Tailscale is running and automatically
// publishes http://127.0.0.1:<port> over Tailscale HTTPS on the same port.
func EnsureTailscaleServe(tsBin string, port int, timeout time.Duration) (string, *TailscaleStatusData, error) {
	return EnsureTailscaleServeProxy(tsBin, port, port, timeout)
}

// EnsureTailscaleServeProxy verifies system Tailscale is running and automatically
// publishes http://127.0.0.1:<targetPort> at https://<host>:<httpsPort> if it is not
// already served. Returns the reachable HTTPS origin (e.g. https://host.tail.ts.net:8372).
func EnsureTailscaleServeProxy(tsBin string, httpsPort, targetPort int, timeout time.Duration) (string, *TailscaleStatusData, error) {
	if httpsPort <= 0 || httpsPort > 65535 {
		return "", nil, obs.Ef(obs.BadRequest, nil, "invalid https port %d", httpsPort)
	}
	if targetPort <= 0 || targetPort > 65535 {
		return "", nil, obs.Ef(obs.BadRequest, nil, "invalid target port %d", targetPort)
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	selfDNS, st, err := CheckTailscale(tsBin, minDuration(timeout, 5*time.Second))
	if err != nil {
		return "", st, err
	}

	serveCfg := TailscaleRawJSON(tsBin, []string{"serve", "status", "--json"}, minDuration(timeout, 5*time.Second))
	if served, addr := ServedAt(serveCfg, targetPort, selfDNS); served {
		if addr == "" {
			addr = defaultHTTPSOrigin(selfDNS, httpsPort)
		}
		return addr, st, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		tsBin,
		"serve",
		"--bg",
		fmt.Sprintf("--https=%d", httpsPort),
		fmt.Sprintf("http://127.0.0.1:%d", targetPort),
	)
	cmd.WaitDelay = time.Second
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			return "", st, obs.Ef(
				obs.TailscaleUnavailable,
				runErr,
				"failed to run `%s`: %s",
				ServeCommandFor(httpsPort, targetPort),
				detail,
			)
		}
		return "", st, obs.Ef(
			obs.TailscaleUnavailable,
			runErr,
			"failed to run `%s`: %v",
			ServeCommandFor(httpsPort, targetPort),
			runErr,
		)
	}

	serveCfg = TailscaleRawJSON(tsBin, []string{"serve", "status", "--json"}, minDuration(timeout, 5*time.Second))
	if served, addr := ServedAt(serveCfg, targetPort, selfDNS); served && addr != "" {
		return addr, st, nil
	}
	return defaultHTTPSOrigin(selfDNS, httpsPort), st, nil
}

func defaultHTTPSOrigin(dns string, port int) string {
	if port == 443 {
		return "https://" + dns
	}
	return fmt.Sprintf("https://%s:%d", dns, port)
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
