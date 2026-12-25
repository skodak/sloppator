package mlx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The alias of a model, and none where a server says something else there.
func TestAlias(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"alias":"possums","id":"a/pic"},{"id":"a/plain"},{"alias":["x"],"id":"a/odd"}]}`))
	}))
	defer srv.Close()
	info, err := (&Client{Endpoint: srv.URL}).Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a/pic": "possums", "a/plain": "", "a/odd": ""} {
		if m, ok := info.Find(id); !ok || m.Alias != want {
			t.Errorf("%s: %+v", id, m)
		}
	}
}
