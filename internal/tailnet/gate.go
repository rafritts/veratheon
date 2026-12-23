package tailnet

// The front door on the tailnet: who gets a connection at all, and for how long.
//
//   - At accept, before TLS or HTTP, the caller's address is checked (checker.check). A
//     caller that is not the owner's own device is dropped there: no handshake, no
//     request, no response. While the check runs the connection is "pending": at most
//     maxPendingPerSource per caller address and maxPending in all, any more are dropped
//     at once, so one device flooding connections cannot use up the room the owner's
//     devices need. (Tailnet source addresses are authenticated by WireGuard: a device
//     cannot pose as another's address.)
//   - A caller refused for who it is (another user, tagged, shared in; not "unsure", and
//     not a refusal because this node itself is signed out) is remembered for refusedFor,
//     and its connections are dropped at accept without asking Tailscale again. This is
//     forgotten at once whenever Tailscale reports any change (so a device given to the
//     owner gets in at once), and the memory holds at most maxSources addresses.
//   - Every request is checked again (checker.guard), which catches changes in between.
//   - Admitted connections are kept in a registry and checked again whenever Tailscale
//     reports a change (this node's state, its own node, any peer: the IPN bus) and on a
//     timer as a backstop. This matters for WebSockets: a terminal socket is one request,
//     upgraded, that can stay open for days.
//       refuse (a definite no, e.g. the device was tagged, given to another user, shared;
//               this node signed out or was tagged)          -> closed at once
//       this node's owner is no longer the one that admitted it -> closed at once
//       unsure (Tailscale cannot answer right now, the node is reconnecting, or the
//               caller is missing from its map, as a deleted device is)
//                                                            -> closed if still unsure
//                                                               after the grace period;
//                                                               an answer of allow before
//                                                               then keeps it open
//     So a short hiccup, such as the host waking from sleep, drops nothing, a deleted
//     device's connection lasts at most about grace + the fast re-check interval, and a
//     definite change cuts it off within moments of Tailscale learning of it.
//   - The HTTP server: a header must arrive within readHeaderTimeout (this also bounds the
//     TLS handshake), an idle keep-alive connection is closed after idleTimeout. There is
//     no read or write timeout on bodies or upgraded connections, so uploads may be slow
//     and terminal sockets may idle; those are bounded by the re-checks above and by the
//     Veratheon server's own ping, which ends a socket whose device stops answering.

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"tailscale.com/tailcfg"
)

type frontOptions struct {
	readHeaderTimeout time.Duration
	idleTimeout       time.Duration
	recheckEvery      time.Duration // backstop re-check of open connections
	unsureEvery       time.Duration // re-check while any connection is unsure
	grace             time.Duration // how long an open connection may stay unsure
	maxPending        int           // connections being checked at accept, at most
	maxPendingPerSrc  int           // of those, from one caller address
	refusedFor        time.Duration // how long a refused caller is remembered
	maxSources        int           // addresses tracked (pending or refused), at most
	logEvery          time.Duration // logLimiter interval
}

func defaultFrontOptions() frontOptions {
	return frontOptions{
		readHeaderTimeout: 15 * time.Second,
		idleTimeout:       2 * time.Minute,
		recheckEvery:      20 * time.Second,
		unsureEvery:       5 * time.Second,
		grace:             30 * time.Second,
		maxPending:        256,
		maxPendingPerSrc:  4,
		refusedFor:        10 * time.Second,
		maxSources:        4096,
		logEvery:          time.Minute,
	}
}

// gate wraps the raw tailnet listener: Accept returns only admitted connections.
type gate struct {
	inner net.Listener
	check *checker
	logs  *logLimiter
	opts  frontOptions

	out       chan net.Conn
	done      chan struct{}
	closeOnce sync.Once
	pending   atomic.Int32
	kickCh    chan struct{}

	mu    sync.Mutex
	conns map[*admittedConn]struct{}

	srcMu   sync.Mutex
	sources map[netip.Addr]*source
}

// source is what the gate keeps about one caller address.
type source struct {
	pending      int
	refusedUntil time.Time
}

type admittedConn struct {
	net.Conn
	g    *gate
	user tailcfg.UserID // the owner that admitted it
	once sync.Once

	unsureSince time.Time // guarded by g.mu
}

func (c *admittedConn) Close() error {
	c.once.Do(func() {
		c.g.mu.Lock()
		delete(c.g.conns, c)
		c.g.mu.Unlock()
	})
	return c.Conn.Close()
}

func newGate(inner net.Listener, k *checker, logs *logLimiter, opts frontOptions) *gate {
	g := &gate{
		inner:   inner,
		check:   k,
		logs:    logs,
		opts:    opts,
		out:     make(chan net.Conn),
		done:    make(chan struct{}),
		kickCh:  make(chan struct{}, 1),
		conns:   map[*admittedConn]struct{}{},
		sources: map[netip.Addr]*source{},
	}
	go g.acceptLoop()
	go g.recheckLoop()
	return g
}

func (g *gate) acceptLoop() {
	for {
		c, err := g.inner.Accept()
		if err != nil {
			g.Close()
			return
		}
		ip := addrOf(c)
		if why := g.reserve(ip, time.Now()); why != "" {
			g.logs.note("dropped a connection: " + why)
			c.Close()
			continue
		}
		go g.admitConn(c, ip)
	}
}

