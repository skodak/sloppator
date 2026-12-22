package mlx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Loading is one model mid-load, as GET /v1/load-progress tells (mlx-serve's
// load_progress.zig). Image models report only "starting"; chat models count the
// bytes of their weights.
type Loading struct {
	ID      string
	Phase   string // starting, reading_weights, ane_programs, warming_up
	Done    int64  // bytes while reading weights, else programs
	Total   int64  // 0 = no count
	ETA     *int   // seconds left at the rate so far; nil before there is one
	Elapsed int    // seconds since the load began
}

// ErrNoLoadProgress: the server has no /v1/load-progress (older mlx-serve, other servers).
var ErrNoLoadProgress = errors.New("the server does not tell load progress")

// LoadProgress lists the models loading now.
func (c *Client) LoadProgress(ctx context.Context) ([]Loading, error) {
	res, err := c.send(ctx, http.MethodGet, "/v1/load-progress")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, ErrNoLoadProgress
	default:
		return nil, errorFrom(res)
	}
	var body struct {
		Loading []struct {
			ID       string `json:"id"`
			Progress struct {
				Phase   string `json:"phase"`
				Done    int64  `json:"done"`
				Total   int64  `json:"total"`
				ETA     *int   `json:"eta_s"`
				Elapsed int    `json:"elapsed_s"`
			} `json:"progress"`
		} `json:"loading"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("load progress: %w", err)
	}
	out := make([]Loading, 0, len(body.Loading))
	for _, l := range body.Loading {
		p := l.Progress
		out = append(out, Loading{ID: l.ID, Phase: p.Phase, Done: p.Done, Total: p.Total, ETA: p.ETA, Elapsed: p.Elapsed})
	}
	return out, nil
}

// Percent is how far a counted phase is, 0 to 100; -1 when there is no count.
func (l Loading) Percent() int {
	if l.Total <= 0 || (l.Phase != "reading_weights" && l.Phase != "ane_programs") {
		return -1
	}
	return int(min(100, l.Done*100/l.Total))
}

// Words say what the load does: "Loading the model, 12.3 of 20.1 GB, about 40 s left".
func (l Loading) Words() string {
	s := "Loading the model"
	switch l.Phase {
	case "reading_weights":
		if l.Total > 0 {
			s += fmt.Sprintf(", %.1f of %.1f GB", float64(l.Done)/1e9, float64(l.Total)/1e9)
		}
	case "ane_programs":
		if l.Total > 0 {
			s += fmt.Sprintf(", %d of %d parts", l.Done, l.Total)
		}
	case "warming_up":
		s = "Warming up the model"
	}
	if l.ETA != nil && *l.ETA > 0 {
		if *l.ETA >= 90 {
			s += fmt.Sprintf(", about %d min left", (*l.ETA+30)/60)
		} else {
			s += fmt.Sprintf(", about %d s left", *l.ETA)
		}
	}
	return s
}
