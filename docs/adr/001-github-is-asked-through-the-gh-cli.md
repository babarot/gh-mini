# ADR-001: GitHub is asked through the gh CLI, not go-gh

## Status

Accepted

## Context

gh-mini serves a local directory, and almost everything it shows comes from the files and from git. Two things only GitHub knows: the pull request of the branch a repository is on, and the owner, description and visibility of a gist a directory was cloned from. Both are extras: the page is whole without them.

gh-mini is installed as a gh extension, with `go install`, or with Nix, so gh is not always there, and when it is, it may not be signed in.

The alternative to running gh is [go-gh](https://github.com/cli/go-gh), the library gh extensions use to call the API in process. Checked in go-gh v2.17.1:

- It reads the token from `GH_TOKEN` and the like, or from gh's config file. When gh keeps the token in the system keyring, as it does by default, go-gh runs `gh auth token` to get it. On most machines go-gh would still start gh, and still need it installed and signed in.
- It resolves the repository from the git remotes, but finding the pull request of a branch, including one opened from a fork, is left to the caller. `gh pr view <branch>` does that lookup.
- Its module requires a terminal UI stack, a template library and a GraphQL client, where gh-mini has few dependencies.

## Decision

- gh-mini asks GitHub by running the gh CLI as a subprocess, found on `PATH` when the server starts. It does not call the GitHub API itself, and does not depend on go-gh or another GitHub client library.
- gh-mini holds no GitHub token and reads none. Authentication, hosts and the choice of repository are gh's.
- Every call has a timeout, and a call that fails for any reason (no gh, not signed in, GitHub not reached, nothing found) leaves out what it would have shown, without an error on the page. Nothing gh-mini does requires gh.
- What is asked lives with the feature that shows it: the pull request in [internal/server/pr.go](../../internal/server/pr.go), the gist in [internal/server/gist.go](../../internal/server/gist.go).

## Alternatives

- go-gh for the API, with the token found as gh finds it. Not chosen: it saves a process only where the token is in the environment or the config file, adds a large dependency tree, and would have gh-mini rewrite the branch to pull request lookup that `gh pr view` does.
- Calling the REST API with `net/http` and a token from `GH_TOKEN`. Not chosen: users signed in with gh would see nothing until they also set a token, and gh-mini would have to keep a credential it does not need.

## Consequences

- A feature that needs GitHub is written as a gh command and its JSON output, and degrades to nothing when the command fails.
- Tests replace gh with a script on `PATH` ([internal/server/pr_test.go](../../internal/server/pr_test.go), [e2e/gist_test.go](../../e2e/gist_test.go)); a new call to gh is tested the same way, not against an HTTP fake.
- Each lookup starts a process, so its results are cached rather than asked on every page load.
- If gh changes the JSON fields gh-mini reads, the extra disappears rather than breaks the page; noticing it is left to the tests above.
- If gh-mini comes to call GitHub often or needs answers gh has no command for, this decision should be weighed again, starting from the facts in Context.
