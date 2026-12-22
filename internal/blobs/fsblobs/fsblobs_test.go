package fsblobs

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/blobs/blobstest"
)

type handlerRT struct{ h http.Handler }

func (rt handlerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestBlobsContract(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetBase("http://fsblobs.local")
	client := &http.Client{Transport: handlerRT{h: s.Handler()}}

	blobstest.Run(t, s, client)
}
