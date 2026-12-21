# Concepts

## Instances

An **instance** is a mods folder together with the Minecraft version and mod
loader it belongs to. `modharbor instances` lists every one it can see under
your Minecraft directory and in the instance folders of other launchers:

```console
--8<-- "docs/examples/instances.txt"
```

modharbor recognises:

| Layout | Mods folder | Where the version and loader come from |
| --- | --- | --- |
| Official launcher / TLauncher, shared folder | `.minecraft/mods` | the most recently played modded profile in `launcher_profiles.json` whose game directory is the default |
| Official launcher / TLauncher, per-version folder | `.minecraft/versions/<id>/mods` | `versions/<id>/<id>.json`: its libraries (`intermediary`, `fabric-loader`, Forge, NeoForge), `inheritsFrom`, or the installer's id such as `fabric-loader-0.16.10-1.21.1` |
| Prism Launcher / MultiMC | `instances/<name>/.minecraft/mods` (or `minecraft/mods`) | the `net.minecraft` and loader components in `mmc-pack.json`; the display name from `instance.cfg` |
| Modrinth App | `profiles/<name>/mods` | `game_version` and `loader` in `profile.json` |
| CurseForge app | `Instances/<name>/mods` | `gameVersion` and `baseModLoader` in `minecraftinstance.json` |
| ATLauncher | `instances/<name>/mods` | `id` and `launcher.loaderVersion` in `instance.json` |
| Any other folder | `<folder>/mods` | `--mc-version` and `--loader` |

The instances of Prism, the Modrinth App, the CurseForge app and ATLauncher are
found automatically when those launchers are installed in their default
places:

| Launcher | Windows | macOS | Linux |
| --- | --- | --- | --- |
| Prism Launcher | `%APPDATA%\PrismLauncher` | `~/Library/Application Support/PrismLauncher` | `~/.local/share/PrismLauncher`, or the Flatpak's `~/.var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher` |
| Modrinth App | `%APPDATA%\ModrinthApp` | `~/Library/Application Support/ModrinthApp` | `~/.local/share/ModrinthApp` |
| CurseForge app | `%USERPROFILE%\curseforge\minecraft\Instances` | `~/Documents/curseforge/minecraft/Instances` | `~/curseforge/minecraft/Instances` |
| ATLauncher | `%APPDATA%\ATLauncher` | `~/Library/Application Support/ATLauncher` | `~/.local/share/atlauncher`, or the Flatpak's data folder |

