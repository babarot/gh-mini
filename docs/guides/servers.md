# Several directories

One gh-mini serves every directory on a port, each under the path it is known by: a directory in your home directory under `~` and its path from there, any other under its absolute path. The URL of a directory stays the same from run to run, whatever else is served, so it can be kept and shared.

```console
$ gh mini ~/notes
gh-mini: serving /Users/me/notes at http://localhost:6419/~/notes/
```

The top of the server, `http://localhost:6419/`, lists the directories it serves, when opened on this machine. So does the button by the repository's name in a page, and `⌘K` (`Ctrl+K` on Windows and Linux) in the middle of the page, even while typing in a field: type to narrow them, and pick one to go to it. gh-mini does not serve the root of the file system, whose path is the top, nor a directory out of the home directory whose path starts with `/~` or `/_mini`, which would be taken for another.

## The port picks the gh-mini

A gh-mini looks for the one on its port, `--port`, 6419 if none. When there is one, it opens its directory there and serves it until ^C. When there is none, it starts one, which serves its directory until ^C too, and the others' with it. A port taken by something else is not passed over for the next one: give gh-mini another port with `-p`. `-p 0` starts a gh-mini of its own on a free port.

```console
$ gh mini ~/src/gh-mini
gh-mini: serving /Users/me/src/gh-mini at http://localhost:6419/~/src/gh-mini/, on the gh-mini on port 6419
```

A file in a directory served there is opened in it, wherever it is given from, unless flags of a directory are given with it, which are for a directory of its own. A directory below one served, given as a directory, is served on its own.

```console
$ gh mini ~/notes/todo.md
gh-mini: serving /Users/me/notes at http://localhost:6419/~/notes/todo.md, on the gh-mini on port 6419
```

^C in a gh-mini that opened its directory in another stops serving that directory, unless another gh-mini serves it too. ^C in the gh-mini that started the server stops it, and every directory with it. A gh-mini stops once it serves no directory.

## The browser

A gh-mini opens the directory or file it is given in the browser, whether it starts the server, opens it in one running, or serves in the background. When `$BROWSER` is set, it runs the command there with the URL as the last argument; otherwise it runs `open` on macOS, `explorer` on Windows and `xdg-open` elsewhere. The command may have arguments, with quotes around what holds spaces or backslashes:

```sh
BROWSER="open -a 'Google Chrome'" gh mini ~/notes
```

A command that cannot be started is told, and the directory is served all the same. `--no-open` opens nothing, whatever `$BROWSER` is.

## Flags given to a gh-mini running

The flags of a directory, `--skip`, `--translations`, `--no-changes` and `--no-reload`, apply to the directory: given again, they open it again with them, and the pages open on it reload. The flags of the server, `--host`, `--preview-port`, `--theme` and `--theme-dir`, are those it was started with; given to a gh-mini that finds one running, they have no effect, and it says so. `--host` asking to show the directory to other machines is taken as it is when the server listens to them already. To start the server with others, stop it first.

A gh-mini meant for this machine only, as with the default `--host localhost`, does not open its directory in one listening to other machines too, which would show it to them: give it another port, or `--host` to show it to them. A gh-mini of another version is not asked to open one either: stop it with `--shutdown` and its port, then run gh-mini again.

## Keeping a directory served

`--background` (`-b`) gives the terminal back once the directory is served, after telling where. The directory stays served when the terminal is closed, until `--shutdown` names it. When no gh-mini is on the port, the one started so keeps serving in the background too. A gh-mini that cannot start tells why, and `--background` fails with it.

A gh-mini serving in the background has no terminal to tell what goes wrong later, such as a file it cannot watch. It writes what it tells to a log instead, `$XDG_STATE_HOME/gh-mini/logs/<port>.log` (`~/.local/state/gh-mini/logs` without it), each line with its time, and says where once it serves; so does a gh-mini that opens another directory in it. The log begins anew each time a gh-mini starts on the port.

```sh
gh mini -b ~/notes
```

## Listing and stopping

`--list` prints the directories served, a port, the GitHub repository of its origin remote and a directory to a line, separated by tabs. A directory without a remote on GitHub has no repository:

```console
$ gh mini --list
6419		/Users/me/notes
6419	babarot/gh-mini	/Users/me/src/gh-mini
```

`--shutdown` takes ports, which stop the gh-mini on them, and directories, which stop being served:

```sh
gh mini --shutdown 6419
gh mini --shutdown ~/notes
```

Given none, it reads lines of `--list` from stdin and stops serving each directory on its port, so one can be picked to stop:

```sh
gh mini --list | fzf | gh mini --shutdown
```

A gh-mini in the foreground serving a directory stopped so tells it and returns.

## How gh-mini finds one running

A gh-mini tells where it is in a file in `$XDG_STATE_HOME/gh-mini/servers` (`~/.local/state/gh-mini/servers` without it), removed when it stops. The file holds a token that opening a directory and `--shutdown` send; a page in a browser cannot read it, so a page can do neither. A gh-mini killed outright leaves its file behind; the next gh-mini to look finds nothing answering there and removes it. Two gh-mini started at once on a port wait for each other, with a lock in `$XDG_STATE_HOME/gh-mini/locks`, so that they make one server.
