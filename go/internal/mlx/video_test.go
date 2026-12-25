package mlx

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func videoServer(t *testing.T, answer string) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil || r.URL.Path != "/v1/video/generations" || m["stream"] != true || m["num_frames"] != 9.0 {
			t.Errorf("%s %v %v", r.URL.Path, m, err)
		}
		io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return &Client{Endpoint: srv.URL}
}

func TestGenerateVideo(t *testing.T) {
	rgb := make([]byte, 64*32*3*9)
	for i := range rgb {
		rgb[i] = byte(i * i >> 3)
	}
	pcm := bytes.Repeat([]byte{1, 2, 3, 4}, 30001)
	b64 := base64.StdEncoding.EncodeToString
	head := `"frames":9,"height":32,"width":64,"fps":24,"format":"rgb8","data":"`
	progress := "data: {\"type\":\"progress\",\"stage\":\"de\\\"noise}\",\"step\":3,\"total\":8}\n\n: a comment\n\n"
	sound := `,"audio_sample_rate":48000,"audio_channels":2,"audio_format":"pcm_s16le","audio_data":"` + b64(pcm) + `"`
	whole := progress + `data: {"type":"complete",` + head + b64(rgb) + `"` + sound + "}\n\ndata: [DONE]\n\n"
	for _, c := range []struct {
		name, answer, err string
		sound             int
	}{
		{"all", whole, "", len(pcm)},
		{"spaces and slashes", strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(whole, `":`, `" : `), `,"`, ` , "`), "/", `\/`), "", len(pcm)},
		{"silent, no line at the end", `data: {"type":"complete",` + head + b64(rgb) + `"}`, "", 0},
		{"short", `data: {"type":"complete",` + head + b64(rgb[:len(rgb)-3]) + "\"}\n\n", "ends at frame 8 of 9", 0},
		{"long", `data: {"type":"complete",` + head + b64(append(rgb, 0, 0, 0)) + "\"}\n\n", "more data", 0},
		{"broken off", whole[:len(whole)/2], "unexpected EOF", 0},
		{"no result", progress, "without a result", 0},
		{"no video", "data: {\"type\":\"complete\"}\n\n", "without a video", 0},
		{"error", progress + "data: {\"type\":\"error\",\"message\":\"no\"}\n\n", "generation failed: no", 0},
		{"other format", strings.Replace(whole, "rgb8", "rgb10", 1), "does not know", 0},
		{"garbage", "data: {\"type\"\n\n", "bad SSE event", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []byte
			steps := ""
			v, err := videoServer(t, c.answer).GenerateVideo(context.Background(), VideoRequest{Model: "m", Prompt: "p", Frames: 9},
				func(p Progress) { steps += fmt.Sprint(p.Stage, p.Step, "/", p.Total) },
				func(v *Video, n int, b []byte) error {
					if n*64*32*3 != len(got) || v.Width != 64 || v.Height != 32 || v.FPS != 24 {
						t.Errorf("frame %d of %+v", n, v)
					}
					got = append(got, b...)
					return nil
				})
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, rgb) || v.Frames != 9 || len(v.Sound) != c.sound || c.sound > 0 && (!bytes.Equal(v.Sound, pcm) || v.Rate != 48000 || v.Channels != 2) {
				t.Errorf("%d bytes, sound %d, %d Hz", len(got), len(v.Sound), v.Rate)
			}
			if c.answer[:9] == whole[:9] && strings.Contains(c.answer, "progress") && steps != `de"noise}3/8` {
				t.Error(steps)
			}
		})
	}
	if _, err := videoServer(t, "data: {\"type\":\"error\",\"code\":\"out_of_memory\",\"message\":\"no\"}\n\n").
		GenerateVideo(context.Background(), VideoRequest{Frames: 9}, nil, nil); !errors.Is(err, ErrTooBig) || !errors.Is(err, ErrNoRoom) {
		t.Error(err)
	}
	stop := errors.New("stop")
	if _, err := videoServer(t, whole).GenerateVideo(context.Background(), VideoRequest{Frames: 9}, nil,
		func(*Video, int, []byte) error { return stop }); !errors.Is(err, stop) {
		t.Error(err)
	}
}
