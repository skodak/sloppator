# Sloppator

<img src="logo.png" alt="Sloppator logo: the slopglass, an hourglass of slime" width="96" align="right">

A vibe-coded tool for creating slop for personal consumption. I started it knowing
nothing about local AI, but hating Python enough to refuse to install it on my Mac.
When I found mlx-serve, which keeps repeating "no Python", it was love at
first sight.

In practice: a web UI image generator for mlx-serve, written in Go. Contains 0% Python.

## Install

You need an Apple Silicon Mac; an old M2 MacBook Air with 24 GB is enough to start.

### Install mlx-serve on your Mac

1. Install [mlx-serve](https://github.com/ddalcu/mlx-serve#install) and start it
2. Download a small chat model: `prism-ml/Ternary-Bonsai-2-27B-mlx-2bit`
3. Download a small image model: `ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit`

### Install and start Sloppator

    curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-darwin-arm64
    chmod +x sloppator
    ./sloppator --web

Then open <http://localhost:8090> in your browser.

### Build it yourself, or hack Sloppator

Install the latest Go from [go.dev](https://go.dev/dl/), and:

    git clone https://github.com/skodak/sloppator.git
    cd sloppator
    make install
    ~/.local/bin/sloppator --web

It runs on Linux too, even in an Apple container, if it can reach mlx-serve. To reach
Sloppator from outside: `sloppator --web --listen=0.0.0.0` (it asks for a password).

## Features

### Image prompts

Your prompt was better three edits ago? Every change is kept as a revision, and every
image remembers the revision, seed and model it was made from. Generate twenty at once,
keep the good ones. "Ask AI" can make any lame prompt shine with unique details. Flag the
winners and regenerate them overnight with a bigger model. Almost perfect? Pull the slot
machine beside it.

### Search

Lost the raccoon somewhere in 400 revisions? The field above the folders finds words in any
revision, and an image's file name takes you straight to the image.

### Collections

Got a hero, a villain and 400 pictures of both? "+ Add collection" makes a list of
images from any prompts. Drag them into order, star the front page, press Read,
and Space turns the pages. Or press Scroll, for one long strip.

### Archives

Afraid you will delete the one good picture with its prompt? "+ Add archive" keeps copies
of its own: drop your photos there, or copy images in. It forgets only what you tell it to.

### Editing

One good picture in twenty, and it has three hands? Click the brush beside it,
then "Remove the extra hand on the left. Keep everything else." Sometimes it takes the
right hand. "+ Edit image" does the same with your own pictures.

**Upload images of real people only with their permission!!!** Raccoons do not mind.

### Chats

Need a recipe while the raccoons render? "Chats" talks with your chat model about anything,
on your own machine. The answer comes whole when it is done, so you are not forced to
watch it type.

### Stashes

Everything Sloppator makes lives in one folder, your stash. The default one is
`~/.sloppator`. Want another one for the things you do not show people?

    sloppator --stash=~/tax-returns --web

## Found a bug?

Reload the page in the browser first: sometimes the slop gets stuck in the browser DOM.

## License

MIT, see [LICENSE](LICENSE). The libraries in it: [NOTICE](NOTICE).

## Thanks

To David Dalcu for [mlx-serve](https://github.com/ddalcu/mlx-serve), which does
all the actual work behind the scenes, for the ideas, and above all for the motivation: the
prompt box in its app is so bad that you cannot even search in it. One Cmd+F
would have made me abandon this project while waiting for the first prototype created
by an AI agent.

## Note from the author

Please do not tell anybody about Sloppator, and make sure nobody can see you when using it.
And most of all: no stars on GitHub! You would not want to ruin my professional career, right?

The real Sloppator does not use social media. If you see one there, it is slop.

What you make in your stash is your business. Just do not share your slop.
