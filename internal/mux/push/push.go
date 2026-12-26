package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/obs"
)

const (
	pushFile    = "push.json"
	maxSubs     = 50
	maxForwards = 16
	maxEndpoint = 2048
	sendTimeout = 10 * time.Second
	ttlSeconds  = 6 * 3600
	jwtSeconds  = 12 * 3600
	defaultSubj = "https://github.com/rafritts/veratheon"
)

// Subscription is a validated browser PushSubscription.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     Keys   `json:"keys"`
	At       int64  `json:"at,omitempty"`
}

// Message is the notification JSON payload encrypted and sent to browsers.
type Message struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Tag      string `json:"tag"`
	Key      string `json:"key"`
	URL      string `json:"url"`
	Renotify bool   `json:"renotify"`
}

type diskState struct {
	VAPID         VAPIDKeys      `json:"vapid"`
	Subscriptions []Subscription `json:"subscriptions"`
	Forwards      []string       `json:"forwards"`
}

type cachedJWT struct {
	token string
	until int64
}

// Config configures a push Sender.
type Config struct {
	ConfigDir string
	AllowHTTP bool
	Contact   string
	Client    *http.Client
	Logf      func(string, ...any)
}

// Sender manages Web Push subscriptions, peer push forwards, and delivery.
type Sender struct {
	mu        sync.Mutex
	dir       string
	allowHTTP bool
	contact   string
	client    *http.Client
	logf      func(string, ...any)

	keys     VAPIDKeys
	priv     *ecdsa.PrivateKey
	subs     []Subscription
	forwards []string
	jwts     map[string]cachedJWT
	logged   map[string]bool
}

// CleanSubscription validates and canonicalises a browser PushSubscription.
func CleanSubscription(in Subscription, allowHTTP bool) (Subscription, bool) {
	if in.Endpoint == "" || len(in.Endpoint) > maxEndpoint {
		return Subscription{}, false
	}
	u, err := url.Parse(in.Endpoint)
	if err != nil || u.Host == "" || u.User != nil {
		return Subscription{}, false
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return Subscription{}, false
	}
	p256, err1 := unb64u(in.Keys.P256DH)
	auth, err2 := unb64u(in.Keys.Auth)
	if err1 != nil || err2 != nil || len(p256) != 65 || p256[0] != 4 || len(auth) != 16 {
		return Subscription{}, false
	}
	if _, err := ecdh.P256().NewPublicKey(p256); err != nil {
		return Subscription{}, false
	}
	return Subscription{
		Endpoint: u.String(),
		Keys:     Keys{P256DH: b64u(p256), Auth: b64u(auth)},
	}, true
}

// Topic hashes a session key into a push-service Topic header value.
func Topic(key string) string {
	sum := sha256.Sum256([]byte(key))
	s := b64u(sum[:])
	if len(s) > 32 {
		return s[:32]
	}
	return s
}

// NewSender loads or generates VAPID keys and subscriptions under cfg.ConfigDir.
func NewSender(cfg Config) (*Sender, error) {
	contact := cfg.Contact
	if contact == "" {
		contact = defaultSubj
	}
	logf := cfg.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	client := cfg.Client
	if client == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if !cfg.AllowHTTP {
			dialer := &net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
				Control:   blockPrivateDial,
			}
			tr.DialContext = dialer.DialContext
		}
		client = &http.Client{
			Timeout:   sendTimeout,
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	s := &Sender{
		dir:       cfg.ConfigDir,
		allowHTTP: cfg.AllowHTTP,
		contact:   contact,
		client:    client,
		logf:      logf,
		jwts:      map[string]cachedJWT{},
		logged:    map[string]bool{},
	}
	var disk diskState
	if cfg.ConfigDir != "" {
		_ = hostcfg.ReadJSON(cfg.ConfigDir, pushFile, &disk)
	}
	priv, err := ParseVAPIDPrivate(disk.VAPID)
	needSave := false
	if err != nil {
		disk.VAPID, err = GenerateVAPID()
		if err != nil {
			return nil, err
		}
		priv, err = ParseVAPIDPrivate(disk.VAPID)
		if err != nil {
			return nil, err
		}
		needSave = true
	}
	s.keys = disk.VAPID
	s.priv = priv
	seen := map[string]bool{}
	for _, sub := range disk.Subscriptions {
		c, ok := CleanSubscription(sub, cfg.AllowHTTP)
		if ok && !seen[c.Endpoint] {
			seen[c.Endpoint] = true
			c.At = sub.At
			s.subs = append(s.subs, c)
		}
	}
	for _, f := range disk.Forwards {
		if f != "" && len(s.forwards) < maxForwards {
			s.forwards = append(s.forwards, f)
		}
	}
	if needSave {
		s.saveLocked()
	}
	return s, nil
}

func (s *Sender) saveLocked() {
	if s.dir == "" {
		return
	}
	err := hostcfg.WriteJSON(s.dir, pushFile, diskState{
		VAPID:         s.keys,
		Subscriptions: s.subs,
		Forwards:      s.forwards,
	})
	if err != nil {
		s.logOnceLocked("save", fmt.Sprintf("veratheon: could not save %s: %v", pushFile, err))
	}
}

func (s *Sender) logOnceLocked(kind, line string) {
	if s.logged[kind] {
		return
	}
	if len(s.logged) >= 256 {
		clear(s.logged)
	}
	s.logged[kind] = true
	s.logf("%s", line)
}

// LogOnce emits a failure line at most once per kind.
func (s *Sender) LogOnce(kind, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logOnceLocked(kind, line)
}

// PublicKey returns the base64url VAPID applicationServerKey.
func (s *Sender) PublicKey() string { return s.keys.PublicKey }

// Count returns the number of active browser push subscriptions.
func (s *Sender) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subs)
}

