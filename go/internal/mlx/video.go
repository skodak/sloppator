package mlx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// VideoRequest is the JSON body of POST /v1/video/generations, as far as LTX takes it, with the pictures of MiniMax.
type VideoRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Frames int    `json:"num_frames"` // 8n+1, 24 in a second
	Seed   int64  `json:"seed"`
	Steps  int    `json:"steps,omitempty"`
	// As in ImageRequest.
	LoRAPaths  []string  `json:"lora_paths,omitempty"`
	LoRAScales []float64 `json:"lora_scales,omitempty"`
	// Pipeline is "" (one_stage), "two_stage" or "two_stage_hq": first small, then refined.
	Pipeline string `json:"pipeline,omitempty"`
	// STG steers away from a damaged version of the video; only two_stage does.
	STG float64 `json:"stg_scale,omitempty"`
	// The pictures it begins and ends with: PNG or JPEG as plain base64.
	First string `json:"first_frame_image,omitempty"`
	Last  string `json:"last_frame_image,omitempty"`
	// Audio is a sound the video is made to, and which then plays in it: WAV as plain base64. Only LTX, and with two stages.
	Audio string `json:"audio,omitempty"`
	// Refs are pictures to follow instead, for models that begin with none: "<Picture 1>" in the prompt is the first.
	Refs []string `json:"ref_images,omitempty"`
	// RefVideos are followed too: "<Video 1>".
	RefVideos []RefVideo `json:"ref_videos,omitempty"`
	// RefAudios are sounds to follow, WAV as plain base64: "<Audio 1>".
	RefAudios []string `json:"ref_audios,omitempty"`
	// RefSize is "" (match: like the video) or "max", which is several times slower.
	RefSize string `json:"ref_image_size,omitempty"`
	// Transport only.
	Stream         bool `json:"stream,omitempty"`
	Preview        bool `json:"preview,omitempty"`
	PreviewMaxSide int  `json:"preview_max_side,omitempty"`
}

// RefVideo is a video to follow: its pictures, 24 in a second, as PNG or JPEG in plain base64.
type RefVideo struct {
	Frames []string `json:"frames"`
}

