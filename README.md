# modharbor

[![CI](https://github.com/MohammadMD1383/modharbor/actions/workflows/ci.yml/badge.svg)](https://github.com/MohammadMD1383/modharbor/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/MohammadMD1383/modharbor?sort=semver)](https://github.com/MohammadMD1383/modharbor/releases/latest)
[![Docs](https://img.shields.io/badge/docs-mohammadmd1383.github.io%2Fmodharbor-2ea44f)](https://mohammadmd1383.github.io/modharbor/)
[![License: MIT](https://img.shields.io/github/license/MohammadMD1383/modharbor)](LICENSE)

**Keep your Minecraft mods up to date, consistent and recoverable — from the command line.**

modharbor identifies every jar in your mods folder by its exact hash, then tells
you what is outdated, broken or missing. It updates mods to builds made for
*your* Minecraft version and loader, moves a whole mod list to a new Minecraft
release, and snapshots everything it replaces so one command undoes it.

It works with the folders the official launcher and TLauncher create —
`.minecraft/mods` or `.minecraft/versions/<id>/mods` — and finds the instances
of Prism Launcher, MultiMC, the Modrinth App, the CurseForge app and
ATLauncher too, on Windows, macOS and Linux; any other folder with a `mods`
folder in it works when you pass its path. Mods come from
[Modrinth](https://modrinth.com); no account needed.

**📖 Documentation: <https://mohammadmd1383.github.io/modharbor/>**

## Install

- **Windows** — download `modharbor_<version>_windows_amd64.zip` from the
  [latest release](https://github.com/MohammadMD1383/modharbor/releases/latest),
  extract it, and put `modharbor.exe` on your `PATH`.
- **macOS / Linux** — `.tar.gz` archives on the same page; `.deb` and `.rpm`
  packages for Linux.
- **Go 1.23+** — `go install github.com/MohammadMD1383/modharbor/cmd/modharbor@latest`

Every release has a `checksums.txt`. Details:
[installation guide](https://mohammadmd1383.github.io/modharbor/install/).

## 30 seconds

```sh
modharbor instances          # what it found in your .minecraft
modharbor outdated 1.21.1    # updates for the instance whose id contains 1.21.1
modharbor update 1.21.1 --all
modharbor rollback 1.21.1    # put the old jars back if anything broke
```

```console
$ modharbor outdated 1.21.1

────────────────────────────────────────────────────────────────────────
  Update check
  fabric-loader-0.16.10-1.21.1 (MC 1.21.1, Fabric)
────────────────────────────────────────────────────────────────────────

     MOD           INSTALLED               AVAILABLE                        SIZE
  ──────────────────────────────────────────────────────────────────────────────
  ⇢  Fabric API    0.116.13+1.21.1         0.116.19+1.21.1                2.5 MB
  ⇢  Iris Shaders  1.8.7+1.21.1-fabric     1.8.14-beta.1+1.21.1-fabric    2.8 MB
  ⇢  Lithium       mc1.21.1-0.15.2-fabric  mc1.21.1-0.15.4-fabric       797.5 kB
  ⇢  Mod Menu      11.0.4                  11.0.5                       975.8 kB
  ⇢  Sodium        mc1.21.1-0.8.13-fabric  mc1.21.1-0.8.15-fabric         1.6 MB
  ──────────────────────────────────────────────────────────────────────────────
     5             to update

  └─ run `modharbor update` to install these
```

## What it can do

| Command | |
| --- | --- |
| `instances`, `list`, `scan` | see instances and installed mods (`list` shows whether each runs on the client, server or both; `--known` hides unmatched jars) |
| `outdated`, `update`, `watch` | check for and apply updates, or poll for new ones |
| `watch --notify`, `schedule` | desktop or webhook (Discord, ntfy) notifications from a background check |
| `doctor`, `deps` | find duplicates, missing or mismatched dependencies, wrong-version mods |
| `search`, `info`, `add`, `remove` | find and install mods with their dependencies |
| `upgrade` | move an instance to a new Minecraft version in one step; `--check` answers "can I upgrade yet?" |
| `migrate` | rebuild a mod list for a new Minecraft version (`--side server` builds a dedicated server's from a client's) |
| `rollback` | restore the jars the last change replaced |
| `export`, `import` | Modrinth `.mrpack` modpacks, with accurate client/server `env` (`--side server` for server packs) |
| `link`, `unlink`, `cache`, `config` | fix an identification, inspect state, change settings |

Every command takes `--dry-run` where it changes something, and `--json` for
scripts. The full [command reference](https://mohammadmd1383.github.io/modharbor/reference/commands/)
is generated from the binary's own help.

## Safety

- Only builds for the instance's exact Minecraft version and loader are
  installed, and a build that needs a newer loader than yours is never chosen.
- Every download is verified against its published SHA-512.
- Nothing is deleted: replaced and removed jars go to
  `mods/.modharbor-backup/`, and `modharbor rollback` restores them.
- Launcher files and loaders are read, never written.

## Contributing

Bug reports and pull requests are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md)
and the [security policy](SECURITY.md). Changes are listed in the
[changelog](CHANGELOG.md).

## License

[MIT](LICENSE) © MohammadMD1383
