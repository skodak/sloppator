<!-- The help of the settings above Generate (advhelp.go). A topic is "# " and the label of its field; what
     follows is for every model, a "## " and the id of a family (config/family.go) adds what is only for it.
     Shown as Markdown, in the subset of markdown.go. For absolute beginners: each word of the trade is said,
     and what it means. Short: it is read beside the fields. One line for each paragraph: a line break shows. -->

# How it works

A model does not paint from the start. It begins with **noise**: random static, like a TV without a signal. The **seed** is a number that decides which static, so the same seed with everything else the same gives the same result again, and another seed a different one.

Then it works in **steps**: each one takes away a little of the noise, towards what your text describes, until only the picture is left. Videos and sounds are made the same way.

Your text is read first by the **text encoder**, a small language model inside the big one. It turns the words into numbers that the model can follow. Guidance, gain and layer weights change how strongly those numbers steer the steps.

# Steps

How many times the model takes away noise, from the static to the finished picture. Empty is the model's own number. More steps take longer, and after a point give nothing.

## krea

Krea 2 Turbo makes a good picture in 4 steps, the Raw in about 50. With the Turbo, each number of steps gives the same picture with other small details, such as the pattern on clothes, and more are not better: so 6, 7 and 8 are three variations of a good seed.

## qwen-image

Qwen-Image Turbo needs about 8. A seed gives the same picture again only with the same steps, size and guidance.

# Guidance

In every step the model also makes a guess without your text, and guidance says how far to go from that guess towards the one with your text. 1 is off; empty is the model's own. Normal models often want about 4. **Turbo** models, trained to finish in few steps, want none: there it only costs time, as each step is then made twice. With another guidance the same seed gives an unrelated picture.

# Negative prompt

What to keep out of the picture, as a few words: "blurry, text", never with "no". It works through guidance, as the guess the model steers away from, so it acts only with guidance above 1, not in turbo models, and does little even then.

# Global gain

How strongly the whole text steers the picture: it multiplies the numbers of the text encoder. 1 is the model's own, from 0 to 10. Above 1 the text pulls harder, below it the model follows its own habits more.

# Layer weights

The text encoder reads your text in **layers**, one after another, each working on what the one before made of it. The model takes several of these layers, and each number here multiplies one, in that order; 1 leaves it as it is. The first numbers are the early layers, closer to the words themselves, the last ones the late layers, closer to what they mean.

## krea

Krea takes 12 layers, every third of its text encoder.

## flux2

FLUX.2 takes 3 layers.

# Mode

1-stage is the **distilled** model: a smaller one trained to copy the full one in few steps, the fastest. 2-stage makes the video at half the size with the full model, then enlarges and refines it: slower, and often better. A video made to a sound needs 2-stage.

# Source images

How big the model sees the source images it follows. Maximum detail keeps to them more closely, but is several times slower.

# Language of the lyrics

ACE-Step sings everything as English unless it is told the language.

# LoRAs

A **LoRA** is a small add-on to a model, trained on a few pictures for one style, person or thing; it is a file that only fits the model it was made for. Ticked ones are used. The strength says how much: ±0.1 changes a smile, ±0.4 the person, while the composition holds. Their order hardly matters.

Their pictures were labelled with **trigger words** when they were trained, and many do little unless your text has one of them. A click on one below copies it: paste it into the text where it belongs.