// StoredJSON is what is kept with a video: the request without what is only transport.
// The sources it begins and ends with, or follows, are named by their ids instead, as in ImageRequest.StoredJSON.
func (r VideoRequest) StoredJSON(firstID, lastID int64, ids, videoIDs, audioIDs []int64, frames map[int64]int) ([]byte, error) {
	r.Stream, r.Preview, r.PreviewMaxSide = false, false, 0
	refs := map[string]Ref{}
	if r.First != "" {
		refs["first_frame_image"] = Ref{Source: firstID, Frame: frames[firstID]}
	}
	if r.Last != "" {
		refs["last_frame_image"] = Ref{Source: lastID, Frame: frames[lastID]}
	}
	if r.Audio != "" {
		refs["audio"], audioIDs = Ref{Source: audioIDs[0]}, nil
	}
	var pictures []Ref
	for _, id := range ids {
		pictures = append(pictures, Ref{Source: id, Frame: frames[id]})
	}
	var videos, audios []Ref
	for _, id := range videoIDs {
		videos = append(videos, Ref{Source: id})
	}
	for _, id := range audioIDs {
		audios = append(audios, Ref{Source: id})
	}
	r.First, r.Last, r.Audio, r.Refs, r.RefVideos, r.RefAudios = "", "", "", nil, nil, nil
	b, err := json.Marshal(r)
	if err != nil || len(refs)+len(pictures)+len(videos)+len(audios) == 0 {
		return b, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, id := range refs {
		m[k] = id
	}
	if len(pictures) > 0 {
		m["ref_images"] = pictures
	}
	if len(videos) > 0 {
		m["ref_videos"] = videos
	}
	if len(audios) > 0 {
		m["ref_audios"] = audios
	}
	return json.Marshal(m)
}

// VideoImages are the ids of the sources that a stored request began and ended with, 0 = none.
func VideoImages(stored []byte) (first, last int64) {
	var m struct {
		First Ref `json:"first_frame_image"`
		Last  Ref `json:"last_frame_image"`
	}
	_ = json.Unmarshal(stored, &m)
	return m.First.ID(), m.Last.ID()
}

// VideoSound is the id of the source whose sound a stored request was made to, 0 = none.
func VideoSound(stored []byte) int64 {
	var m struct {
		Audio Ref `json:"audio"`
	}
	_ = json.Unmarshal(stored, &m)
	return m.Audio.ID()
}

// VideoFrames are the frames that were used of those sources that are videos.
func VideoFrames(stored []byte) map[int64]int {
	var m struct {
		First Ref   `json:"first_frame_image"`
		Last  Ref   `json:"last_frame_image"`
		Refs  []Ref `json:"ref_images"`
	}
	_ = json.Unmarshal(stored, &m)
	frames := map[int64]int{}
	for _, r := range append(m.Refs, m.First, m.Last) {
		if r.Frame > 0 {
			frames[r.Source] = r.Frame
		}
	}
	return frames
}

// VideoPipeline is the pipeline of a stored request, "" = one_stage.
func VideoPipeline(stored []byte) string {
	var m struct {
		Pipeline string `json:"pipeline"`
	}
	_ = json.Unmarshal(stored, &m)
	return m.Pipeline
}

// VideoRefSize is the size of the pictures in a stored request, "" = match.
func VideoRefSize(stored []byte) string {
	var m struct {
		Size string `json:"ref_image_size"`
	}
	_ = json.Unmarshal(stored, &m)
	return m.Size
}

// VideoRefs are the ids of the pictures, the whole videos and the sounds that a stored request followed, in the order of their numbers.
func VideoRefs(stored []byte) (pictures, videos, audios []int64) {
	var m struct {
		Refs   []Ref `json:"ref_images"`
		Videos []Ref `json:"ref_videos"`
		Audios []Ref `json:"ref_audios"`
	}
	_ = json.Unmarshal(stored, &m)
	for _, r := range m.Refs {
		pictures = append(pictures, r.ID())
	}
	for _, r := range m.Videos {
		videos = append(videos, r.ID())
	}
	for _, r := range m.Audios {
		audios = append(audios, r.ID())
	}
	return pictures, videos, audios
}

// Video is what came: raw pictures, given away one by one, and raw sound.
type Video struct {
	Width, Height, Frames, FPS int
	// Sound is 16 bits, little-endian, the channels in turn; empty = none.
	Sound          []byte
	Rate, Channels int
}

// maxSound is far more than any video has.
const maxSound = 256 << 20

// GenerateVideo streams one video. frame gets each picture as it arrives, width*height*3
// bytes of RGB that are its own to keep: all together can be most of a gigabyte.
// onProgress may be nil.
func (c *Client) GenerateVideo(ctx context.Context, req VideoRequest, onProgress func(Progress), frame func(v *Video, n int, rgb []byte) error) (*Video, error) {
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.Endpoint, "/")+"/v1/video/generations", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(hr)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errorFrom(res)
	}

	r := bufio.NewReaderSize(res.Body, 64<<10)
	for {
		if p, err := r.Peek(5); err == io.EOF {
			return nil, errors.New("stream ended without a result")
		} else if err != nil {
			return nil, err
		} else if string(p) != "data:" {
			if err := skipLine(r); err != nil && err != io.EOF {
				return nil, err
			}
			continue
		}
		r.Discard(5)
		ev := &videoEvent{r: r, frame: frame}
		if err := ev.read(); err != nil {
			return nil, err
		}
		if err := skipLine(r); err != nil && err != io.EOF {
			return nil, err
		}
		switch ev.Type {
		case "progress":
			if onProgress != nil {
				onProgress(ev.Progress)
			}
		case "error":
			if ev.Code == "out_of_memory" {
				return nil, tooBig("mlx-serve ran out of memory while making it: choose a smaller size or fewer seconds, or close other programs")
			}
			return nil, fmt.Errorf("generation failed: %s", ev.Message)
		case "complete":
			if ev.video == nil {
				return nil, errors.New("complete event without a video")
			}
			return ev.video, nil
		}
	}
}

func skipLine(r *bufio.Reader) error {
	for {
		if _, err := r.ReadSlice('\n'); err != bufio.ErrBufferFull {
			return err
		}
	}
}

// videoEvent reads one event. Its two long strings are decoded on their way.
type videoEvent struct {
	event
	r     *bufio.Reader
	frame func(v *Video, n int, rgb []byte) error
	video *Video

	head struct {
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Frames   int    `json:"frames"`
		FPS      int    `json:"fps"`
		Format   string `json:"format"`
		Rate     int    `json:"audio_sample_rate"`
		Channels int    `json:"audio_channels"`
		Audio    string `json:"audio_format"`
	}
}

func (ev *videoEvent) read() error {
	bad := func(err error) error { return fmt.Errorf("bad SSE event: %w", err) }
	c, err := ev.next()
	if err != nil || c != '{' {
		return bad(cmpErr(err, "no object"))
	}
	small := []byte{'{'} // the event without the long strings
	for {
		c, err := ev.next()
		if err != nil {
			return bad(err)
		}
		if c == '}' {
			break
		}
		if c == ',' {
			continue
		}
		ev.r.UnreadByte()
		key, err := ev.value()
		if err != nil {
			return bad(err)
		}
		if c, err := ev.next(); err != nil || c != ':' {
			return bad(cmpErr(err, "no colon"))
		}
		if k := string(key); k == `"data"` || k == `"audio_data"` {
			if c, err := ev.next(); err != nil || c != '"' {
				return bad(cmpErr(err, k+" is not a string"))
			}
			// What is before them says what they are.
			if err := json.Unmarshal(append(small[:len(small):len(small)], '}'), &ev.head); err != nil {
				return bad(err)
			}
			in := &quoted{r: ev.r}
			if k == `"data"` {
				err = ev.pictures(base64.NewDecoder(base64.StdEncoding, in))
			} else {
				err = ev.sound(base64.NewDecoder(base64.StdEncoding, in))
			}
			if err != nil {
				return err
			}
			if !in.done {
				return bad(errors.New(k + " does not end"))
			}
			continue
		}
		v, err := ev.value()
		if err != nil {
			return bad(err)
		}
		if len(small) > 1 {
			small = append(small, ',')
		}
		small = append(append(append(small, key...), ':'), v...)
	}
	small = append(small, '}')
	if err := json.Unmarshal(small, &ev.event); err != nil {
		return bad(err)
	}
	return nil
}

