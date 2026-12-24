package clip

import (
	"errors"
	"io"
	"runtime"
	"sync"
)

// Film takes pictures as they come and encodes them on all cores; only the results stay
// in memory. One goroutine uses it.
type Film struct {
	e      *H264
	frames []*[]byte
	busy   chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	err    error
}

func NewFilm(w, h, fps, qp int) (*Film, error) {
	e, err := NewH264(w, h, fps, qp)
	if err != nil {
		return nil, err
	}
	return &Film{e: e, busy: make(chan struct{}, runtime.GOMAXPROCS(0))}, nil
}

// Add takes the next picture, w*h*3 bytes of RGB, and keeps it. It waits while all cores are busy.
func (f *Film) Add(rgb []byte) {
	n, out := len(f.frames), new([]byte)
	f.frames = append(f.frames, out)
	f.busy <- struct{}{}
	f.wg.Add(1)
	go func() {
		defer func() { <-f.busy; f.wg.Done() }()
		b, err := f.e.Frame(rgb, n)
		*out = b
		if err != nil {
			f.mu.Lock()
			f.err = errors.Join(f.err, err)
			f.mu.Unlock()
		}
	}()
}

// WriteMP4 finishes the pictures and writes the file, with their sound (nil = none).
func (f *Film) WriteMP4(w io.Writer, sound *FLAC) error {
	frames, err := f.done()
	if err != nil {
		return err
	}
	return f.e.MP4(w, frames, sound)
}

// done waits for the frames.
func (f *Film) done() ([][]byte, error) {
	f.wg.Wait()
	if f.err != nil {
		return nil, f.err
	}
	frames := make([][]byte, len(f.frames))
	for i, b := range f.frames {
		frames[i] = *b
	}
	return frames, nil
}
