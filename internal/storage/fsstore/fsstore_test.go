package fsstore

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/storage/storetest"
)

type handlerRT struct{ h http.Handler }

func (rt handlerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestStoreContract(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetBase("http://fsstore.local")
	orig := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: handlerRT{h: s.Handler()}}
	t.Cleanup(func() { http.DefaultClient = orig })

	storetest.Run(t, s, storetest.Options{LargeSize: 4 << 20})
}