func (ev *videoEvent) pictures(in io.Reader) error {
	h := ev.head
	if h.Format != "rgb8" || h.Width < 1 || h.Height < 1 || h.Frames < 1 || h.FPS < 1 || h.Width > 8192 || h.Height > 8192 || h.FPS > 240 {
		return fmt.Errorf("a video that Sloppator does not know: %d frames of %dx%d, %d in a second, %q", h.Frames, h.Width, h.Height, h.FPS, h.Format)
	}
	ev.video = &Video{Width: h.Width, Height: h.Height, Frames: h.Frames, FPS: h.FPS}
	for n := range h.Frames {
		rgb := make([]byte, h.Width*h.Height*3)
		if _, err := io.ReadFull(in, rgb); err != nil {
			return fmt.Errorf("the video ends at frame %d of %d: %w", n, h.Frames, err)
		}
		if err := ev.frame(ev.video, n, rgb); err != nil {
			return err
		}
	}
	return atEnd(in)
}

func (ev *videoEvent) sound(in io.Reader) error {
	h := ev.head
	if ev.video == nil || h.Audio != "pcm_s16le" || h.Rate < 1 || h.Channels < 1 {
		return fmt.Errorf("a sound that Sloppator does not know: %d channels, %d Hz, %q", h.Channels, h.Rate, h.Audio)
	}
	b, err := io.ReadAll(io.LimitReader(in, maxSound))
	if err != nil {
		return fmt.Errorf("the sound of the video: %w", err)
	}
	if len(b)%(2*h.Channels) != 0 {
		return errors.New("the sound of the video ends in the middle of a sample")
	}
	ev.video.Sound, ev.video.Rate, ev.video.Channels = b, h.Rate, h.Channels
	return atEnd(in)
}

func atEnd(in io.Reader) error {
	if n, err := in.Read(make([]byte, 1)); n != 0 {
		return errors.New("the video has more data than it says")
	} else if err != io.EOF {
		return err
	}
	return nil
}

func cmpErr(err error, or string) error {
	if err != nil {
		return err
	}
	return errors.New(or)
}

// next is the next byte that is not a space. A line ends an event.
func (ev *videoEvent) next() (byte, error) {
	for {
		c, err := ev.r.ReadByte()
		if err != nil {
			return 0, err
		}
		switch c {
		case ' ', '\t', '\r':
		case '\n':
			ev.r.UnreadByte()
			return 0, errors.New("the line ends early")
		default:
			return c, nil
		}
	}
}

// value is the raw JSON of a value: a string, a number, a word, or anything nested.
func (ev *videoEvent) value() ([]byte, error) {
	c, err := ev.next()
	if err != nil {
		return nil, err
	}
	ev.r.UnreadByte()
	depth, text := 0, false
	single := c != '"' && c != '{' && c != '['
	var b []byte
	for {
		if len(b) > 64<<20 {
			return nil, errors.New("a value is too long")
		}
		c, err := ev.r.ReadByte()
		if err != nil {
			return nil, err
		}
		if c == '\n' || single && (c == ',' || c == '}' || c == ' ') {
			ev.r.UnreadByte()
			return b, nil
		}
		b = append(b, c)
		switch {
		case text && c == '\\':
			if c, err = ev.r.ReadByte(); err != nil {
				return nil, err
			}
			b = append(b, c)
		case c == '"':
			text = !text
		case text:
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
		if !single && depth == 0 && !text {
			return b, nil
		}
	}
}

// quoted reads up to the closing quote, which it takes too. Base64 has nothing escaped
// but perhaps its slashes.
type quoted struct {
	r    *bufio.Reader
	done bool
}

func (q *quoted) Read(p []byte) (int, error) {
	if q.done {
		return 0, io.EOF
	}
	if q.r.Buffered() == 0 {
		if _, err := q.r.Peek(1); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
	}
	b, _ := q.r.Peek(min(q.r.Buffered(), len(p)))
	n, taken := 0, len(b)
	if i := bytes.IndexByte(b, '"'); i >= 0 {
		b, taken, q.done = b[:i], i+1, true
	}
	for _, c := range b {
		if c != '\\' {
			p[n] = c
			n++
		}
	}
	q.r.Discard(taken)
	if n == 0 && q.done {
		return 0, io.EOF
	}
	return n, nil
}
