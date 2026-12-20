# Sloppator

A vibe-coded tool for creating slop for personal consumption, created by a
nerd who knew nothing about AI, but knew he hated Python.

In practice: a web UI image generator for mlx-serve, written in Go.

## Install

You need an Apple Silicon Mac running
[mlx-serve](https://github.com/ddalcu/mlx-serve#install). Its app will do, or its
command line tool:

    mlx-serve pull ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-8bit    # makes the images
    mlx-serve pull ddalcu/Qwen4-35B-A3B-MLX-Serve-8bit           # optional: "Ask AI"
    mlx-serve serve

Both models are big. On a Mac with 24 GB take these instead:

    mlx-serve pull Runpod/FLUX.2-klein-4B-mflux-4bit
    mlx-serve pull prism-ml/Ternary-Bonsai-2-27B-mlx-2bit

Sloppator finds the models by itself. Others, and LoRAs, are added in Settings.

Then build Sloppator, on that Mac or on any Mac or Linux machine that can reach
it. Install Go from [go.dev](https://go.dev/dl/), and:

    git clone https://github.com/skodak/sloppator.git
    cd sloppator
    make install
    ~/.local/bin/sloppator --web

Open <http://localhost:8090>. `sloppator --web` is enough if `~/.local/bin` is in
your `PATH`. If mlx-serve runs on another machine, Settings opens and asks for its
address.

### Password

On your own machine you do not need one. If somebody else uses it too, start once
with `sloppator --web=PASSWORD`; it is remembered. To get rid of it, delete the
file `~/.sloppator/password`.

To open Sloppator from other machines, or to run it in a container, a password is
required:

    sloppator --web=PASSWORD --host=0.0.0.0:8090

There is no HTTPS, so do that only in a network you trust. In a container, keep
the stash on a volume and point `--endpoint` at the Mac: `127.0.0.1` is the
container itself there.

### Ready-made program

No Go needed. In a terminal on the Mac:

    curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-darwin-arm64
    chmod +x sloppator
    ./sloppator --web

For Linux take `sloppator-linux-amd64` or `sloppator-linux-arm64`. The Mac
program is not signed by Apple. That does not matter with `curl`, but macOS
blocks it when downloaded with a browser; if you trust it, allow it once with
`xattr -d com.apple.quarantine FILE`.

## Collections

Got a hero, a villain and 400 pictures of both? "+ Add collection" makes a list of
images from any prompts. Drag them into order, star the front page, press Read,
and Space turns the pages. Or press Scroll, for one long strip.

## Editing

One good picture in twenty, and it has three hands? Click ✎ under it,
then "Remove the extra hand on the left. Keep everything else." Sometimes it takes the
right hand. "+ Edit image" does the same with your own pictures. Needs a model that can
edit: Qwen-Image 2.1 or FLUX.2 klein.

## Stashes

Everything sloppator makes lives in one folder, your stash: prompts, images,
settings and web password. The default one is `~/.sloppator`. Want another one for
the things you don't show people?

    sloppator --stash=~/private --web=secret    # first time: sets its password
    sloppator --stash=~/private --web

To move a stash, move the folder. To open two at once, give the second its own
port: `--host=127.0.0.1:8091`, or in its `config.json`
`"web": {"listen": "127.0.0.1:8091"}`. A stash is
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
would have made me abandon this project after 2 hours.

## Note from the author

I hope I will not go down in history as The Sloppator, so please do not tell
anybody you use it. And most of all: no stars on GitHub! You would not want to
ruin my professional career, right?

What you make in your stash is your business. Just don't share your slop.
