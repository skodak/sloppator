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

// And to a chat longer than the context window, as mlx-serve said it on 2026-12-24.
func TestChatTooLong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Prompt exceeds maximum context length: 260022 tokens requested, 90112 available (the model's served context; change it with --ctx-size / --memory-preset)","type":"invalid_request_error","param":null,"code":400}}`))
	}))
	defer srv.Close()
	_, err := (&Client{Endpoint: srv.URL}).Chat(context.Background(), ChatRequest{Model: "m"}, nil)
	if !errors.Is(err, ErrTooLong) || err.Error() != "this is too long for the chat model: 260022 tokens, it takes 90112" {
		t.Errorf("%v", err)
	}
}