Prism's `InstanceDir` setting is honoured, and the older `com.modrinth.theseus`
folder of the Modrinth App is searched too. MultiMC is portable, so it has no
default place: add its `instances` folder — or any other folder of instances,
or a single instance folder — to the
[`instanceRoots`](configuration.md#keys) setting:

```sh
modharbor config set instanceRoots ~/Apps/MultiMC/instances
```

Any folder that holds a `mods` folder can also be passed as a path, without
any setup: `modharbor list ~/server`. When its manifest does not say which
Minecraft version and loader it runs, add `--mc-version` and `--loader`.

The Modrinth App's newer releases keep profile settings in a database rather
than `profile.json`; their profiles are still listed, and need `--mc-version`
and `--loader` the same way.

### Choosing an instance

Every command that works on an instance takes it as its last argument, as
`-i/--instance`, or from `defaultInstance` in the config. The reference can be
the full id, a path, or **any unique part of the id**: `1.21.1` is enough when
only one instance contains it. Launcher instances go by their folder name
(`"Fabulously Optimized"`, or just `fabulously`); when that name is already
taken by another instance, the launcher is put in front of it, as in
`prism:1.21.1`. An ambiguous reference is an error rather than a guess:

```console
--8<-- "docs/examples/ambiguous.txt"
```

### When the version cannot be detected

A hand-made profile may not say which Minecraft version or loader it runs.
modharbor will not guess — picking a build for the wrong version is how mods
break — and tells you so. Supply the missing piece:

```sh
modharbor outdated --mc-version 1.21.1 --loader fabric
```

## Identifying mods

Each jar is identified in this order, stopping at the first confident answer:

1. **Cache** — a jar seen before (same SHA-1) is answered from `state.json`.
2. **Hash** — Modrinth's lookup by SHA-1. Exact, 100 %.
3. **CurseForge id** — TLauncher records the CurseForge project of mods it
   installed; modharbor maps that to the Modrinth project.
4. **Slug** and **name** — the mod id inside `fabric.mod.json` / `mods.toml`,
   matched against Modrinth projects with a confidence score.

```console
--8<-- "docs/examples/scan.txt"
```

If a guess is wrong, pin it: `modharbor link <jar> <project>`. Manual links win
over automatic identification and never expire.

```console
--8<-- "docs/examples/link.txt"
```

## Progress on a terminal

Long commands draw one live progress line on stderr while they work, and
erase it before printing results or asking a question:

```text
identifying  ██████████░░░░░░░░░░  50% 4/8  Sodium
checking     ██████░░░░░░░░░░░░░░  30% 0/2  Fabric Language Kotlin  4.9 MB/8.3 MB  3.1 MB/s  ETA 1.1s
```

The line shows the phase (`identifying`, `planning`, `checking`,
`downloading`, `installing`, `resolving`, `importing`), a bar with the
number of mods done out of the total, and the mod being worked on. While a
file downloads it also shows the bytes received, and, once the transfer has
been running for a moment, the speed and an estimated time remaining. Speed
and the estimate only appear when the server reports the file size.

`migrate` and `update` show identifying and planning, then, when they apply
changes, checking (the dependency-range downloads) and installing.
`outdated`, `doctor`, `list`, `scan` and the other commands that identify
jars show the identifying and planning phases. `add` shows resolving and
downloading, counting dependencies as they are discovered. `import` shows
each pack file as it downloads.

The line is not drawn when stderr is not a terminal (pipes, redirects), with
`--quiet`, `--json` or `--no-color`, when `NO_COLOR` is set, or in CI, so
logs and scripts see exactly the same output as before.

## Choosing from a list

`update`, `remove` and `add` sometimes ask you to choose. On a terminal that
is a keyboard-driven list:

```text
  ? Select mods to update  2 of 3 selected
  ❯ ◉ Sodium            0.6.0 → 0.6.1
    ○ Iris              1.8.7 → 1.8.8
    ◉ Mod Menu          13.0.0 → 13.0.1
  ↑↓ move · space toggle · a all · n none · type to filter · enter accept · esc cancel
```

| Key | Action |
| --- | --- |
| `↑` `↓`, `j` `k`, `ctrl-p` `ctrl-n` | move (wraps around) |
| `PgUp` `PgDn`, `Home` `End`, `g` `G` | jump |
| `space` | select or deselect the highlighted row |
| `tab` | toggle the row and move down |
| `a` / `n` | select all / none of the rows shown |
| any other letter, or `/` | filter rows by text; `enter` keeps the filter, `esc` clears it |
| `enter` | accept |
| `esc`, `q`, `ctrl-c` | cancel: nothing is changed |

Where the list cannot run — stdin or stdout is not a terminal, `TERM=dumb`,
`MODHARBOR_NO_PICKER=1`, or a console without VT input (Windows before 10) —
the same question is a numbered prompt instead: type numbers or ranges to
choose (`1,3`, `2-4`), `-2` to drop one from the default, `all` or `none`, or
press enter for the default. `--yes`, `--all` and `--json` never ask.

What asks, and what is preselected:

- **`update`** lists the available updates, all selected.
- **`remove`** with no mod named lists the installed mods, none selected. The
  usual confirmation and backup still follow.
- **`add`** with no project asks for a search and lists the results that have
  builds for the instance, none selected. A name that is neither a slug nor a
  project id and matches several projects lists them with the best match
  selected, which is what `add --yes` installs.

## Providers

**Modrinth** is the source of truth for updates and downloads, and needs no
account or key.

**CurseForge** is optional. Without a key modharbor still uses the CurseForge
ids TLauncher stores to identify mods. With a key (free from the
[CurseForge console](https://console.curseforge.com/)) it can also read the
CurseForge API:

```sh
modharbor config set curseForge.apiKey <your-key>
```

A mod published only on CurseForge is reported as such and left alone; install
or update it from the CurseForge app or your launcher.

## Channels

Modrinth builds are tagged **release**, **beta** or **alpha**. The channel is a
hard filter: on the default `release` channel a beta is never installed.

```sh
modharbor update --channel beta          # this run
modharbor config set channel beta        # always
```

The channel is the author's tag, not the version string. Iris, for example,
publishes `1.8.14-beta.1` tagged as a *release*, so it is offered on the release
channel.

## Compatibility and dependency ranges

A build is only considered when it targets your instance's exact Minecraft
version and loader (Quilt instances also accept Fabric builds). Before a jar is
installed by `add`, `update` or `migrate`, modharbor reads the ranges it
declares:

- **Loader range** — if the newest build needs a newer Fabric Loader than the
  instance has, modharbor takes the newest older build that fits and says so.
  If none fits, `update` keeps the jar you have and `add` refuses.
- **Mod-to-mod ranges** — what each build requires of the others
  (`fabric.mod.json` `depends`, Modrinth `required` dependencies).
- **Known conflicts** — what each build says it cannot run with: Fabric and
  Quilt `breaks`, NeoForge `type="incompatible"` and Modrinth `incompatible`
  dependencies. Fabric `conflicts` and NeoForge `discouraged` only make the
  loader warn, so they are reported but not avoided.

```console
--8<-- "docs/examples/add.txt"
```

### Resolving the set together

Picking each mod's newest build on its own is not enough: Iris 1.11.4 requires
Sodium 0.9.x, while the newest Sodium for MC 26.1 is 0.8.9. So `migrate`,
`update` and `add` resolve the whole set at once. Each mod offers its newest
compatible build and up to eight older ones; the jars that stay (and the loader)
are fixed. modharbor searches the candidates newest first, backtracking when a
pick leaves another mod without a build that fits, and settles on the newest
set in which every declared range holds. Mods nothing depends on keep their
newest build where possible; their dependencies are held back first.

- A mod that did not get its newest build is shown as **held back**, with the
  constraint that drove it: `held back: Iris 1.11.4 needs sodium 0.9.x
  (planned: 0.8.9), but no Sodium build for MC 26.1 matches (newest: 0.8.9)`.
- When no set fits, `migrate` skips the mod with that explanation, `update`
  keeps the installed jar, and `add` stops for a loader range, or warns and
  (interactively) asks before installing a mod that conflicts with something
  installed or planned.
- An older jar is only downloaded when the search reaches it, and the search is
  bounded; if it ever gives up, each mod takes the newest build that fits the
  ones before it and the run says so.

`migrate --dry-run`, the interactive preview and `update` (including
`--dry-run`) fetch the candidate jars into a temporary directory to do this, so
the plan shows what the real run will install; your mods folder is untouched.
`add --dry-run` and `outdated` download nothing and check only what Modrinth
declares. `modharbor doctor` and `modharbor deps` report range problems and
declared conflicts in what is already installed, and `--json` output includes
a `conflicts` list.

## Backups and rollback

modharbor never deletes a jar it replaces. Before any change it moves the old
files into a timestamped snapshot in `mods/.modharbor-backup/<UTC time>`.
Removed mods go to `mods/.modharbor-backup/removed`. The launcher ignores this
folder.

```sh
modharbor rollback --list          # snapshots, newest first
modharbor rollback --dry-run       # what the newest one would restore
modharbor rollback --yes           # restore it
modharbor rollback --to 20261212T112613Z
```

A rollback archives the jars it displaces into a new snapshot first, so it can
be rolled back too. Snapshots are kept until you delete them.
Set `autoBackup` to `false` only if you have your own backups.

## The cache (state.json)

modharbor remembers what it learned in one JSON file — mod identities by
SHA-1, manual links, short-lived API responses and the instances it has seen —
so a second run makes far fewer requests.

```console
--8<-- "docs/examples/cache-info.txt"
```

| Command | Effect |
| --- | --- |
| `modharbor cache prune` | drop expired API responses, and jars in the jar cache no instance uses |
| `modharbor cache forget <sha1>` | forget one identity, so the jar is identified again |
| `modharbor cache clear` | delete the state file and start over; this also forgets manual links (the jar cache is left alone) |

With `--offline` every command uses only this cache and makes no requests.

## The jar cache

Every jar modharbor downloads — through `add`, `update`, `migrate`, `import`
or `sync` — is verified and then kept once in a content-addressed cache, named
by its SHA-512:

```text
~/.local/share/modharbor/jars/<first two hex digits>/<sha512>
```

(the data directory: `$XDG_DATA_HOME/modharbor/jars` when set,
`%USERPROFILE%\AppData\Local\modharbor\jars` on Windows).

Installing a jar the cache already holds makes no request at all. The jar is
**hard-linked** from the cache into `mods/`, so ten instances with the same
Sodium share one copy on disk; when the cache and the instance are on
different drives, or the filesystem has no hard links, it is copied instead.
That makes a second migration of the same pack nearly instant, and lets
`sync` and `import` restore jars they have seen before with `--offline`.
(`migrate` and `update` still need Modrinth to decide *which* build to
install; only the download is served from the cache.)

Safety rules:

- An entry is re-hashed every time it is served. One whose bytes no longer
  match its name is deleted and downloaded again, never installed.
- modharbor never writes into a jar in place: every install, replacement and
  restore writes a temporary file and renames it over the old one. Because a
  hard-linked jar shares its bytes with the cache, **do not edit jars in
  `mods/` in place** with other tools; delete or replace the file instead.
- A failed download never leaves a broken jar behind, cached or installed.

`modharbor cache info` shows how many jars the cache holds and their size.
`modharbor cache prune` removes the jars no instance uses: a jar is kept while
any known instance has it in `mods/` or pins it in its
[`modharbor.lock`](lockfile.md). Add `--dry-run` to see what would go.

To turn the cache off, run `modharbor config set disableJarCache true`.
Nothing is stored or linked from then on; `cache info` and `cache prune` still
work on what it already holds.
