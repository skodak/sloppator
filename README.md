# Sloppator

<img src="logo.png" alt="Sloppator logo: the slopglass, an hourglass of slime" width="96" align="right">

A vibe-coded tool for creating slop for personal consumption. I started it knowing
nothing about local AI, but hating Python enough to refuse to install it on my Mac.
When I found mlx-serve, which keeps repeating "no Python", it was love at
first sight.

## Install

You need a Mac with Apple silicon; an old M2 MacBook Air with 24 GB is enough to start.

### Install mlx-serve on your Mac

1. Install [mlx-serve](https://github.com/ddalcu/mlx-serve#install) and start it
2. Download a small chat model: **Bonsai 2 27B**, ~16GB `prism-ml/Ternary-Bonsai-2-27B-mlx-2bit`
3. Download a small image model: **Qwen-Image 2.1 Turbo 4-bit**, ~11GB `ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit`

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

## How to speak Sloppator

It's like English, eh, but with more slime.

**Slop**: everything you'll ever make with Sloppator, no offence.

**Stash**: the whole shebang, in `~/.sloppator/`. One is not enough?
`--stash=~/tax-returns`

**Prompt**: what you begged for. Already forgot? Sloppator never forgets.

**Ask AI**: tired of begging? Get some cheats. Half an idea in, a sweet as prompt out.

**LoRA**: a spice for the model. Bit like Marmite: a scrape is choice, the whole jar is
munted.

**Drip**: what you got, an image. Sloppator keeps the recipe, so you can cook another batch.

**Fresh drip**: one you waited ages for, and still haven't had a perv at.

**Slop pit**: where fresh drips land. Keen for a look? Press J (anywhere).

**Flagged drip**: finally, a keeper! Press F. Fine-tune the lot overnight, or just throw a bigger
model at it.

**Slot machine**: nearly a keeper? Yeah, nah. Have another go on the pokies.

**Brush**: three hands? She'll be right. Works on your own photos too, but ask your mates first.

**Collection**: line up your drips and spin a good yarn.

**Chat**: yap with AI about anything. Nobody else gives a slop.

## Found a bug?

Hit reload first, sometimes the slop gets stuck in the DOM. Then ask the Support guy, he lives under Help.

## License

MIT, see [LICENSE](LICENSE). The libraries in it: [NOTICE](NOTICE). 0% Python, 100% organic.

## Thanks

To David Dalcu for [mlx-serve](https://github.com/ddalcu/mlx-serve), which does
all the actual work behind the scenes, for the ideas, and above all for the motivation: the
prompt box in its app is so bad that you cannot even search in it. One Cmd+F
would have made me abandon this project while waiting for the first prototype to be created
by an AI agent.

Written with AI, with lots of human swearing involved.

## Note from skodak

Please do not tell anybody about Sloppator, and make sure nobody can see you using it.
And most of all: no stars on GitHub! You would not want to ruin my professional career, right?

The real Sloppator lives only here on GitHub. It has no web site and does not use social
media. If you see one there, it is slop.

What you make in your stash is your business. Just do not share your slop.
