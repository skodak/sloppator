package mlx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChat(t *testing.T) {
	var got ChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		if strings.Contains(string(b), "fail") {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"error":{"message":"Not enough free memory"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, d := range []string{"A light", "house", " at night."} {
			io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(must(json.Marshal(d)))+`}}]}`+"\n\n")
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL}
	var deltas []string
	text, err := c.Chat(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: []ContentPart{{Type: "text", Text: "hi"}, {Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64,AA=="}}}},
	}}, func(s string) { deltas = append(deltas, s) })
	if err != nil || text != "A lighthouse at night." {
		t.Fatalf("%q %v", text, err)
	}
	if len(deltas) != 3 || deltas[1] != "A lighthouse" {
		t.Errorf("deltas %q", deltas)
	}
	if !got.Stream || got.EnableThinking || got.Model != "m" {
		t.Errorf("request %+v", got)
	}
	raw, _ := json.Marshal(got.Messages[1])
	if !strings.Contains(string(raw), `"image_url":{"url":"data:image/jpeg;base64,AA=="}`) {
		t.Errorf("image part: %s", raw)
	}
	if _, err := c.Chat(context.Background(), ChatRequest{Model: "fail"}, nil); err == nil || !strings.Contains(err.Error(), "Not enough free memory") {
		t.Errorf("error: %v", err)
	}
	res := func(typ string) *http.Response {
		return &http.Response{Status: "503 Service Unavailable", Body: io.NopCloser(strings.NewReader(`{"error":{"message":"No.","type":"` + typ + `"}}`))}
	}
	if err := errorFrom(res("out_of_memory")); !errors.Is(err, ErrNoRoom) || err.Error() != "503 Service Unavailable: No." {
		t.Errorf("no room: %v", err)
	}
	big := res("out_of_memory")
	big.StatusCode = 400
	if err := errorFrom(big); !errors.Is(err, ErrTooBig) || err.Error() != "No." {
		t.Errorf("too big: %v", err)
	}
	if err := errorFrom(res("out_of_memory")); errors.Is(err, ErrTooBig) {
		t.Errorf("no room yet: %v", err)
	}
	if err := errorFrom(res("model_not_loaded")); errors.Is(err, ErrNoRoom) {
		t.Errorf("another 503: %v", err)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
