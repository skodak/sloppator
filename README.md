# Sloppator

A vibe-coded tool for creating slop for personal consumption, created by a
nerd who knew nothing about AI, but hated Python enough to refuse to install it on
his Mac. Then he found mlx-serve, which keeps repeating "no Python". Love at first
sight.

In practice: a web UI image generator for mlx-serve, written in Go. No Python here
either, so that nobody else has to install it on their Mac.

## Install

You need an Apple Silicon Mac running
[mlx-serve](https://github.com/ddalcu/mlx-serve#install). Its app will do, or its
command line tool:

    mlx-serve pull ddalcu/Qwen-Image-2.1-Turbo-MLX-Serve-4bit    # makes the images
    mlx-serve pull prism-ml/Ternary-Bonsai-2-27B-mlx-2bit        # optional: "Ask AI"
    mlx-serve serve

Both together run on a MacBook Air with 24 GB.

Sloppator finds the models by itself. If one you have downloaded does not show,
restart mlx-serve. Other models, and LoRAs, are added in Settings.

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

There is no HTTPS, so do that only in a network you trust. In a container, keep
the stash on a volume, and when Settings ask for mlx-serve, give the address of the
Mac: `127.0.0.1` is the container itself there.

### Ready-made program

No Go needed. In a terminal on the Mac:

    curl -fLo sloppator https://github.com/skodak/sloppator/releases/latest/download/sloppator-darwin-arm64
    chmod +x sloppator
    ./sloppator --web

For Linux take `sloppator-linux-amd64` or `sloppator-linux-arm64`. The Mac
program is not signed by Apple. That does not matter with `curl`, but macOS
blocks it when it was downloaded with a browser or came by AirDrop. If you trust
it, allow it once with `xattr -d com.apple.quarantine FILE`. Or click: run it, press
"Allow Anyway" in System Settings, Privacy & Security, run it again and confirm.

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
right hand. "+ Edit image" does the same with your own pictures. Needs a model that can
edit: Qwen-Image 2.1 or FLUX.2 klein.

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
would have made me abandon this project after 2 hours.

## Note from the author

I hope I will not go down in history as The Sloppator, so please do not tell
anybody you use it. And most of all: no stars on GitHub! You would not want to
ruin my professional career, right?

What you make in your stash is your business. Just don't share your slop.
