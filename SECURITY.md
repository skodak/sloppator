# Security

Found a hole in Sloppator? Please report it privately, not as a public issue:
[Report a vulnerability](https://github.com/skodak/sloppator/security/advisories/new)
(the Security tab of this repository, a GitHub account is needed).

Tell what an attacker can do, how to repeat it, and the version (`sloppator --version`).

Only the latest release gets fixes. One person works on this in spare time, so there is
no promised time for an answer and no bounty.

## What counts

Sloppator is for one user, on their own computer or network. Interesting is everything that
lets somebody else in or out:

- getting past the password, or using Sloppator without one from another computer
- another website making the browser of the user do something in Sloppator
- text, images or answers of a model that run as a script in the page
- reading or writing files outside the stash
- prompts, images or the API key going anywhere but to the user's own mlx-serve
- something about how an image was made left in its file

Not a hole in Sloppator:

- who has the password can do everything: there is only one user
- who can read the files of the stash can read what is in it: it is not encrypted
- plain http on the network: use a proxy with https where that matters
- faults of mlx-serve or of the models: please report those to them
