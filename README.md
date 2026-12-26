# Do you like Sloppator? Sell the house, get the Studio!

<img src="logo.png" alt="Sloppator logo: the slopglass, an hourglass of slime" width="96" align="right">

A vibe-coded tool for creating slop for personal consumption. I started it knowing
nothing about local AI, but hating Python enough to refuse to install it on my Mac.
When I found mlx-serve, which keeps repeating "no Python", it was love at
first sight.

There is no website or social media presence. If you found one, it is not the Sloppator.

<img src="screenshot.jpg" alt="Sloppator with 79 pictures of possums on a beach; the one in the middle runs away with a stolen bag of chips">

## Install

You need a Mac with Apple silicon; an old M2 MacBook Air with 24 GB is enough to start.

### mlx-serve first

1. Install [mlx-serve](https://github.com/ddalcu/mlx-serve#install) and start it
2. Download a small chat model: **Bonsai 2 27B**, ~9GB <small>`prism-ml/Ternary-Bonsai-2-27B-mlx-2bit`</small>
3. Download a small image model: **Qwen-Image 2.1 Turbo 4-bit**, ~11GB <small>`ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit`</small>
4. Optional, for moving slop with sound: **LTX 2.5 4-bit**, ~32GB <small>`ddalcu/LTX-2.5-MLX-Serve-4bit`</small> (MiniMax was not tested)
5. Optional, for songs and a radio: **ACE-Step 1.5 XL Turbo 8-bit**, ~6GB <small>`ddalcu/ACE-Step-1.5-XL-Turbo-MLX-Serve-8bit`</small> (other music models can do less)
6. In its Settings, Server: set Host to `0.0.0.0`, so that the sandbox can reach it, and an API key,
   so that your neighbours can't

### Sloppator in the sandbox

Never trust a sloppator from the internet. Keep him in the sandbox, he can't get at the rest of
your Mac from there.

1. In mlx-serve click **+** next to Sessions
2. Select "In the sandbox", "Shell in sandbox", and let it enable the sandbox
3. Say yes when macOS asks about sharing and network access
4. Install and start Sloppator there:

        curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-linux-arm64
        chmod +x sloppator
        ./sloppator --api-key --web

It asks for the API key and for a new password of its own. Then open <http://localhost:8090> in your
browser. The default stash is `~/.mlx-serve/workspace/sloppator-stash` on your Mac.

### Or directly on macOS

Works too, the default stash is `~/.sloppator` there.

    curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-darwin-arm64
    chmod +x sloppator
    ./sloppator --web

To build it yourself, or hack it, install the latest Go from [go.dev](https://go.dev/dl/), and:

    git clone https://github.com/skodak/sloppator.git
    cd sloppator
    make install
    ~/.local/bin/sloppator --web

### Total newbie?

Start Sloppator once and check that it works: press **Generate**, admire your first possum. Then stop
it in the bottom left corner, and run:

    ./sloppator --demo

Now make yourself a flat white. It takes five minutes or so, keep it running. When you come back, there is
a beach full of possums to cut your teeth on. They have a stash of their own, `sloppator-demo` beside yours, so break
anything you like; `./sloppator --web` brings you back home.

Had enough of the beach? `./sloppator --demo-remove` sends the possums away, and only them.

## How to speak Sloppator

It's like English, eh, but with more slime.

**Slop**: everything you'll ever make with Sloppator, no offence.

**Stash**: the whole shebang, in one folder. One is not enough?
`--stash=~/tax-returns`

**Prompt**: what you begged for. Already forgot? Sloppator never forgets.

**Ask AI**: tired of begging? Get some cheats. Half an idea in, a sweet as prompt out.

**LoRA**: a spice for the model. Bit like Marmite: a scrape is choice, the whole jar is
munted.

**Drip**: what you got, an image, a video or a song. Sloppator keeps the recipe, so you can cook another batch.

**Fresh drip**: one you waited ages for, and still haven't had a perv at.

**Slop pit**: where fresh drips land. Keen for a look? Press J (anywhere).

**Flagged drip**: finally, a keeper! Press F. Fine-tune the lot overnight, or just throw a bigger
model at it.

**Slot machine**: nearly a keeper? Yeah, nah. Have another go on the pokies.

**Brush**: three hands? She'll be right. Works on your own photos too, but ask your mates first.

**Collection**: line up your drips and spin a good yarn.

**Mate**: a helpful friend to get you slopping faster. 5 included for free, plus the Support guy.

## Found a bug?

Hit reload first, sometimes the slop gets stuck in the DOM. Then ask the Support guy, he lives under Help.

## License

MIT, see [LICENSE](LICENSE). The libraries in it: [NOTICE](NOTICE). 0% Python, 100% organic.

## Thanks

To David Dalcu for [mlx-serve](https://github.com/ddalcu/mlx-serve), which does
all the actual work behind the scenes, for the ideas, and above all for the motivation: the
prompt box in its app is so bad that you cannot even search in it. A working Cmd+F in prompts
would have made me abandon this project while waiting for Claude to create the first prototype.

Written with AI, with lots of human swearing involved.

## Note from skodak

Please do not tell anybody about Sloppator, and make sure nobody can see you using it.
And most of all: no stars on GitHub! You would not want to ruin my professional career, right?

What you make in your stash is your business. Just do not share your slop.
