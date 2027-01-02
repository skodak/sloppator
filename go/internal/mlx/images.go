// Package mlx is a client for mlx-serve: images, chat, and what it says of its models.
package mlx

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ModeEdit changes Image as the prompt says, instead of drawing the prompt.
const ModeEdit = "edit"

// ErrNoEdit is returned for an edit by a model that only draws.
var ErrNoEdit = errors.New("this image model cannot edit images. Qwen-Image 2.1 and FLUX.2 klein can")

// ImageRequest is the JSON body of POST /v1/images/generations.
type ImageRequest struct {
	Model          string    `json:"model"`
	Prompt         string    `json:"prompt"`
	Mode           string    `json:"mode,omitempty"` // "" or ModeEdit
	Size           string    `json:"size,omitempty"`
	Seed           int64     `json:"seed"`
	Steps          int       `json:"steps,omitempty"`
	GuidanceScale  *float64  `json:"guidance_scale,omitempty"`
	NegativePrompt string    `json:"negative_prompt,omitempty"`
	LoRAPaths      []string  `json:"lora_paths,omitempty"`
	LoRAScales     []float64 `json:"lora_scales,omitempty"`
	// The conditioning rebalance of Krea and FLUX.2: how strongly the text steers, in all and by
	// layer of the text encoder. nil = 1.
	CondGain    *float64  `json:"cond_gain,omitempty"`
	CondWeights []float64 `json:"cond_weights,omitempty"`
	// Image-to-image ("variation"): the source PNG as plain base64, and how
	// far to move away from it (0.1–1). An edit has no strength.
	Image    string   `json:"image,omitempty"`
	Refs     []string `json:"ref_images,omitempty"` // more of them for an edit: <Picture 2> and so on
	Strength *float64 `json:"strength,omitempty"`
	// Transport only, never stored.
	Stream         bool `json:"stream,omitempty"`
	Preview        bool `json:"preview,omitempty"`
	PreviewMaxSide int  `json:"preview_max_side,omitempty"`
}

// Ref names a picture in a stored request: a source, or a drip. Before there were sources, those had ids of drips.
type Ref struct {
	Source int64 `json:"source_id,omitempty"`
	Drip   int64 `json:"drip_id,omitempty"`
	Frame  int   `json:"frame,omitempty"` // of a source that is a video, from 1. Last: store.SetFrame looks for it
}

func (r Ref) ID() int64 { return cmp.Or(r.Source, r.Drip) }

// StoredJSON is the request as recorded with an image: exactly the body
// sent, minus the transport-only fields, and with the images it is made from
// replaced by references to them (Ref), instead of
// megabytes of base64. refs are those of Refs.
func (r ImageRequest) StoredJSON(image Ref, refs []Ref) ([]byte, error) {
	r.Stream, r.Preview, r.PreviewMaxSide = false, false, 0
	hasImage := r.Image != ""
	r.Image, r.Refs = "", nil
	b, err := json.Marshal(r)
	if err != nil || !hasImage {
		return b, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["image"] = image
	if len(refs) > 0 {
		m["ref_images"] = refs
	}
	return json.Marshal(m)
}

// ParseStored reads a stored request back. image is what an
// image-to-image request was made from (0 for none), refs the others of an edit; the caller supplies their
// PNGs as Image and Refs before sending.
func ParseStored(stored []byte) (req ImageRequest, image Ref, refs []Ref, err error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(stored, &m); err != nil {
		return req, image, nil, err
	}
	if raw, ok := m["image"]; ok {
		if err := json.Unmarshal(raw, &image); err != nil || image.ID() == 0 {
			return req, image, nil, fmt.Errorf("stored request has an image that is not a reference: %.40s", raw)
		}
		delete(m, "image")
	}
	if raw, ok := m["ref_images"]; ok {
		if err := json.Unmarshal(raw, &refs); err != nil {
			return req, image, nil, fmt.Errorf("stored request has images that are not references: %.40s", raw)
		}
		delete(m, "ref_images")
	}
	b, _ := json.Marshal(m)
	err = json.Unmarshal(b, &req)
	return req, image, refs, err
}

// Progress is one SSE progress event. Preview is a JPEG of the current
// latents (base64), sent when the request asked for previews.
type Progress struct {
	Stage   string `json:"stage"`
	Step    int    `json:"step"`
	Total   int    `json:"total"`
	Preview string `json:"preview"`
	Mime    string `json:"mime"`
}

type event struct {
	Type    string `json:"type"`
	Code    string `json:"code"` // of an error
	Message string `json:"message"`
	Progress
	Data json.RawMessage `json:"data"` // of images a list, of sounds a string
}

// Client talks to one mlx-serve (or mpd-llm proxy) endpoint.
type Client struct {
	Endpoint string
	APIKey   string
	HTTP     *http.Client
}

// GenerateImage streams one generation and returns the PNG bytes.
// onProgress may be nil.
func (c *Client) GenerateImage(ctx context.Context, req ImageRequest, onProgress func(Progress)) ([]byte, error) {
	req.Stream = true
	data, err := c.stream(ctx, "/v1/images/generations", req, "choose a smaller size", onProgress)
	if err != nil {
		return nil, err
	}
	var list []struct {
		B64JSON string `json:"b64_json"`
	}
	if err := json.Unmarshal(data, &list); err != nil || len(list) == 0 || list[0].B64JSON == "" {
		return nil, fmt.Errorf("complete event without image data")
	}
	return base64.StdEncoding.DecodeString(list[0].B64JSON)
}

// stream sends one request and returns what is in the data of its complete event. less is what to do about too little memory.
func (c *Client) stream(ctx context.Context, path string, req any, less string, onProgress func(Progress)) (json.RawMessage, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.Endpoint, "/")+path, bytes.NewReader(body))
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

	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 256<<20) // the complete event carries the whole result in base64
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev event
		if err := json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &ev); err != nil {
			return nil, fmt.Errorf("bad SSE event: %w", err)
		}
		switch ev.Type {
		case "progress":
			if onProgress != nil {
				onProgress(ev.Progress)
			}
		case "error":
			if ev.Code == "out_of_memory" {
				return nil, tooBig("mlx-serve ran out of memory while making it: " + less + ", or close other programs")
			}
			return nil, fmt.Errorf("generation failed: %s", ev.Message)
		case "complete":
			return ev.Data, nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("stream ended without a result")
}
