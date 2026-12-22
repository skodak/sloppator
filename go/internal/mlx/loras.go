package mlx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// LoRA is a LoRA the server names, as GET /v1/loras of mpd-llm tells (a proxy
// in front of mlx-serve, which has no such list). Everything but the name only
// informs.
type LoRA struct {
	ID string
	// Models are the ids of the served models it fits; nil = not known.
	Models   []string
	Scale    *float64    // the strength its author recommends
	Range    *[2]float64 // the strengths it works in
	Triggers []string    // the words its training pictures were labelled with
}

// Fits says whether it fits the model: yes, no, or not known (ok false).
func (l LoRA) Fits(model string) (fits, ok bool) {
	if l.Models == nil {
		return false, false
	}
	return slices.Contains(l.Models, model), true
}

// ErrNoLoRAs: the server does not list LoRAs (mlx-serve itself, older proxies).
var ErrNoLoRAs = errors.New("the server does not list LoRAs")

// LoRAs lists the LoRAs the server names, sorted by name.
func (c *Client) LoRAs(ctx context.Context) ([]LoRA, error) {
	res, err := c.send(ctx, http.MethodGet, "/v1/loras")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, ErrNoLoRAs
	default:
		return nil, errorFrom(res)
	}
	var body struct {
		Data []struct {
			ID       string      `json:"id"`
			Models   *[]string   `json:"models"`
			Scale    *float64    `json:"scale"`
			Range    *[2]float64 `json:"scale_range"`
			Triggers []string    `json:"trigger_words"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("LoRA list: %w", err)
	}
	out := make([]LoRA, 0, len(body.Data))
	for _, d := range body.Data {
		if d.ID == "" {
			continue
		}
		l := LoRA{ID: d.ID, Scale: d.Scale, Range: d.Range, Triggers: d.Triggers}
		if d.Models != nil {
			l.Models = append([]string{}, *d.Models...) // [] = fits none, not "not known"
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b LoRA) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
