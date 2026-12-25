package mlx

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// Kinds of models.
const (
	KindImage  = "image"
	KindChat   = "chat"
	KindVideo  = "video"
	KindSound  = "sound" // sound effects
	KindMusic  = "music"
	KindSpeech = "speech"
	KindOther  = "other"
)

// Model is one model mlx-serve has on its disk.
type Model struct {
	ID    string
	Alias string   // the short name its user gave it, "" = none
	Kind  string   // "" when the server does not say
	Bytes int64    // on disk
	Types []string // what it can do, in the words of the server
	// Loaded: in memory now. mlx-serve may know only then that a model sees images.
	Loaded bool
	// OwnedBy is the OpenAI field owned_by: mlx-serve puts its own name there, other
	// servers an organisation or anything else.
	OwnedBy string
	Context int // how many tokens a chat can have, 0 = not said
}

// Sees tells whether a chat model is known to describe images.
func (m Model) Sees() bool { return slices.Contains(m.Types, "vision") }

// Blind tells whether it is known not to.
func (m Model) Blind() bool { return m.Kind == KindChat && m.Loaded && !m.Sees() }

// Info is what mlx-serve says about itself.
type Info struct {
	Models    []Model
	MemoryMiB int // of the machine; 0 = not said
	// LoRAs the server names (GET /v1/loras); Named false: it does not list them.
	LoRAs []LoRA
	Named bool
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

func (i Info) Find(id string) (Model, bool) {
	for _, m := range i.Models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Places of a server, as its address tells.
const (
	ThisComputer = "this computer"
	LocalNetwork = "local network"
	Internet     = "internet"
)

// Place guesses from an address where the server runs: loopback is this computer,
// private addresses and names without a dot or in .local are the local network, the
// rest the internet.
func Place(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return Internet
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ThisComputer
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		switch {
		case ip.IsLoopback():
			return ThisComputer
		case ip.IsPrivate(), ip.IsLinkLocalUnicast():
			return LocalNetwork
		}
		return Internet
	}
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") || strings.HasSuffix(host, ".home.arpa") {
		return LocalNetwork
	}
	return Internet
}

func (i Info) Has(id string) bool {
	return slices.ContainsFunc(i.Models, func(m Model) bool { return m.ID == id })
}

// send makes a request without a body.
func (c *Client) send(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Endpoint, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return hc.Do(req)
}

// Rescan makes mlx-serve look for models downloaded since it started, which it
// does not do by itself, and tells how many it found. Older versions cannot.
func (c *Client) Rescan(ctx context.Context) (int, error) {
	res, err := c.send(ctx, http.MethodPost, "/v1/models/rescan")
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, errorFrom(res)
	}
	var found struct{ Added int }
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&found)
	return found.Added, err
}

// RawModels is the answer to GET /v1/models as it came (8 MiB at most), with its
// status, for a look at what the server says.
func (c *Client) RawModels(ctx context.Context) (status int, body []byte, err error) {
	res, err := c.send(ctx, http.MethodGet, "/v1/models")
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, err = io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return res.StatusCode, body, err
}

// Info asks which models there are.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	res, err := c.send(ctx, http.MethodGet, "/v1/models")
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
			Alias        any      `json:"alias"`
			Capabilities []string `json:"capabilities"`
			Modality     string   `json:"modality"`
			Loaded       bool     `json:"loaded"`
			OwnedBy      string   `json:"owned_by"`
			Bytes        int64    `json:"bytes_on_disk"`
			Context      int      `json:"context_length"`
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
		case slices.Contains(m.Capabilities, "video"):
			kind = KindVideo
		case slices.Contains(m.Capabilities, "sound"):
			kind = KindSound
		case slices.Contains(m.Capabilities, "music"):
			kind = KindMusic
		case slices.Contains(m.Capabilities, "chat"):
			kind = KindChat
		case m.Modality == "speech" || slices.Contains(m.Capabilities, "audio"):
			kind = KindSpeech
		case len(m.Capabilities) > 0:
			kind = KindOther
		}
		alias, _ := m.Alias.(string) // whatever other servers mean by it, the list must not fail
		info.Models = append(info.Models, Model{ID: m.ID, Alias: alias, Kind: kind, Bytes: m.Bytes, Types: m.Capabilities, Loaded: m.Loaded, OwnedBy: m.OwnedBy, Context: m.Context})
	}
	return info, nil
}
