package calleraddr

import (
	"net/http/httptest"
	"testing"
)

func TestKey(t *testing.T) {
	cases := []struct{ in, want string }{
		{"203.0.113.7", "203.0.113.7"},
		{" 203.0.113.7 ", "203.0.113.7"},
		{"::ffff:203.0.113.7", "203.0.113.7"},
		{"2001:db8:1:2:3:4:5:6", "2001:db8:1:2::/64"},
		{"2001:db8:1:2:ffff:ffff:ffff:ffff", "2001:db8:1:2::/64"},
		{"2001:db8:1:3::1", "2001:db8:1:3::/64"},
		{"[2001:db8:1:2::9]", "2001:db8:1:2::/64"},
		{"fe80::1%eth0", "fe80::/64"},
		{"::1", "::/64"},
		{"not an address", "not an address"},
		{"", ""},
	}
	for _, c := range cases {
		if got := Key(c.in); got != c.want {
			t.Errorf("Key(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSameSlash64IsOneCaller(t *testing.T) {
	if Key("2001:db8:a:b::1") != Key("2001:db8:a:b:dead:beef:0:1") {
		t.Fatal("two addresses in one /64 must count as one caller")
	}
	if Key("2001:db8:a:b::1") == Key("2001:db8:a:c::1") {
		t.Fatal("two /64s must count apart")
	}
}

func TestAddr(t *testing.T) {
	secret := "a web secret of at least thirty-two bytes"
	fly := Source{ProxyHeader: "Fly-Client-IP", WebSecret: secret}
	cases := []struct {
		name    string
		src     Source
		headers map[string]string
		want    string
	}{
		{"the website's call names the visitor", fly,
			map[string]string{WebSecretHeader: secret, VisitorHeader: "198.51.100.9", "Fly-Client-IP": "76.76.21.1"}, "198.51.100.9"},
		{"a visitor address without the secret is ignored", fly,
			map[string]string{VisitorHeader: "198.51.100.9", "Fly-Client-IP": "203.0.113.7"}, "203.0.113.7"},
		{"a visitor address with a wrong secret is ignored", fly,
			map[string]string{WebSecretHeader: "guess", VisitorHeader: "198.51.100.9", "Fly-Client-IP": "203.0.113.7"}, "203.0.113.7"},
		{"the secret without an address falls back to the proxy's", fly,
			map[string]string{WebSecretHeader: secret, "Fly-Client-IP": "76.76.21.1"}, "76.76.21.1"},
		{"a door with no web secret never believes the visitor header", Source{ProxyHeader: "Fly-Client-IP"},
			map[string]string{WebSecretHeader: "", VisitorHeader: "198.51.100.9", "Fly-Client-IP": "203.0.113.7"}, "203.0.113.7"},
		{"X-Forwarded-For is never read", fly,
			map[string]string{"X-Forwarded-For": "198.51.100.9", "Fly-Client-IP": "203.0.113.7"}, "203.0.113.7"},
		{"no proxy header: the connection's", Source{}, map[string]string{"Fly-Client-IP": "198.51.100.9"}, "192.0.2.1"},
		{"proxy header missing: the connection's", fly, nil, "192.0.2.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "192.0.2.1:4321"
			for k, v := range c.headers {
				r.Header.Set(k, v)
			}
			if got := c.src.Addr(r); got != c.want {
				t.Fatalf("Addr = %q, want %q", got, c.want)
			}
		})
	}
}

func TestKeyOfRequestBucketsIPv6(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Fly-Client-IP", "2001:db8:1:2::77")
	if got := (Source{ProxyHeader: "Fly-Client-IP"}).Key(r); got != "2001:db8:1:2::/64" {
		t.Fatalf("Key = %q", got)
	}
}
