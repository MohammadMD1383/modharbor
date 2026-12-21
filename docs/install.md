# Installation

modharbor is a single static binary with no runtime dependencies. Every
[GitHub release](https://github.com/MohammadMD1383/modharbor/releases/latest)
ships archives for Windows, macOS and Linux, Linux packages, and a checksum file.

## Windows

1. Download `modharbor_<version>_windows_amd64.zip` (or `_arm64` on ARM
   machines) from the [latest release](https://github.com/MohammadMD1383/modharbor/releases/latest).
2. Extract it, for example to `C:\Tools\modharbor`.
3. Add that folder to your `PATH` so you can run `modharbor` from any terminal:
   open PowerShell and run

    ```powershell
    [Environment]::SetEnvironmentVariable("Path", $env:Path + ";C:\Tools\modharbor", "User")
    ```

    then open a new terminal window.
4. Check it works:

    ```powershell
    modharbor version
    ```

Windows gets a `.zip` because Explorer opens it without extra tools; the binary
inside is `modharbor.exe`.

## macOS and Linux archives

```sh
# pick your platform: linux_amd64, linux_arm64, darwin_amd64, darwin_arm64
VERSION=0.4.0
curl -LO https://github.com/MohammadMD1383/modharbor/releases/download/v$VERSION/modharbor_${VERSION}_linux_amd64.tar.gz
tar xzf modharbor_${VERSION}_linux_amd64.tar.gz modharbor
sudo install modharbor /usr/local/bin/
```

The binaries are built with `CGO_ENABLED=0`, so they run on any distribution
regardless of its libc.

## Debian/Ubuntu and Fedora/openSUSE packages

```sh
sudo apt install ./modharbor_0.4.0_linux_amd64.deb   # Debian, Ubuntu
sudo dnf install ./modharbor_0.4.0_linux_amd64.rpm   # Fedora, RHEL, openSUSE
```

Both install `/usr/bin/modharbor` plus the licence, README and changelog under
`/usr/share/doc/modharbor/`. Packages exist for `amd64` and `arm64`.

## With Go

```sh
go install github.com/MohammadMD1383/modharbor/cmd/modharbor@latest
```

Needs Go 1.23 or newer, and `$(go env GOPATH)/bin` on your `PATH`. A
`go install` build reports its module version in `modharbor version`.

## Release assets

| Asset | Platform |
| --- | --- |
| `modharbor_<version>_windows_amd64.zip`, `_windows_arm64.zip` | Windows |
| `modharbor_<version>_darwin_amd64.tar.gz`, `_darwin_arm64.tar.gz` | macOS (Intel, Apple silicon) |
| `modharbor_<version>_linux_amd64.tar.gz`, `_linux_arm64.tar.gz` | Linux |
| `modharbor_<version>_linux_amd64.deb` / `.rpm`, `_linux_arm64.deb` / `.rpm` | Linux packages |
| `checksums.txt` | SHA-256 of every file above |

Each archive holds the binary, `LICENSE`, `README.md` and `CHANGELOG.md`.
There is no Homebrew, Scoop, Chocolatey or AUR package yet.

## Verify the download

```sh
sha256sum --ignore-missing -c checksums.txt     # Linux
shasum -a 256 --ignore-missing -c checksums.txt # macOS
```

On Windows:

```powershell
Get-FileHash .\modharbor_0.4.0_windows_amd64.zip -Algorithm SHA256
```

and compare the hash with the matching line of `checksums.txt`.

Then confirm the version:

```console
--8<-- "docs/examples/version.txt"
```

## Shell completion

```sh
modharbor completion bash > /etc/bash_completion.d/modharbor   # bash
modharbor completion zsh > "${fpath[1]}/_modharbor"            # zsh
modharbor completion fish > ~/.config/fish/completions/modharbor.fish
modharbor completion powershell | Out-String | Invoke-Expression  # PowerShell, current session
```

The bash script needs the `bash-completion` package (most distributions
install it by default). For zsh, `compinit` must be enabled; for PowerShell,
add the line to your `$PROFILE` to keep it across sessions.

Completion asks modharbor itself, so it knows more than command and flag
names:

| Where | Completes |
| --- | --- |
| every `[instance]` argument, `-i/--instance` | instance ids under your Minecraft directory |
| `remove` | installed mods in the instance in scope (by mod id, or file name when the id is ambiguous) |
| `link`, `unlink` | installed jar file names |
| `add`, `info`, `link <mod> <project>` | Modrinth project slugs |
| `--loader`, `--channel` | their allowed values |

The instance in scope is the one already typed on the line, else
`--instance`, else `defaultInstance`. Slug completion starts after two
characters and searches Modrinth (for `add`, only projects with builds for
that instance), giving up after two seconds; answers are cached for a few
hours in `completion.json` in the cache directory. With `--offline` only that
cache is used. If anything fails you simply get no suggestions.

## Build from source

```sh
git clone https://github.com/MohammadMD1383/modharbor
cd modharbor
make build      # bin/modharbor with version, commit and date stamped in
```

## Uninstall

Delete the binary (or `apt remove modharbor` / `dnf remove modharbor`). To
remove its data too, delete the files printed by `modharbor config path` and
`modharbor cache path`, and the `modharbor` folder in your user cache directory
(`%LOCALAPPDATA%\modharbor` on Windows, `~/Library/Caches/modharbor` on macOS,
`~/.cache/modharbor` on Linux). Your mods are never stored there; nothing in
your Minecraft folder depends on modharbor.
