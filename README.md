# gh-mini

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="internal/server/assets/logo-dark.svg">
  <img align="left" src="internal/server/assets/logo.svg" alt="gh-mini" width="96">
</picture>

A small, local GitHub for directories of Markdown.

```sh
gh-mini            # serve the current directory
gh-mini docs/      # serve another directory
gh-mini notes.md   # serve the current directory and open notes.md
```

One gh-mini serves every directory you open on its port, each under its path, such as `http://localhost:6419/~/notes/`, with:

- a file tree with a file finder (press `t`), and directory pages that show their README, as GitHub does
- Markdown rendered as GitHub renders it: alerts, task lists, footnotes, Mermaid, math, emoji
- source files highlighted, with line numbers you can link to
- HTML files previewed as a browser shows them, scripts included
- translations side by side, such as `guide.md` and `guide.ja.md`
- themes, built in or written as CSS, each in light and dark
- what changed since the last commit, in the tree and as diffs, and on a branch, since it left the default branch
- live reload when files change
- a switcher between the directories served, by the repository's name or with `⌘K`

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/demo-dark.png">
  <img src="docs/images/demo-light.png" alt="gh-mini serving its own repository">
</picture>

## Install

As a [gh](https://cli.github.com/) extension, run as `gh mini`:

```sh
gh extension install babarot/gh-mini
```

Or with Go, run as `gh-mini`:

```sh
go install github.com/babarot/gh-mini@latest
```

Or with [Nix](https://nixos.org/), run as `gh-mini`:

```sh
nix profile install github:babarot/nur-packages#gh-mini
```

## Verifying a release

Each asset of a release, and its checksums file, comes with a [build provenance attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds) made by the release workflow. Check that an asset you downloaded was built by that workflow from this repository with the [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify):

```sh
gh attestation verify gh-mini_darwin-arm64 \
  --repo babarot/gh-mini \
  --signer-workflow babarot/gh-mini/.github/workflows/release.yaml \
  --source-ref refs/heads/main
```

A checksum taken from the same release only shows that the download matches that release; the attestation also shows that the asset was built by this repository's release workflow, not uploaded from somewhere else. Releases before the first one with attestations have none.

## Flags

| Flag | Default | Of | |
|---|---|---|---|
| `-p`, `--port` | `6419` | | Port of the gh-mini to serve the directory, started on it when there is none; `0` starts one on a free port |
| `--no-open` | | | Do not open the browser |
| `-b`, `--background` | | | Return once serving, and keep serving the directory until `--shutdown` |
| `--host` | `localhost` | server | Address to listen on |
| `--preview-port` | a free one | server | Port HTML previews are served on, printed at start |
| `--theme` | `$GH_MINI_THEME` | server | Theme until one is picked in the settings |
| `--theme-dir` | `~/.config/gh-mini/themes` | server | Directory of themes |
| `--no-reload` | | directory | Do not reload pages when files change |
| `--no-changes` | | directory | Do not read what changed since the last commit |
| `--skip` | `.git,node_modules,.DS_Store` | directory | Names left out of the tree |
| `--translations` | `$GH_MINI_TRANSLATIONS`, else `suffix` | directory | How translations are named |
| `--list` | | | Print the directories served, a port, a GitHub repository and a directory to a line |
| `--shutdown` | | | Stop the gh-mini on the ports, or serving the directories, given, or the directories on the lines of `--list` in stdin |
| `--version` | | | Print the version |

The flags of the server are those of the gh-mini that started it; given to a gh-mini that opens its directory in one running, they have no effect. The flags of a directory open it again with them (see [Several directories](docs/guides/servers.md)).

How you like to see the pages, such as the theme, is picked in the settings in the page (press `,`).

## HTML previews

An HTML file's preview runs its scripts. They run in an origin of their own and cannot reach gh-mini's pages, but, as with `python -m http.server`, they can read the files of the directory gh-mini serves them from and send them anywhere. Preview only files you trust.

## Guides

- [Markdown](docs/guides/markdown.md): what is rendered as GitHub renders it, and which HTML is kept
- [Files and live reload](docs/guides/files.md): what the tree shows, and what is watched
- [Changes](docs/guides/changes.md): what changed since the last commit, and where it shows
- [Gists](docs/guides/gists.md): how a gist's clone is shown, and what the gist does not have yet
- [Settings](docs/guides/settings.md): the settings and keyboard shortcuts, and how they meet the flags
- [HTML previews](docs/guides/html-previews.md): how previews are served, and what their scripts can do
- [Translations](docs/guides/translations.md): how translations are named, and how to name yours otherwise
- [Themes](docs/guides/themes.md): writing a theme of your own
- [Several directories](docs/guides/servers.md): how one gh-mini serves them, and how to list and stop them

## License

MIT
