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
	r := ImageRequest{Model: "m", Prompt: "p\\n", Seed: 7, Image: "AAAA", Refs: []string{"BBBB"}, Strength: &s, Stream: true, Preview: true, PreviewMaxSide: 256}
	b, err := r.StoredJSON(Ref{Source: 42}, []Ref{{Source: 43}})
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
	if img, ok := m["image"].(map[string]any); !ok || img["source_id"] != float64(42) {
		t.Errorf("image not a reference: %s", b)
	}
	back, src, refs, err := ParseStored(b)
	if err != nil || len(refs) != 1 || refs[0].Source != 43 || back.Refs != nil || src != (Ref{Source: 42}) || back.Image != "" || back.Seed != 7 || *back.Strength != 0.5 || back.Prompt != r.Prompt {
		t.Errorf("parse: %+v %v %v", back, src, err)
	}
	plain, _ := ImageRequest{Model: "m", Prompt: "x", Seed: 1}.StoredJSON(Ref{}, nil)
	if string(plain) != `{"model":"m","prompt":"x","seed":1}` {
		t.Errorf("plain %s", plain)
	}
	if _, src, _, _ := ParseStored(plain); src.ID() != 0 {
		t.Error("source on plain")
	}
	// Before there were sources.
	if _, src, _, err := ParseStored([]byte(`{"image":{"drip_id":9},"seed":1}`)); err != nil || src != (Ref{Drip: 9}) {
		t.Error(src, err)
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
