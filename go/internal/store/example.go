package store

import (
	"database/sql"
	"errors"
)

// exampleText is what a new user's first Generate draws. The creature is
// described because the image models do not know the word.
const exampleText = `A sloppator swimming in slop: a chubby, scruffy creature, half squirrel and half dog, with wet reddish-brown fur, round ears, big happy eyes and a bushy tail sticking up out of the water behind it.

It paddles toward the camera through a swamp of thick, bright green, slimy water, only its head, front paws and tail above the surface. Green slime drips from its whiskers and a piece of duckweed sits on its head. Bubbles and slow ripples around it.

Low camera at water level, close up, soft morning light, misty trees blurred in the background. Funny, detailed, photorealistic.`

// contradictionText is for the ready-made request "Fix contradictions". It has
// just one, night and noon sun: of several, the chat models fix one or none.
const contradictionText = `A sloppator relaxing on a wooden jetty in a green swamp at midnight: a chubby, scruffy creature, half squirrel and half dog, with reddish-brown fur, round ears, big happy eyes and a bushy tail. It holds a glass of green slime in its front paws, and two frogs sit beside it.

A black sky full of stars and a big full moon. Bright noon sun, blue sky, hard shadows.

Funny, detailed, photorealistic.`

// examples are the prompts of a new stash. The titles say what to try; one
// without text is for the AI to write.
var examples = []struct{ title, text string }{
	{"Sloppator bathing", exampleText},
	{"Sloppator in contradiction: ask AI to fix it", contradictionText},
	{"Ask AI to describe sloppator", ""},
}

// AddExamples gives a new stash its first folder, with prompts to generate
// and to try the AI on.
func (s *Store) AddExamples() error {
	f, err := s.CreateFolder(0, "Experiments")
	if err != nil {
		return err
	}
	for _, e := range examples {
		p, err := s.CreateEmptyPrompt(f.ID)
		if err != nil {
			return err
		}
		if e.text != "" {
			if _, err := s.AddVersion(p.ID, e.text, "edit", ""); err != nil {
				return err
			}
		}
		if err := s.UpdatePrompt(p.ID, e.title, false); err != nil {
			return err
		}
	}
	return nil
}

// StartPrompt is the prompt to open in a stash without images: the first one
// of the oldest folder that has any.
func (s *Store) StartPrompt() (p Prompt, ok bool, err error) {
	var id int64
	err = s.DB.QueryRow(`SELECT id FROM prompts WHERE kind = 'generate' AND NOT EXISTS (SELECT 1 FROM images)
		ORDER BY folder_id, position, id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Prompt{}, false, nil
	}
	if err != nil {
		return Prompt{}, false, err
	}
	p, err = s.Prompt(id)
	return p, err == nil, err
}
