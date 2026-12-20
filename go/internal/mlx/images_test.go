package mlx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStoredJSON(t *testing.T) {
	s := 0.5
	r := ImageRequest{Model: "m", Prompt: "p\\n", Seed: 7, Image: "AAAA", Strength: &s, Stream: true, Preview: true, PreviewMaxSide: 256}
	b, err := r.StoredJSON(42)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	if _, ok := m["stream"]; ok {
		t.Error("stream stored")
	}
	if _, ok := m["preview"]; ok {
		t.Error("preview stored")
	}
	if img, ok := m["image"].(map[string]any); !ok || img["image_id"] != float64(42) {
		t.Errorf("image not a reference: %s", b)
	}
	back, src, err := ParseStored(b)
	if err != nil || src != 42 || back.Image != "" || back.Seed != 7 || *back.Strength != 0.5 || back.Prompt != r.Prompt {
		t.Errorf("parse: %+v %d %v", back, src, err)
	}
	plain, _ := ImageRequest{Model: "m", Prompt: "x", Seed: 1}.StoredJSON(0)
	if string(plain) != `{"model":"m","prompt":"x","seed":1}` {
		t.Errorf("plain %s", plain)
	}
	if _, src, _ := ParseStored(plain); src != 0 {
		t.Error("source on plain")
	}
}

func TestErrNoEdit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"message":"instruction editing (mode:\"edit\") requires a FLUX.2, Mage-Flow-Edit, Qwen-Image-2.1 or Ming-Image model with its vision tower (re-convert with the current converter)","type":"invalid_request_error"}}`))
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	if _, err := c.GenerateImage(context.Background(), ImageRequest{Mode: ModeEdit}, nil); !errors.Is(err, ErrNoEdit) {
		t.Fatal(err)
	}
}
