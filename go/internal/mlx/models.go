package mlx

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Kinds of models.
const (
	KindImage = "image"
	KindChat  = "chat"
	KindOther = "other" // speech, video
)

// Model is one model mlx-serve has on its disk.
type Model struct {
	ID    string
	Kind  string   // "" when the server does not say
	Bytes int64    // on disk
	Types []string // what it can do, in the words of the server
	// Loaded: in memory now. mlx-serve may know only then that a model sees images.
	Loaded bool
}

// Sees tells whether a chat model is known to describe images.
func (m Model) Sees() bool { return slices.Contains(m.Types, "vision") }

// Blind tells whether it is known not to.
func (m Model) Blind() bool { return m.Kind == KindChat && m.Loaded && !m.Sees() }

// Info is what mlx-serve says about itself.
type Info struct {
	Models    []Model
	MemoryMiB int // of the machine; 0 = not said
}

// Of lists the models of a kind, and those of no known kind: the smallest
// first, those of unknown size last.
func (i Info) Of(kind string) []Model {
	var out []Model
	for _, m := range i.Models {
		if m.Kind == kind || m.Kind == "" {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b Model) int {
		if (a.Bytes <= 0) != (b.Bytes <= 0) {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return cmp.Or(cmp.Compare(a.Bytes, b.Bytes), strings.Compare(a.ID, b.ID))
	})
	return out
}

// Has reports whether the server has the model.
func (i Info) Has(id string) bool {
	return slices.ContainsFunc(i.Models, func(m Model) bool { return m.ID == id })
}

// Info asks which models there are.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Endpoint, "/")+"/v1/models", nil)
	if err != nil {
		return info, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return info, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return info, errorFrom(res)
	}
	var list struct {
		Data []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
			Loaded       bool     `json:"loaded"`
			Bytes        int64    `json:"bytes_on_disk"`
		} `json:"data"`
		Machine struct {
			TotalMiB int `json:"total_mib"`
		} `json:"machine"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&list); err != nil {
		return info, fmt.Errorf("the answer is not a list of models: %w", err)
	}
	info.MemoryMiB = list.Machine.TotalMiB
	for _, m := range list.Data {
		if m.ID == "" {
			continue
		}
		kind := ""
		switch {
		case slices.Contains(m.Capabilities, "image"):
			kind = KindImage
		case slices.Contains(m.Capabilities, "chat"):
			kind = KindChat
		case len(m.Capabilities) > 0:
			kind = KindOther
		}
		info.Models = append(info.Models, Model{ID: m.ID, Kind: kind, Bytes: m.Bytes, Types: m.Capabilities, Loaded: m.Loaded})
	}
	return info, nil
}
