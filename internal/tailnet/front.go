package tailnet

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
)

// watchBus kicks the gate whenever the library reports a change of state, of this node,
// or of any peer. It reconnects if the watch ends, until ctx is done.
func watchBus(lc *local.Client) func(ctx context.Context, kick func()) {
	return func(ctx context.Context, kick func()) {
		for ctx.Err() == nil {
			w, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState|ipn.NotifyPeerChanges)
			if err == nil {
				for {
					n, err := w.Next()
					if err != nil {
						break
					}
					if n.State != nil || n.SelfChange != nil || len(n.PeersChanged) > 0 || len(n.PeersRemoved) > 0 {
						kick()
					}
				}
				w.Close()
			}
			kick() // the watch broke: whatever happened meanwhile, look again
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// front serves the tailnet: waits until the node can serve, opens the listener, puts the
// gate, TLS (wrap) and the HTTP server with its timeouts in front of next, and starts
// over if serving stops.
type front struct {
	status  statusSource
	check   *checker
	listen  func() (net.Listener, error)
	wrap    func(net.Listener) net.Listener
	next    http.Handler
	watch   func(ctx context.Context, kick func())
	opts    frontOptions
	logf    func(string, ...any)
	logs    *logLimiter
	serving atomic.Bool

	mu   sync.Mutex
	gate *gate // the current one, while serving
}

func (f *front) current() *gate {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gate
}

func (f *front) run(ctx context.Context) {
	if f.logs == nil {
		f.logs = newLogLimiter(f.logf, f.opts.logEvery)
	}
	if f.watch != nil {
		go f.watch(ctx, func() {
			if g := f.current(); g != nil {
				g.kick()
			}
		})
	}
	last := ""
	say := func(s string) {
		if s != last {
			last = s
			f.logf("%s", s)
		}
	}
	handler := f.check.guard(f.logs, f.next)
	for ctx.Err() == nil {
		st, err := f.status.StatusWithoutPeers(ctx)
		switch {
		case err != nil:
			say("the library is not answering yet")
		case st.BackendState == "NeedsLogin":
			say("waiting for sign-in (run veratheon connect)")
		case st.BackendState == "NeedsMachineAuth":
			say("waiting for a tailnet administrator to approve this device")
		case st.BackendState != "Running":
			say("connecting (" + st.BackendState + ")")
		case len(missingPrereqs(st)) > 0:
			say("signed in, but the tailnet lacks: " + joinComma(missingPrereqs(st)))
		default:
			ln, err := f.listen()
			if err != nil {
				say("could not open the tailnet listener: " + err.Error())
				break
			}
			say("serving Veratheon on the tailnet")
			g := newGate(ln, f.check, f.logs, f.opts)
			f.mu.Lock()
			f.gate = g
			f.mu.Unlock()
			var l net.Listener = g
			if f.wrap != nil {
				l = f.wrap(g)
			}
			hs := &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: f.opts.readHeaderTimeout,
				IdleTimeout:       f.opts.idleTimeout,
				ErrorLog:          newLimitedLogger(f.logs, "errors from callers' connections (TLS handshakes, malformed requests)"),
			}
			f.serving.Store(true)
			stop := context.AfterFunc(ctx, func() { hs.Close() })
			err = hs.Serve(l)
			stop()
			f.serving.Store(false)
			g.Close()
			f.mu.Lock()
			f.gate = nil
			f.mu.Unlock()
			if !errors.Is(err, http.ErrServerClosed) {
				say("stopped serving: " + err.Error())
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

func joinComma(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}