func addrOf(c net.Conn) netip.Addr {
	ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// reserve takes a pending slot for a connection from ip, or says why it is dropped.
func (g *gate) reserve(ip netip.Addr, now time.Time) string {
	g.srcMu.Lock()
	defer g.srcMu.Unlock()
	s := g.sources[ip]
	if s != nil && now.Before(s.refusedUntil) {
		return "refused moments ago"
	}
	if s != nil && s.pending >= g.opts.maxPendingPerSrc {
		return "too many from one device are waiting to be checked"
	}
	if int(g.pending.Load()) >= g.opts.maxPending {
		return "too many are waiting to be checked"
	}
	if s == nil {
		if len(g.sources) >= g.opts.maxSources {
			g.sweepLocked(now)
		}
		if len(g.sources) >= g.opts.maxSources {
			return "too many devices are being checked"
		}
		s = &source{}
		g.sources[ip] = s
	}
	s.pending++
	g.pending.Add(1)
	return ""
}

// release gives the slot back; refused says the caller was refused for who it is.
func (g *gate) release(ip netip.Addr, refused bool, now time.Time) {
	g.srcMu.Lock()
	defer g.srcMu.Unlock()
	g.pending.Add(-1)
	s := g.sources[ip]
	if s == nil {
		return
	}
	s.pending--
	if refused {
		s.refusedUntil = now.Add(g.opts.refusedFor)
	}
	if s.pending <= 0 && !now.Before(s.refusedUntil) {
		delete(g.sources, ip)
	}
}

// sweepLocked forgets addresses with nothing pending and no live refusal.
func (g *gate) sweepLocked(now time.Time) {
	for ip, s := range g.sources {
		if s.pending <= 0 && !now.Before(s.refusedUntil) {
			delete(g.sources, ip)
		}
	}
}

// forgetRefusals: Tailscale reported a change, so every remembered refusal may be stale.
func (g *gate) forgetRefusals() {
	g.srcMu.Lock()
	defer g.srcMu.Unlock()
	for ip, s := range g.sources {
		s.refusedUntil = time.Time{}
		if s.pending <= 0 {
			delete(g.sources, ip)
		}
	}
}

func (g *gate) admitConn(c net.Conn, ip netip.Addr) {
	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	self, sv, why := g.check.selfNow(ctx)
	v, reason := g.check.judge(ctx, self, sv, why, c.RemoteAddr().String())
	cancel()
	// Remember only a definite no about the caller itself.
	g.release(ip, v == refuse && sv == allow, time.Now())
	if v != allow {
		g.logs.note("dropped a connection: " + reason)
		c.Close()
		return
	}
	ac := &admittedConn{Conn: c, g: g, user: self.user}
	g.mu.Lock()
	g.conns[ac] = struct{}{}
	g.mu.Unlock()
	select {
	case g.out <- ac:
	case <-g.done:
		ac.Close()
	}
}

func (g *gate) Accept() (net.Conn, error) {
	select {
	case c := <-g.out:
		return c, nil
	case <-g.done:
		return nil, net.ErrClosed
	}
}

// Close stops accepting and closes every admitted connection.
func (g *gate) Close() error {
	g.closeOnce.Do(func() {
		close(g.done)
		g.inner.Close()
		for _, c := range g.open() {
			c.Close()
		}
	})
	return nil
}

func (g *gate) Addr() net.Addr { return g.inner.Addr() }

func (g *gate) open() []*admittedConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]*admittedConn, 0, len(g.conns))
	for c := range g.conns {
		out = append(out, c)
	}
	return out
}

// kick says Tailscale reported a change: remembered refusals are forgotten at once, and
// open connections are checked again soon (several kicks in a row make one re-check).
func (g *gate) kick() {
	g.forgetRefusals()
	select {
	case g.kickCh <- struct{}{}:
	default:
	}
}

func (g *gate) recheckLoop() {
	t := time.NewTimer(g.opts.recheckEvery)
	defer t.Stop()
	for {
		select {
		case <-g.done:
			return
		case <-g.kickCh:
		case <-t.C:
		}
		anyUnsure := g.recheck(time.Now())
		next := g.opts.recheckEvery
		if anyUnsure {
			next = g.opts.unsureEvery
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(next)
	}
}

// recheck judges every open connection again (see the top of this file) and reports
// whether any is left unsure.
func (g *gate) recheck(now time.Time) (anyUnsure bool) {
	conns := g.open()
	if len(conns) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	self, sv, why := g.check.selfNow(ctx)
	cancel()
	// Tailscale is asked once per device, not per connection (a page holds several), and
	// each question has its own time limit, so one slow answer cannot leave the rest unsure.
	type answer struct {
		v      verdict
		reason string
	}
	byDevice := map[string]answer{}
	for _, c := range conns {
		addr := c.RemoteAddr().String()
		device := addr
		if host, _, err := net.SplitHostPort(addr); err == nil {
			device = host
		}
		a, ok := byDevice[device]
		if !ok {
			ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
			a.v, a.reason = g.check.judge(ctx, self, sv, why, addr)
			cancel()
			byDevice[device] = a
		}
		v, reason := a.v, a.reason
		if v == allow && self.user != c.user {
			v, reason = refuse, "this device's owner changed"
		}
		switch v {
		case allow:
			g.mu.Lock()
			c.unsureSince = time.Time{}
			g.mu.Unlock()
		case refuse:
			g.logs.note("closed an open connection: " + reason)
			c.Close()
		case unsure:
			g.mu.Lock()
			if c.unsureSince.IsZero() {
				c.unsureSince = now
			}
			expired := now.Sub(c.unsureSince) >= g.opts.grace
			g.mu.Unlock()
			if expired {
				g.logs.note("closed an open connection: it could not be checked again in time (" + reason + ")")
				c.Close()
			} else {
				anyUnsure = true
			}
		}
	}
	return anyUnsure
}
