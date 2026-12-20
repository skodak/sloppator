package mlx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The answer of mlx-serve to an image for a model that only reads text.
func TestChatBlind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"This model is serving without its vision tower (--no-vision, no vision weights, or on the Neural Engine); image/video content is not supported","type":"invalid_request_error","param":null,"code":400}}`))
	}))
	defer srv.Close()
	if _, err := (&Client{Endpoint: srv.URL}).Chat(context.Background(), ChatRequest{Model: "m"}, nil); !errors.Is(err, ErrBlind) {
		t.Errorf("%v", err)
	}
}