// Has reports whether endpoint is currently subscribed.
func (s *Sender) Has(endpoint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.subs {
		if sub.Endpoint == endpoint {
			return true
		}
	}
	return false
}

// Subscribe stores or refreshes a subscription, returning "", "new", or "known".
func (s *Sender) Subscribe(in Subscription) string {
	c, ok := CleanSubscription(in, s.allowHTTP)
	if !ok {
		return ""
	}
	c.At = time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	known := false
	next := make([]Subscription, 0, len(s.subs)+1)
	for _, sub := range s.subs {
		if sub.Endpoint == c.Endpoint {
			known = true
			continue
		}
		next = append(next, sub)
	}
	next = append(next, c)
	if len(next) > maxSubs {
		next = next[len(next)-maxSubs:]
	}
	s.subs = next
	s.saveLocked()
	if known {
		return "known"
	}
	return "new"
}

// Unsubscribe removes endpoint if present.
func (s *Sender) Unsubscribe(endpoint string) bool {
	if endpoint == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	next := make([]Subscription, 0, len(s.subs))
	for _, sub := range s.subs {
		if sub.Endpoint == endpoint {
			found = true
			continue
		}
		next = append(next, sub)
	}
	if !found {
		return false
	}
	s.subs = next
	s.saveLocked()
	return true
}

// Forwards returns peer origins that requested push forwarding from this host.
func (s *Sender) Forwards() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.forwards...)
}

// AddForward registers a trusted peer origin to receive forwarded attention pushes.
func (s *Sender) AddForward(origin string) {
	if origin == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.forwards {
		if f == origin {
			return
		}
	}
	s.forwards = append(s.forwards, origin)
	if len(s.forwards) > maxForwards {
		s.forwards = s.forwards[len(s.forwards)-maxForwards:]
	}
	s.saveLocked()
}

// DropForward unregisters a peer origin from push forwarding.
func (s *Sender) DropForward(origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]string, 0, len(s.forwards))
	found := false
	for _, f := range s.forwards {
		if f == origin {
			found = true
			continue
		}
		next = append(next, f)
	}
	if found {
		s.forwards = next
		s.saveLocked()
	}
}

func (s *Sender) authHeader(audience string) (string, error) {
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jwts[audience]
	if !ok || j.until-now < 600 {
		tok, err := SignVAPIDJWT(audience, s.contact, s.priv, now+jwtSeconds)
		if err != nil {
			return "", err
		}
		if len(s.jwts) >= 128 {
			clear(s.jwts)
		}
		j = cachedJWT{token: tok, until: now + jwtSeconds}
		s.jwts[audience] = j
	}
	return fmt.Sprintf("vapid t=%s, k=%s", j.token, s.keys.PublicKey), nil
}

// Send encrypts and delivers msg to all subscribers (or onlyEndpoint if non-empty).
func (s *Sender) Send(ctx context.Context, msg Message, topic, urgency, onlyEndpoint string) int {
	if urgency == "" {
		urgency = "high"
	}
	plain, err := json.Marshal(msg)
	if err != nil || len(plain) > recordSize-128 {
		return 0
	}
	s.mu.Lock()
	var targets []Subscription
	for _, sub := range s.subs {
		if onlyEndpoint == "" || sub.Endpoint == onlyEndpoint {
			targets = append(targets, sub)
		}
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return 0
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		sent int
		gone []string
	)
	for _, sub := range targets {
		wg.Add(1)
		go func(sub Subscription) {
			defer wg.Done()
			body, err := Encrypt(plain, sub.Keys, nil, nil)
			if err != nil {
				return
			}
			u, err := url.Parse(sub.Endpoint)
			if err != nil {
				return
			}
			audHost := strings.ToLower(u.Host)
			if u.Scheme == "https" {
				audHost = strings.TrimSuffix(audHost, ":443")
			} else if u.Scheme == "http" {
				audHost = strings.TrimSuffix(audHost, ":80")
			}
			auth, err := s.authHeader(strings.ToLower(u.Scheme) + "://" + audHost)
			if err != nil {
				return
			}
			pctx, cancel := context.WithTimeout(ctx, sendTimeout)
			defer cancel()
			req, err := http.NewRequestWithContext(pctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("Content-Encoding", "aes128gcm")
			req.Header.Set("Content-Length", strconv.Itoa(len(body)))
			req.Header.Set("TTL", strconv.Itoa(ttlSeconds))
			req.Header.Set("Urgency", urgency)
			req.Header.Set("Authorization", auth)
			if topic != "" {
				req.Header.Set("Topic", topic)
			}
			resp, err := s.client.Do(req)
			if err != nil {
				s.LogOnce(u.Host+" 0", fmt.Sprintf("veratheon: a notification to %s failed (network error); further failures of this kind are not logged", u.Host))
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				mu.Lock()
				sent++
				mu.Unlock()
				return
			}
			if resp.StatusCode == 404 || resp.StatusCode == 410 {
				mu.Lock()
				gone = append(gone, sub.Endpoint)
				mu.Unlock()
				return
			}
			s.LogOnce(fmt.Sprintf("%s %d", u.Host, resp.StatusCode), fmt.Sprintf("veratheon: a notification to %s failed (HTTP %d); further failures of this kind are not logged", u.Host, resp.StatusCode))
		}(sub)
	}
	wg.Wait()
	for _, ep := range gone {
		s.Unsubscribe(ep)
	}
	return sent
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func blockPrivateDial(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return obs.E(obs.BadRequest, "push: invalid dial address", err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return obs.E(obs.BadRequest, "push: invalid dial ip", err)
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || cgnatPrefix.Contains(addr) {
		return obs.E(obs.BadRequest, "push: non-public target address refused", nil)
	}
	return nil
}
