# Gists

A directory cloned from a gist, with `gh gist clone` or `git clone https://gist.github.com/<id>.git`, is shown as the gist: gh-mini tells it by its origin, on `gist.github.com`. Nothing needs to be turned on.

## How a gist looks

- The top bar names the gist as GitHub does, by its owner and its first file. There is no branch, since a gist has one.
- The top page shows the gist's description and how many files and revisions it has, then lists the files, then shows every file one after another, each with a button to it on the gist. The README is one of them. Files over 2 MB in all are left to the list, and HTML files are shown as code, without a preview.
- A file's page links its last commit to that revision on the gist.

Only the top of the clone is shown so: a gist holds no directories, and serving a directory inside the clone shows it as any other directory.

## What comes from GitHub

The owner, when the origin's URL does not name it, the description and whether the gist is secret are known to GitHub only. gh-mini asks [gh](https://cli.github.com/) for them, signed in as you, and keeps the answer for a minute; the page fills them in once it is shown. A secret gist is marked `Secret` in the top bar. Without gh, signed out or offline, the page goes without them: the top bar names the first file alone, and there is no description.

## What the gist does not have yet

gh-mini compares the clone with the gist as of the last `git push` or `git fetch`, and marks what the gist does not have:

- `not pushed`: a commit not pushed to the gist, with how many on the top page. It is not linked.
- `not on gist`: a file committed but never pushed. Files not committed keep the `untracked` mark of [Changes](changes.md).
- `can't push`: a directory, which a gist cannot hold. It is faded in the tree.

A push or a fetch reloads the page, so the marks go once the gist has what they tell. Before the gist's branch was ever fetched, nothing is marked.
