package mlx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
)

// SoundRequest is the JSON body of POST /v1/audio/sound-generations, for sound effects, of /v1/audio/music-generations and of /v1/audio/speech.
type SoundRequest struct {
	Kind     string `json:"-"` // which of them: KindSound (also ""), KindMusic or KindSpeech
	Model    string `json:"model"`
	Prompt   string `json:"prompt,omitempty"`
	Lyrics   string `json:"lyrics,omitempty"`         // of music
	Language string `json:"vocal_language,omitempty"` // of the lyrics, such as "cs"
	// Instrumental says that there are none: some models would sing then.
	Instrumental bool `json:"instrumental,omitempty"`
	Seconds      int  `json:"duration_seconds,omitempty"`
	// Of speech: the words, in the place of Prompt; one of the voices the model has, or a sound with the voice to copy, a WAV as plain base64.
	Input    string `json:"input,omitempty"`
	Voice    string `json:"voice,omitempty"`
	RefAudio string `json:"ref_audio,omitempty"`
	// Of a song made as a cover of an old one, a WAV as plain base64, whose length it gets. The strength is how closely it follows that, up to 1.
	Task     string  `json:"task,omitempty"`
	SrcAudio string  `json:"src_audio,omitempty"`
	Strength float64 `json:"cover_strength,omitempty"`
	Seed     int64   `json:"seed"`
	Steps    int     `json:"steps,omitempty"`
	Stream   bool    `json:"stream,omitempty"` // transport only
}

// Cover is the Task of one.
const Cover = "cover"

// StoredJSON is the request as the result keeps it: source is the id of what the voice is copied from, or what it is a cover of.
func (r SoundRequest) StoredJSON(source int64) ([]byte, error) {
	r.Stream = false
	if r.SrcAudio != "" {
		r.SrcAudio = ""
		return json.Marshal(struct {
			SoundRequest
			SrcAudio Ref `json:"src_audio"`
		}{r, Ref{Source: source}})
	}
	if r.RefAudio == "" {
		return json.Marshal(r)
	}
	r.RefAudio = ""
	return json.Marshal(struct {
		SoundRequest
		RefAudio Ref `json:"ref_audio"`
	}{r, Ref{Source: source}})
}

// SoundSource is the source whose voice a stored request copied, or that it is a cover of, 0 = none.
func SoundSource(stored []byte) int64 {
	var m struct {
		RefAudio Ref `json:"ref_audio"`
		SrcAudio Ref `json:"src_audio"`
	}
	_ = json.Unmarshal(stored, &m)
	return max(m.RefAudio.ID(), m.SrcAudio.ID())
}

// SoundVoice and SoundLanguage are what a stored request asked for, "" = nothing.
func SoundVoice(stored []byte) string    { return soundOf(stored).Voice }
func SoundLanguage(stored []byte) string { return soundOf(stored).Language }

// SoundStrength is how closely a cover followed the old song, 0 = it is none.
func SoundStrength(stored []byte) float64 { return soundOf(stored).Strength }

func soundOf(stored []byte) (r SoundRequest) {
	var m struct {
		Seconds  int     `json:"duration_seconds"`
		Voice    string  `json:"voice"`
		Language string  `json:"vocal_language"`
		Strength float64 `json:"cover_strength"`
	}
	_ = json.Unmarshal(stored, &m)
	r.Seconds, r.Voice, r.Language, r.Strength = m.Seconds, m.Voice, m.Language, m.Strength
	return r
}

// SoundSeconds is the length that a stored request asked for, 0 = it is none for a sound.
func SoundSeconds(stored []byte) int { return soundOf(stored).Seconds }

// GenerateSound streams one sound and returns the WAV. onProgress may be nil.
func (c *Client) GenerateSound(ctx context.Context, req SoundRequest, onProgress func(Progress)) ([]byte, error) {
	req.Stream = true
	path := "/v1/audio/sound-generations"
	switch req.Kind {
	case KindMusic:
		path = "/v1/audio/music-generations"
	case KindSpeech:
		path = "/v1/audio/speech"
	}
	data, err := c.stream(ctx, path, req, "choose fewer seconds", onProgress)
	if err != nil {
		return nil, err
	}
	var wav string
	if err := json.Unmarshal(data, &wav); err != nil || wav == "" {
		return nil, errors.New("complete event without a sound")
	}
	return base64.StdEncoding.DecodeString(wav)
}
