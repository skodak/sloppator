package mlx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// ChatMessage is one message of a chat request. Content is a string, or
// []ContentPart for a message with an image.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ContentPart is a text or image_url part of a message.
type ContentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL carries an image, here always a data: URL.
type ImageURL struct {
	URL string `json:"url"`
}

// ChatRequest is a /v1/chat/completions request (OpenAI shape, with
// mlx-serve's enable_thinking).
type ChatRequest struct {
	Model          string        `json:"model"`
	Messages       []ChatMessage `json:"messages"`
	MaxTokens      int           `json:"max_tokens,omitempty"`
	Temperature    *float64      `json:"temperature,omitempty"`
	EnableThinking bool          `json:"enable_thinking"`
	Stream         bool          `json:"stream"`
}

// Chat streams one chat completion and returns its text. onDelta, if not
// nil, gets the text so far after each chunk.
func (c *Client) Chat(ctx context.Context, req ChatRequest, onDelta func(text string)) (string, error) {
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.Endpoint, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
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
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errorFrom(res)
	}
	var text strings.Builder
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "[DONE]" {
			return text.String(), nil
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return "", fmt.Errorf("bad SSE chunk: %w", err)
		}
		if e := chunk.Error; e != nil && (e.Type == "out_of_memory" || strings.Contains(e.Message, "does not fit in GPU memory")) {
			return "", tooBig(e.Message) // the same as below, but the stream had begun
		}
		if chunk.Error != nil {
			return "", fmt.Errorf("chat failed: %s", chunk.Error.Message)
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				if onDelta != nil {
					onDelta(text.String())
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if text.Len() > 0 {
		return text.String(), nil // a server that ends without [DONE]
	}
	return "", fmt.Errorf("stream ended without an answer")
}

// ErrNoRoom: mlx-serve cannot load the model beside what it is busy with.
var ErrNoRoom = errors.New("no memory for the model")

// ErrTooLong: the text does not fit into the context window of the chat model.
var ErrTooLong = errors.New("this is too long for the chat model")

var tooLong = regexp.MustCompile(`exceeds maximum context length: (\d+) tokens requested, (\d+) available`)

// ErrBlind: the chat model cannot see the image it was sent.
var ErrBlind = errors.New("this chat model cannot see images: choose one with image-to-text in Settings")

// noRoom is mlx-serve's own message, recognized as ErrNoRoom.
type noRoom string

func (e noRoom) Error() string      { return string(e) }
func (noRoom) Is(target error) bool { return target == ErrNoRoom }

// ErrTooBig: the model is loaded, but what it was asked to make does not fit: mlx-serve says so before it begins, or
// runs out of memory in the middle. An ErrNoRoom that waiting helps only while something else is running.
var ErrTooBig = errors.New("no memory to make it")

// tooBig tells it.
type tooBig string

func (e tooBig) Error() string      { return string(e) }
func (tooBig) Is(target error) bool { return target == ErrTooBig || target == ErrNoRoom }

// errorFrom turns a non-200 answer into an error with the server's message.
func errorFrom(res *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(msg, &e) == nil && e.Error.Message != "" {
		if e.Error.Type == "out_of_memory" && res.StatusCode == http.StatusBadRequest {
			return tooBig(e.Error.Message)
		}
		if e.Error.Type == "out_of_memory" {
			return noRoom(res.Status + ": " + e.Error.Message)
		}
		if res.StatusCode == http.StatusBadRequest && strings.Contains(e.Error.Message, "without its vision tower") {
			return ErrBlind
		}
		if res.StatusCode == http.StatusBadRequest && strings.Contains(e.Error.Message, `(mode:"edit") requires`) {
			return ErrNoEdit
		}
		if n := tooLong.FindStringSubmatch(e.Error.Message); n != nil && res.StatusCode == http.StatusBadRequest {
			return fmt.Errorf("%w: %s tokens, it takes %s", ErrTooLong, n[1], n[2])
		}
		return fmt.Errorf("%s: %s", res.Status, e.Error.Message)
	}
	return fmt.Errorf("%s: %s", res.Status, strings.TrimSpace(string(msg)))
}
