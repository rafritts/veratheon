package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/calleraddr"
)

// The door counts a caller by Fly's header, an IPv6 caller by its /64. A
// caller cannot set the key itself, and no header naming a visitor is
// believed here: the website never calls this door.
func TestServeHTTPRecordsTheCallerKey(t *testing.T) {
	s := newTestServer(&fakeDo{}, &fakeRedeem{})
	s.cfg.AddrHeader = "Fly-Client-IP"
	var got string
	s.handler = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get(addrHeader) })
	cases := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"IPv4 from Fly's header", map[string]string{"Fly-Client-IP": "203.0.113.9"}, "203.0.113.9"},
		{"IPv6 by its /64", map[string]string{"Fly-Client-IP": "2001:db8:9:9:1:2:3:4"}, "2001:db8:9:9::/64"},
		{"a caller's own key is overwritten", map[string]string{"Fly-Client-IP": "203.0.113.9", addrHeader: "198.51.100.1"}, "203.0.113.9"},
		{"a visitor header is not believed", map[string]string{"Fly-Client-IP": "203.0.113.9",
			calleraddr.WebSecretHeader: "anything", calleraddr.VisitorHeader: "198.51.100.1"}, "203.0.113.9"},
		{"X-Forwarded-For is not read", map[string]string{"Fly-Client-IP": "203.0.113.9", "X-Forwarded-For": "198.51.100.1"}, "203.0.113.9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/mcp", nil)
			for k, v := range c.headers {
				r.Header.Set(k, v)
			}
			s.ServeHTTP(httptest.NewRecorder(), r)
			if got != c.want {
				t.Fatalf("key %q, want %q", got, c.want)
			}
		})
	}
}
