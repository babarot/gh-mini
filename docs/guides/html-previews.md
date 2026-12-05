# HTML previews

An HTML file's Preview shows it as a browser does, with its styles, images and scripts, module scripts and `fetch` included. Turn on HTML preview in the settings to open HTML files that way; the Preview / Code switch works either way.

## How previews are served

The preview comes from a second port, at a name of the directory's own under `localhost`, such as `http://4628ff3d930b0881.localhost:7420`, so the file's scripts run in an origin of their own and cannot reach gh-mini's pages, nor the previews of another directory gh-mini serves. The page that shows a preview puts a token in its URL, which a page on another site does not have; what the preview loads or links to needs none. A path in the file starting with `/` resolves against the directory gh-mini serves.

The port is a free one, printed at start; set it with `--preview-port`. It listens on this machine only, whatever `--host` says, and a page opened from another machine shows HTML files as code. Through an SSH tunnel, forward the preview port too, to the same port number.

## What a preview's scripts can do

What a previewed file's scripts can still do, as with `python -m http.server`:

- read the files under the directory gh-mini serves, and send them anywhere

So preview only files you trust. They cannot read the cookies of `localhost`, which belong to another name.

Opening a file raw does not run its scripts, whatever its type.
