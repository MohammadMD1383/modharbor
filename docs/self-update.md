# Updating modharbor itself

`modharbor self-update` replaces the running `modharbor` binary with a release
published on [GitHub](https://github.com/MohammadMD1383/modharbor/releases).

```bash
modharbor self-update          # ask, then install the latest release
modharbor self-update --yes    # no confirmation
modharbor self-update --check  # only report; exit 0 = up to date, 1 = update available
```

## What it does

1. Asks GitHub for the latest release of `MohammadMD1383/modharbor`, or for the
   release named by `--version vX.Y.Z`.
2. Picks the release archive built for the current operating system and CPU
   architecture (`.tar.gz` on Linux and macOS, `.zip` on Windows).
3. Downloads `checksums.txt` and the archive. The download is shown with the
   same live progress bar as mod downloads (on a terminal).
4. Checks the archive's SHA-256 against `checksums.txt`. On a mismatch it
   stops and leaves the installed binary untouched.
5. Writes the new binary to a temporary file in the same directory, gives it
   the permissions of the current binary, and renames it over the old one, so
   the executable is never left half-written. On Windows a running `.exe`
   cannot be overwritten, so the old file is first renamed to
   `modharbor.exe.old`; the next `self-update` run deletes it.

## Flags

| Flag | Meaning |
| --- | --- |
| `--check` | Only report whether a newer release exists. Exit code `0` means up to date, `1` means an update is available (or the check failed to compare a development build). Nothing is downloaded or changed. |
| `--version vX.Y.Z` | Install a specific release, including an older one. |
| `--yes`, `-y` | Do not ask for confirmation. Required when stdin is not a terminal or with `--json`. |
| `--force` | Replace the binary even if it looks installed by a package manager. |
| `--json` | Print a JSON object with `current`, `latest`, `updateAvailable`, `updated` and, when relevant, `managedBy` and `upgradeCommand`. |

See the [command reference](reference/commands/modharbor_self-update.md).

## Development builds

A binary built from source reports version `dev` and has no release to
compare against. This includes binaries built with `go build` from a checkout, which report a Go pseudo-version. So `self-update` refuses unless you name the release to
install:

```bash
modharbor self-update --version v0.4.0
```

## Package managers

If the binary lives in a Homebrew Cellar, a Scoop apps directory,
`/usr/bin` and is owned by pacman (including AUR packages), or in the
`go install` directory (`GOBIN` or `GOPATH/bin`), `self-update` does not
overwrite it. It prints the matching upgrade command instead, for example
`brew upgrade modharbor`, `scoop update modharbor` or
`go install github.com/MohammadMD1383/modharbor/cmd/modharbor@latest`, and
exits with status 1. `--force` replaces it anyway.

## Errors

- **No write permission** for the directory holding the binary: the error
  names the directory. Re-run with elevated privileges, or install the
  release archive manually.
- **GitHub rate limit**: unauthenticated requests are limited per IP address.
  Set `GITHUB_TOKEN` to a GitHub personal access token to use the higher
  authenticated limit.

modharbor does not check for new versions in the background and never nags
you to update.
