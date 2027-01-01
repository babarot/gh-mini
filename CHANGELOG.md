# Changelog

## [v0.6.3](https://github.com/babarot/gh-mini/compare/v0.6.2...v0.6.3) - 2027-01-01

## [v0.6.2](https://github.com/babarot/gh-mini/compare/v0.6.1...v0.6.2) - 2026-12-28

### Improvements
- Open the browser with $BROWSER when it is set by @babarot in https://github.com/babarot/gh-mini/pull/72

## [v0.6.1](https://github.com/babarot/gh-mini/compare/v0.6.0...v0.6.1) - 2026-12-06
### Improvements
- Write a log when serving in the background by @babarot in https://github.com/babarot/gh-mini/pull/53
- Replace the logo with a mascot by @babarot in https://github.com/babarot/gh-mini/pull/55

## [v0.6.0](https://github.com/babarot/gh-mini/compare/v0.5.0...v0.6.0) - 2026-12-06
### New Features
- Switch between the directories served from the page by @babarot in https://github.com/babarot/gh-mini/pull/52
### Improvements
- Serve each directory's previews at an origin of its own by @babarot in https://github.com/babarot/gh-mini/pull/47
- Serve a directory under the path it is known by by @babarot in https://github.com/babarot/gh-mini/pull/48
- Open a directory in the gh-mini already on the port by @babarot in https://github.com/babarot/gh-mini/pull/49
### Refactorings
- Split server options into shared and per-directory ones by @babarot in https://github.com/babarot/gh-mini/pull/43
- Let a directory's pages put a base before its URLs by @babarot in https://github.com/babarot/gh-mini/pull/45
- Tell every directory's changes on one event stream by @babarot in https://github.com/babarot/gh-mini/pull/46

## [v0.5.0](https://github.com/babarot/gh-mini/compare/v0.4.0...v0.5.0) - 2026-12-05
### New Features
- Read whether the origin is a gist, and what the gist holds by @babarot in https://github.com/babarot/gh-mini/pull/40
- Show a gist's clone as the gist by @babarot in https://github.com/babarot/gh-mini/pull/41
### Bug fixes
- Do not read a gist's origin as a repository on GitHub by @babarot in https://github.com/babarot/gh-mini/pull/39
### Improvements
- Open the gh-mini serving a directory instead of serving it again by @babarot in https://github.com/babarot/gh-mini/pull/37

## [v0.4.0](https://github.com/babarot/gh-mini/compare/v0.3.0...v0.4.0) - 2026-12-05
### New Features
- Add --background to return once serving by @babarot in https://github.com/babarot/gh-mini/pull/36
### Bug fixes
- Clear the browser tests' storage per origin by @babarot in https://github.com/babarot/gh-mini/pull/34

## [v0.3.0](https://github.com/babarot/gh-mini/compare/v0.2.2...v0.3.0) - 2026-11-20
### New Features
- List the gh-mini servers running, and stop them by @babarot in https://github.com/babarot/gh-mini/pull/32

## [v0.2.2](https://github.com/babarot/gh-mini/compare/v0.2.1...v0.2.2) - 2026-11-04
### Improvements
- Lint with golangci-lint and run the checks as mise tasks by @babarot in https://github.com/babarot/gh-mini/pull/26
### Others
- Sync shared files from github-config by @babarot in https://github.com/babarot/gh-mini/pull/22

## [v0.2.1](https://github.com/babarot/gh-mini/compare/v0.2.0...v0.2.1) - 2026-10-09
### Bug fixes
- Build with Go 1.26.9 for the vulnerabilities in net/http by @babarot in https://github.com/babarot/gh-mini/pull/10
- Show the source view in the monospace font set by the page by @babarot in https://github.com/babarot/gh-mini/pull/12

## [v0.2.0](https://github.com/babarot/gh-mini/compare/v0.1.0...v0.2.0) - 2026-10-08
### New Features
- Show uncommitted changes in the tree and as diffs by @babarot in https://github.com/babarot/gh-mini/pull/2
- Show where the branch stands against its base by @babarot in https://github.com/babarot/gh-mini/pull/7
### Bug fixes
- Keep the commit above an HTML preview one line high by @babarot in https://github.com/babarot/gh-mini/pull/4

## [v0.1.0](https://github.com/babarot/gh-mini/commits/v0.1.0) - 2026-10-08
