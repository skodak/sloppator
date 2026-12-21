# Sloppator

<img src="logo.png" alt="Sloppator logo: the slopglass, an hourglass of slime" width="96" align="right">

A vibe-coded tool for creating slop for personal consumption. I started it knowing
nothing about local AI, but hating Python enough to refuse to install it on my Mac.
When I found mlx-serve, which keeps repeating "no Python", it was love at
first sight.

It was meant to be a quick AI usage experiment, just until the end of the month.
Luckily, I did not say which month.

In practice: a web UI image generator for mlx-serve, written in Go, contains 0%
Python code.

## Install

You need an Apple Silicon Mac running
[mlx-serve](https://github.com/ddalcu/mlx-serve#install). Its app will do, or its
command line tool:

    mlx-serve pull ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit    # makes the images
    mlx-serve pull prism-ml/Ternary-Bonsai-2-27B-mlx-2bit        # optional: "Ask AI"
    mlx-serve serve

Both together run fine on an old M2 MacBook Air with 24 GB.

Sloppator finds the models you have already installed in mlx-serve. Just do not forget
to restart mlx-serve if a new one does not appear: it looks for models only when it
starts. Other models, and LoRAs, are added in Settings.

Then get Sloppator, on that Mac or on any Mac or Linux machine that can reach
it; the same Mac if you restricted mlx-serve to `--host 127.0.0.1`. In a terminal:

    curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-darwin-arm64
    chmod +x sloppator
    ./sloppator --web

Open <http://localhost:8090>. If mlx-serve runs on another machine, Settings opens and
asks for its address.

For Linux take `sloppator-linux-amd64` or `sloppator-linux-arm64`. The Mac
program is not signed by Apple. That does not matter with `curl`, but macOS
blocks it when it was downloaded with a browser or came by AirDrop. If you trust
it, allow it once with `xattr -d com.apple.quarantine FILE`. Or click: run it, press
"Allow Anyway" in System Settings, Privacy & Security, run it again and confirm.

### Build it yourself, or hack Sloppator

Install Go from [go.dev](https://go.dev/dl/), and:

    git clone https://github.com/skodak/sloppator.git
    cd sloppator
    make install
    ~/.local/bin/sloppator --web

`sloppator --web` is enough if `~/.local/bin` is in your `PATH`.

### Password

On your own machine you do not need one, unless somebody else uses it too or you are
as paranoid as the author: `sloppator --password`. It asks, and just Enter removes
the password again.

There is CSRF protection either way. For pictures of raccoons.

To open Sloppator from other machines, or to run it in a container, let it listen on
all networks. That needs a password, so it asks for one if there is none yet:

    sloppator --web --listen=0.0.0.0

Options are saved in the stash: next time `sloppator --web` is enough, and
`--listen=127.0.0.1` goes back. By an IP address it can be opened at once; to use a
name, add it: `--hosts=mymac.local`. Where nobody can be asked, give the password
too: `--password=PASSWORD`.

There is no HTTPS, so do that only in a network you trust.

## Collections

Got a hero, a villain and 400 pictures of both? "+ Add collection" makes a list of
images from any prompts. Drag them into order, star the front page, press Read,
and Space turns the pages. Or press Scroll, for one long strip.

Afraid you will delete the one good picture with its prompt? "+ Add archive" keeps copies
of its own: drop your photos there, or copy images in. It forgets nothing you did not tell
it to.

## Editing

One good picture in twenty, and it has three hands? Click ✎ beside it,
then "Remove the extra hand on the left. Keep everything else." Sometimes it takes the
right hand. "+ Edit image" does the same with your own pictures.

**Upload images of real people only with their permission!!!** Raccoons do not mind.

## Stashes

Everything sloppator makes lives in one folder, your stash: prompts, images,
settings and web password. The default one is `~/.sloppator`. Want another one for
the things you don't show people?

    sloppator --stash=~/private --web

To move a stash, move the folder. To open two at once, give the second its own
port: `--listen=127.0.0.1:8091`. A stash is
separate, not encrypted: whoever can read the folder can see the images.

Something looks broken? `sloppator --doctor` looks for missing files and broken
links in the stash. It only looks, and may do so while the web UI runs.

Backup, also while it runs:

    sloppator --backup=private.tgz --stash=~/private
    tar xzf private.tgz                         # gives a folder "private", a stash again

Keep the file as private as the stash: the images, the password hash and any API key
are in it.

Optionally, open the stash in an incognito window.

## License

MIT, see [LICENSE](LICENSE). The libraries in it: [NOTICE](NOTICE).

## Thanks

To David Dalcu for [mlx-serve](https://github.com/ddalcu/mlx-serve), which does
all the actual work here, for the ideas, and above all for the motivation: the
prompt box in its app is so bad that you cannot even search in it. One Cmd+F
would have made me abandon this project while waiting for the first prototype created
by an AI agent.

## Note from the author

I hope I will not go down in history as "The Sloppator". So please do not tell
anybody about Sloppator, and make sure nobody can see you when using it. And most
of all: no stars on GitHub! You would not want to ruin my professional career, right?

Sloppator does not use social media; if you see it there, it is fake.

What you make in your stash is your business. Just don't share your slop.
