package gen

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/skodak/sloppator/go/internal/clip"
	"github.com/skodak/sloppator/go/internal/config"
	"github.com/skodak/sloppator/go/internal/mlx"
	"github.com/skodak/sloppator/go/internal/store"
)

// Voice is one that a model has built in.
type Voice struct{ ID, Name string }

// VoiceGroup are those of one language.
type VoiceGroup struct {
	Name   string
	Voices []Voice
}

// kokoro are its voices, as mlx-serve knows them: the first letter is the language, the second f or m.
const kokoro = `af_heart af_bella af_alloy af_aoede af_jessica af_kore af_nicole af_nova af_river af_sarah af_sky
	am_michael am_adam am_echo am_eric am_fenrir am_liam am_onyx am_puck am_santa bf_emma bf_alice bf_isabella bf_lily bm_george bm_daniel bm_fable bm_lewis
	ef_dora em_alex em_santa ff_siwis hf_alpha hf_beta hm_omega hm_psi if_sara im_nicola jf_alpha jf_gongitsune jf_nezumi jf_tebukuro jm_kumo pf_dora pm_alex pm_santa
	zf_xiaobei zf_xiaoni zf_xiaoxiao zf_xiaoyi zm_yunjian zm_yunxi zm_yunxia zm_yunyang`

var kokoroLanguages = map[byte]string{'a': "American English", 'b': "British English", 'e': "Spanish", 'f': "French", 'h': "Hindi", 'i': "Italian",
	'j': "Japanese", 'p': "Portuguese", 'z': "Chinese"}

// Voices are those a model has, the first being the one to begin with; nil = it has none to choose from.
func Voices(p config.Preset) (out []VoiceGroup) {
	switch p.WorksLike() {
	case config.Kokoro:
		for _, id := range strings.Fields(kokoro) {
			lang := kokoroLanguages[id[0]]
			if len(out) == 0 || out[len(out)-1].Name != lang {
				out = append(out, VoiceGroup{Name: lang})
			}
			who := "woman"
			if id[1] == 'm' {
				who = "man"
			}
			g := &out[len(out)-1]
			g.Voices = append(g.Voices, Voice{id, strings.ToUpper(id[3:4]) + id[4:] + ", " + who})
		}
	case config.MingTTS:
		return []VoiceGroup{{"American English", []Voice{{"US_Emma", "Emma, woman"}}}, {"British English", []Voice{{"UK_Charlotte", "Charlotte, woman"}, {"UK_George", "George, man"}}}}
	}
	return out
}

// VoiceName is a voice for people.
func VoiceName(p config.Preset, id string) string {
	for _, g := range Voices(p) {
		for _, v := range g.Voices {
			if v.ID == id {
				return v.Name + ", " + g.Name
			}
		}
	}
	return id
}

// VoiceShort is the name of a voice alone, of whichever model.
func VoiceShort(id string) string {
	for _, f := range []string{config.Kokoro, config.MingTTS} {
		if name, _, ok := strings.Cut(VoiceName(config.Preset{Media: config.Speech, Family: f}, id), ", "); ok {
			return name
		}
	}
	return id
}

func hasVoice(p config.Preset, id string) bool {
	return slices.ContainsFunc(Voices(p), func(g VoiceGroup) bool {
		return slices.ContainsFunc(g.Voices, func(v Voice) bool { return v.ID == id })
	})
}

// What a voice is copied from: Qwen3-TTS wants this rate, and Ming at most so many seconds.
const (
	voiceRate    = 24000
	voiceSeconds = 20
)

// speak makes a request of speech from the one of a sound.
func (j *Job) speak(st *store.Store, p config.Preset, sp Spec) error {
	r := j.Sound
	r.Kind, r.Input, r.Prompt, r.Seconds = mlx.KindSpeech, r.Prompt, "", 0
	if sp.SourceID == 0 {
		if r.Voice = sp.Voice; r.Voice == "" {
			if all := Voices(p); len(all) > 0 {
				r.Voice = all[0].Voices[0].ID
			}
		} else if !hasVoice(p, r.Voice) {
			return fmt.Errorf("this model has no voice %q: choose another one", r.Voice)
		}
		return nil
	}
	if !Limits(p).Copies {
		return errors.New("this model cannot copy a voice: choose Qwen3-TTS or Ming, or one of its own voices")
	}
	pcm, rate, channels, err := readSound(st, sp.SourceID, j.Image.PromptID)
	if err != nil {
		return err
	}
	pcm = pcm[:min(len(pcm), voiceSeconds*rate*2*channels)]
	if len(pcm) < rate*2*channels {
		return errors.New("the sound with the voice needs at least a second")
	}
	r.RefAudio = base64.StdEncoding.EncodeToString(clip.WAV(clip.Mono(pcm, rate, channels, voiceRate), voiceRate, 1))
	j.Image.SourceID.Int64, j.Image.SourceID.Valid = sp.SourceID, true
	return nil
}
