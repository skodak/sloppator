package store

import (
	"database/sql"
	"errors"
)

// ExampleText is what a new user's first Generate draws. A sloppator is a possum, the
// brushtail one, a pest in New Zealand. It is described because the image models do not
// know the word, and take a possum for the American one with a bald tail.
const ExampleText = `A sloppator swimming in slop: a chubby, scruffy brushtail possum with thick, wet grey-brown fur, a pale cream throat and chest, tall rounded ears, a pink nose, big happy dark eyes and a thick, bushy black tail sticking up out of the water behind it.

It paddles toward the camera through a swamp of thick, bright green, slimy water, only its head, front paws and tail above the surface. Green slime drips from its whiskers and a piece of duckweed sits on its head. Bubbles and slow ripples around it.

Low camera at water level, close up, soft morning light, misty trees blurred in the background. Funny, detailed, photorealistic.`

// AddExample gives a new stash its first folder with one prompt to generate: enough for a
// first click, and deleted without a thought.
func (s *Store) AddExample() error {
	f, err := s.CreateFolder(0, "Experiments")
	if err != nil {
		return err
	}
	p, err := s.CreateEmptyPrompt(f.ID)
	if err != nil {
		return err
	}
	if _, err := s.AddRevision(p.Part, ExampleText, "edit", ""); err != nil {
		return err
	}
	return s.UpdatePrompt(p.ID, "Sloppator bathing")
}

// StartPrompt is the prompt to open in a stash without images: the first one
// of the oldest folder that has any.
func (s *Store) StartPrompt() (p Prompt, ok bool, err error) {
	var id int64
	err = s.DB.QueryRow(`SELECT id FROM prompts WHERE NOT EXISTS (SELECT 1 FROM drips)
		AND NOT EXISTS (SELECT 1 FROM sources WHERE prompt_id = prompts.id)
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

// PromptCount counts all prompts.
func (s *Store) PromptCount() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM prompts`).Scan(&n)
	return n, err
}
