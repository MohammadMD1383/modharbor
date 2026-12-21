# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2026-12-21

### Breaking

- **`--json` output is versioned** (#20). Every payload now starts with
  `"schemaVersion": 1`, and three payloads that were not objects changed
  shape so they can carry it:
  - `instances --json` prints `{"instances": [...]}` instead of a bare array.
  - `deps --json` prints `{"instance": ..., "dependencies": [...]}` instead of
    a bare array.
  - `config set --json` prints `{"key": ..., "value": ...}` instead of
    `{"<key>": "<value>"}`.

  From this release on, removing or renaming a field, or changing its type
  or meaning, bumps `schemaVersion` and is listed under "Breaking"; new
  fields may appear in any release.

### Added

- **Mod sets resolved together** (#11). `migrate`, `update` and `add` now
  choose builds that work with each other, not just the newest build of each
  mod. Each build's declared dependency ranges (`depends` in
  fabric.mod.json, quilt.mod.json or mods.toml, and Modrinth `required`) and
  known conflicts (`breaks`, NeoForge `type="incompatible"`, Modrinth
  `incompatible`) must hold. A mod whose newest build would not load next to
  the others is held back to an older one, and previews and `--dry-run` say
  why (e.g. "Iris 1.11.4 needs sodium 0.9.x, but no Sodium build for MC 26.1
  matches"). When nothing fits, the mod is skipped or kept with that
  explanation. To read those ranges, `update` and the `migrate` preview now
  download candidate jars into a temporary folder; `mods/` is still untouched
  until you confirm.
- **Known-conflict detection** (#19). `doctor` reports installed mods that
  declare they cannot run together (an error) or conflict (a warning), with
  the declared range, where it came from, and a suggested fix. `add` warns
  and asks before installing a mod that conflicts with what is installed or
  planned, and `migrate` asks before applying a plan that still has one. The
  `--json` output of `doctor`, `add`, `migrate`, `update` and `upgrade`
  includes the conflicts.
- **JSON output reference** (#20): `docs/json.md` documents every payload
  field by field, and each has a JSON Schema (draft 2020-12) published with
  the docs under `schemas/`. Both are generated from the code that prints the
  payloads, and the test suite validates real command output against them.

- **`modharbor upgrade <instance> --to <version>`** (#14). Moves an instance
  to a new Minecraft version in one confirmed step: checks which mods have
  builds for the target ("21/25 mods are ready for 26.4; waiting on Mod Menu,
  voxy"), finds the target instance or creates it next to the old one,
  migrates the mods (and configs with `--with-configs`), then runs `doctor`
  on the result. Fabric and Quilt instances are created from the loaders'
  official metadata services, for the `versions/<id>` layout (with an entry in
  `launcher_profiles.json` when it exists) and for Prism/MultiMC; for Forge,
  NeoForge and other launchers the exact launcher steps are printed, and
  `--into` uses an instance you made. `--check` only reports readiness and
  exits 1 while anything is blocked. The old instance is never modified.
- **More launchers** (#13). Prism Launcher, MultiMC, Modrinth App, CurseForge
  app and ATLauncher instances are recognised: the Minecraft version and
  loader are read from `mmc-pack.json`, `profile.json`,
  `minecraftinstance.json` or `instance.json`, and installed launchers are
  found in their default locations on Windows, macOS and Linux.
  `modharbor instances` lists them next to `versions/<id>` instances; an id
  that is already taken is shown as `prism:<name>` (or `modrinth:`,
  `curseforge:`, `atlauncher:`). `-i <path>` accepts any folder containing
  `mods/`, with `--mc-version` / `--loader` filling in what it does not
  declare. The new `instanceRoots` setting (and `MODHARBOR_INSTANCE_ROOTS`)
  adds portable installs and other instance folders.
- **Lockfile and `sync`** (#12). `modharbor lock` writes `modharbor.lock` next
  to `mods/`, pinning each jar's file, project, version, SHA-1, SHA-512, size
  and download URL; jars with no upstream match are recorded as `local`.
  `modharbor sync` makes `mods/` match the lock exactly: it downloads missing
  jars, backs up extra and mismatched jars into a snapshot `rollback` can
  undo, and checks every hash, with `--dry-run`, `--yes` and `--json`.
  `update`, `add`, `remove`, `migrate` and `upgrade` keep an existing lock up
  to date.
- **Content-addressed jar cache** (#16). Every verified download is kept once
  under `<data dir>/jars`, keyed by SHA-512, and installs hard-link from it
  (copying across filesystems). Repeat migrations, imports and syncs skip the
  download, and `--offline` can install jars it has seen before. Entries are
  re-verified on every use. `cache info` shows its size, `cache prune` also
  removes jars no instance uses or pins (with `--dry-run`), and
  `config set disableJarCache true` turns it off.
- **Client/server awareness** (#15). Each mod's side comes from its Modrinth
  project (`client_side`/`server_side`, fetched in one batched request and
  cached), falling back to the jar's own `environment` (Fabric),
  `minecraft.environment` (Quilt) or `displayTest`/`clientSideOnly`
  (Forge/NeoForge). `migrate --side server|client` and
  `export --side server|client` leave out mods that do not run there and list
  them; exported `.mrpack` files carry accurate `env` values; `list` shows a
  SIDE column and includes `side` in `--json`.
- **Interactive picker** (#17) for `update`, `add` and `remove`: arrow keys or
  j/k, space to toggle, a/n for all/none, type to filter, enter to accept, esc
  to cancel. `modharbor add` with no arguments searches Modrinth and installs
  what you pick; an ambiguous `add` name lists the matching projects;
  `modharbor remove` with no arguments lets you pick installed mods. Falls back
  to the numbered prompt without a capable terminal (or with `TERM=dumb` or
  `MODHARBOR_NO_PICKER=1`).
- **Dynamic shell completion** (#17) for instance ids, installed mods
  (`remove`, `link`, `unlink`), Modrinth slugs (`add`, `info`, `link`; cached,
  honours `--offline`) and `--loader` / `--channel` values.
- **Update notifications** (#18). `watch --notify` posts a desktop
  notification (libnotify on Linux, Notification Center on macOS, a toast on
  Windows) when a check finds new updates; `watch --webhook <url>` (or
  `config set notify.webhook`) posts them to Discord, ntfy or any URL as JSON.
  `watch --once` runs a single check for cron and other schedulers, and the
  last result is remembered per instance so a notification is not repeated.
  `modharbor schedule install|remove|status` registers a periodic check as a
  systemd user timer (or prints a crontab line), a launchd agent or a Task
  Scheduler task, with `--dry-run` to preview.
- `search --page` / `-p` (#33).

### Changed

- `update` no longer answers to `upgrade`, which is now its own command. `up`
  still works.
- `--offline` now refuses to download jars the cache does not have, in `add`,
  `update`, `migrate`, `import` and `sync`; before, it did not block downloads.

### Fixed

- **`update` installed nothing after you picked mods** (#32). The selection
  was passed to the apply pass as Modrinth project ids, but `--include` and
  `--exclude` only compared jar mod ids, names and file names, so every
  selected mod was filtered out and the run ended with "nothing changed".
  Filters now run after identification and also match the project id, slug,
  title and jar file name.
- **Typing numbers in the `update` selection deselected them** (#32). All
  updates start selected, and the numbers you typed toggled them, so typing
  `1,2,3,4` chose nothing. Numbers and ranges (`1,3`, `2-4`) now choose
  exactly those mods, `-n` drops one from the default selection, `all` and
  `none` work, and an invalid answer asks again. The menu no longer shows the
  installed version twice.
- **`search` said "39 results" but showed 20** (#33). The footer now reads
  `1–20 of 39 results` and points to the next page; `--page` / `-p` was
  added, and `--limit` is checked against Modrinth's maximum of 100.
- Mod names containing emoji or CJK characters (such as `Jade 🔍`) no longer
  push the rest of their table row out of alignment.
- `doctor` no longer prints "0 warning(s), no errors" when it has only notes.
- Real `quilt.mod.json` files (with a `quilt_loader` object) are read; only an
  older flat layout was understood before. NeoForge's
  `META-INF/neoforge.mods.toml` is read too.
- A Forge/NeoForge dependency with an `ordering` key was treated as optional,
  so `doctor` and `deps` missed required dependencies that were absent.
- **An installed pre-release was reported as "no build for MC x"** (seen in
  #32: Mod Menu 22.0.0-rc.1 on 26.4). When the jar you have is itself a beta
  or alpha build for the instance's game version, `outdated`, `update` and
  `doctor` now follow that mod's pre-release channel: it counts as current,
  and newer pre-releases (rc.1 → rc.3) are offered, with a note saying so.

## [0.4.0] - 2026-12-16

### Added

- **`modharbor self-update`.** Downloads a GitHub release of modharbor for
  the current OS and architecture, verifies its SHA-256 against
  `checksums.txt`, and replaces the running binary atomically while keeping
  its permissions. `--check` reports whether a newer release exists (exit 0
  when up to date, 1 when one is available), `--version vX.Y.Z` installs a
  specific release, `--yes` skips the confirmation, and `--json` is
  supported. Development builds require `--version`. Binaries managed by
  Homebrew, Scoop, pacman/AUR or `go install` are left alone and the
  matching upgrade command is printed, unless `--force` is given.
  `GITHUB_TOKEN` is used when set.

- **Live progress for long commands.** A single line on stderr shows the
  phase (`identifying`, `planning`, `checking`, `downloading`,
  `installing`, `resolving`, `importing`), a bar with mods done out of the
  total, and the current mod. Downloads also show bytes, and speed and ETA
  when the file size is known. It is used by `migrate`, `update`, `add`
  (including dependencies), `import`, and the identifying and planning
  passes of `outdated`, `doctor`, `list`, `scan`, `deps` and `watch`. It is
  hidden when stderr is not a terminal, with `--quiet`, `--json` or
  `--no-color`, and in CI.

### Fixed

- **A private mod could be identified as an unrelated Modrinth project with
  the same name.** A locally built `moretools-1.3.0+26.4.jar` (mod id
  `more-tools`) was matched to "More Tools (Polymer)" through the slug
  `more-tools`, and `doctor` warned that "More Tools (Polymer) has no build
  for MC 26.4". Slug, name and file-name matches are now accepted only with
  positive evidence: a published file with the same name and size, the same
  version with a matching size, or the same mod id inside a published jar.
  Target jars indexed by `migrate` are now resolved with their size, and
  cached heuristic matches from older versions are resolved again and dropped
  when they no longer hold. Unidentified jars are treated as local mods and
  are never updated on the strength of an uncorroborated match.

- **`migrate` looked frozen on "planning" in a terminal, and the
  "Apply these changes?" question was invisible.** The planning spinner was
  started as soon as the progress callback was created, and it was only ever
  stopped by that callback, which the engine never calls. The spinner built
  for the command's options therefore kept redrawing its line over the
  question while `migrate` waited for an answer. Each pass now owns its
  progress line and always clears it before returning, including when the
  run finds no mods, fails, or the question is answered "no".
- **`update` had the same leak.** Its planning spinner kept animating over
  the selection menu and the final summary; it is cleared the same way.

## [0.3.0] - 2026-12-12

### Added

- **Documentation site** at <https://mohammadmd1383.github.io/modharbor/>:
  installation, quick start for the official launcher and TLauncher, concepts,
  configuration, migrating, modpacks, troubleshooting, and a command reference
  generated from the binary's help (`go generate ./internal/cli`, `make docs`).
  Every example is real output, regenerated by `scripts/docs-examples.sh`.
- **The shared `.minecraft/mods` folder is an instance.** The official launcher
  and TLauncher put mods there unless a profile has its own game directory;
  modharbor now lists it as `.minecraft` and takes its Minecraft version and
  loader from the most recently played modded profile in
  `launcher_profiles.json`.
- **`--mc-version` global flag** for instances that do not declare their
  Minecraft version. Commands that pick builds now refuse to guess and say so,
  instead of offering builds for whatever version is newest.
- **`migrate` and `update` respect dependency ranges.** A build whose declared
  Fabric Loader range the instance does not meet is held back to the newest
  build that fits; mod-to-mod ranges are reconciled by choosing builds that
  agree, or reported as a warning.
- **`add` never installs a build the loader cannot run.** Each jar is checked
  before it is installed; older builds are tried and the reason is shown, and
  `add` refuses when none fits. (On Fabric Loader 0.16, the newest Zoomify,
  YACL and Fabric Language Kotlin builds for 1.21.1 all need a newer loader.)
- `import` refuses a pack made for another Minecraft version or loader;
  `--force` overrides.
- `search` shows each project's slug, ready for `add`.
- `info` says whether the current instance has builds of the project.

### Fixed

- **Windows: `%APPDATA%\.minecraft` is found automatically.** Detection only
  looked under the home directory, so Windows users had to pass `--minecraft`.
- **Instances installed by the Fabric installer** (`fabric-loader-X-MC` ids,
  `inheritsFrom`, intermediary/NeoForge libraries) now report their Minecraft
  version instead of "unknown".
- **`search` with `--mc-version`, `--loader` or `--sort` failed with HTTP 400**
  because the facets and `index` were sent in the wrong shape.
- An ambiguous instance reference (`1.21` matching two instances) is now an
  error listing the candidates, instead of silently using the first.
- `add <mod> <instance>` with a partial instance name works.
- `link` and `unlink` read their arguments in the documented order.
- `cache forget <sha1>` could not be invoked.
- `doctor` reported false Minecraft-version errors for mods whose `mods.toml`
  quotes its table names (YACL); its fix hint for loader ranges is accurate.
- `info` listed release candidates and snapshots as supported versions.
- Wording and layout: `migrate` summary after a real run, `update` hints,
  "no instance matches" hint, aligned columns, examples in `--help` keep their
  indentation, no doubled blank lines in `doctor` and `update`.

### Changed

- `migrate --version-channel` is deprecated; use `--channel`.
- CI test jobs time out after 20 minutes instead of hanging.

## [0.2.0] - 2026-12-11

### Security

- **Zip-slip in `.mrpack` import is closed.** Manifest paths and archive
  override entries are validated (no `..`, absolute paths, drive letters or
  Windows backslash tricks), and pack downloads are only fetched over https
  from Modrinth's CDN, GitHub and GitLab (loopback allowed for tests/mirrors).

### Added

- **Dependency version ranges are checked.** `deps` shows the installed
  version and marks out-of-range dependencies; `doctor` reports
  "X needs a different version of Y" (e.g. Iris wanting Sodium 0.9.x next to
  0.8.9). Fabric/Quilt predicates and Forge Maven ranges are understood;
  anything unparseable is never reported as a mismatch.
- **Quilt instances use Fabric builds** when a project publishes no Quilt
  build, since Quilt loads Fabric mods.
- `remove --json`, `remove --purge`.

- **`import` now reports download progress.** Each jar pulled from a `.mrpack`
  drives the same stderr progress bar other downloads use, labelled by file
  name. Silent under `--json`/`--quiet`, and skipped files open no bar.
  Pinned by `internal/mrpack/progress_test.go` (per-file tracking, byte
  counts, `Done` on checksum mismatch, silence for skips and nil hooks).
- **`--loader` is now a global flag.** `modharbor outdated --loader forge`
  (and every other instance-taking command, plus `migrate` for its target)
  assumes that loader when the instance declares none, instead of silently
  falling back to `fabric`. Useful for a modded folder with no version JSON.
  `search --loader` keeps working: its old per-command flag is now this same
  global one.
- **`.goreleaser.yaml` is now validated on every PR.** A new
  `release-config` job in `ci.yml` runs `goreleaser check`, which validates the
  release config against goreleaser's own schema without building anything.
  Nothing else in CI ever read that file, so a typo in it previously sat
  unnoticed until somebody tagged and the release workflow failed.
- **`goreleaser check` also runs on the release gate itself**, so a bad config
  fails in the `build` job of `release.yml` instead of after the `release` job
  has already started creating a GitHub release.
- **`docs/install.md`**, documenting the real artifact matrix — which file name
  to download for each platform, what the `.deb`/`.rpm` install, how to verify
  `checksums.txt`, and which install paths modharbor does *not* provide.
- **`scan` now surfaces duplicate/shadowed mods.** A `doctor`-style warning
  per duplicate loader mod id at the end of the run, plus a `duplicates`
  array under `--json`, so the common case needs no separate `doctor` run.
- **`add --json` now names the mods it installed.** The payload carries a
  `mods` array (`name`, `version`, `file`, digests, `url`, `size`) alongside
  the `installed`/`skipped` counts; an empty plan encodes as `[]`, not `null`.

### Changed

- **`remove` is safe by default.** Names must match exactly one jar (no prefix
  guessing; ambiguous names list the candidates), removed jars are moved to
  `mods/.modharbor-backup/removed/` (use `--purge` to delete), and without a
  terminal `--yes` is required. `--keep-files` is now a hidden no-op.
- **The version is real.** `go install ...@vX.Y.Z` builds report that version
  (from the module build info) instead of a hard-coded 0.1.0, and every request
  sends `User-Agent: modharbor/<version> (+repo URL)`.
- **CI gates releases**: `release.yml` reuses `ci.yml`, so a tag only publishes
  after tests pass on Linux, macOS and Windows plus lint.
- XDG_CONFIG_HOME / XDG_CACHE_HOME / XDG_DATA_HOME are honoured on every OS.

- **goreleaser is pinned to the `~> v2` line in both workflows**, replacing
  `version: latest`. A release should be built by a known goreleaser, not by
  whatever happens to be newest on the day the tag is pushed.
- **The `.deb`/`.rpm` packages now ship their documentation.**
  `LICENSE`, `README.md` and `CHANGELOG.md` are installed under
  `/usr/share/doc/modharbor/`, and the packages declare `license: MIT`. The
  comment claiming this was waiting on a README and a LICENSE was stale: both
  have been tracked in git for a while.
- **Archive file globs are exact filenames instead of `LICENSE*`-style
  patterns.** A wildcard silently tolerates a missing file, which is how an
  archive ends up shipping without its `LICENSE`; nfpm's `contents` are exact
  for the same reason, since nfpm hard-fails on a glob that matches nothing.

### Fixed

- **Downloads failed on Windows** (directory fsync returned "Access is
  denied"); CRLF checkouts also broke gofmt on Windows.
- **`rollback` archived unrelated mods** added after the snapshot; it now only
  displaces jars that clash with a restored one by name or mod id.
- **`migrate` preview wrote files** before the confirmation prompt; it is now
  a true dry run, and declining leaves the target untouched.
- **`add --no-deps` was inverted** and `add` ignored `--channel` when picking
  a build.
- **`update --dry-run` counted unchanged mods as updates** in its table.
- **Corrupt or non-zip jars** were name-matched to random projects; they are
  now reported as "not a readable jar" by `scan` and `doctor`.
- **A failed replacement download lost the old jar**; replace now downloads
  first and backs up, and `add` backs up a same-named jar it overwrites.
- **`remove l` removed Lithium** (prefix match), and slugs ending in `-mod`
  were mistaken for instance ids.
- **Exported `.mrpack` files violated the spec** by listing overrides in
  `files[]` without `downloads`.
- A missing Minecraft folder now explains itself instead of printing
  "stat …: no such file or directory".
- The `instances` table right-aligned the wrong column; a stray blank line
  before prompts; unmatched mods had an empty reason; dead code removed.

- **A config file that already existed kept whatever mode it had, so an API key
  could land in a world-readable file.** `SECURITY.md` promises `config.json` is
  written `0600` "because the document can hold a CurseForge or Modrinth API
  key", but `os.WriteFile` applies its perm only when it *creates* the file. A
  `0644` config — hand-created, restored from a backup, copied off another
  machine, or written by an older build — stayed `0644`, and the next
  `modharbor config set curseforge.apiKey …` wrote a credential into it.

  `config.Save` now tightens the mode *before* writing, rather than chmod-ing
  afterwards, so there is no window in which the key is briefly readable.
  Pinned by `TestSaveTightensAnExistingWorldReadableConfig`.
- **`--config` failed anywhere outside the XDG config directory.** `config.Save`
  created `Paths.ConfigDir`, but `Load` sets `Paths.ConfigFile` to the `--config`
  argument while leaving `ConfigDir` at its XDG default. So
  `modharbor --config /somewhere/else/my.json` failed with `no such file or
  directory` unless that directory already existed. `Save` now creates the
  parent of the file it actually writes. Pinned by
  `TestSaveCreatesTheParentOfAnExplicitConfigPath`.
- **A rollback can no longer leave behind the one thing it cannot undo.** The
  archive a rollback writes — every jar that was in `mods/`, swept aside before
  the restore — is what makes the restore undoable, and it is named by
  `nextStamp`. On a same-second collision `nextStamp` disambiguates with a
  `-NNN` suffix, but `loadSnapshots` decided what was a restore point with a
  bare `time.Parse(rollbackLayout, name)`, which rejects any suffix. So in
  exactly the case `nextStamp`'s own comment describes — a rollback following an
  update inside the same second — the archive was invisible to `--list` and
  unreachable by `--to`. The promise printed to the user ("the restore is
  undoable") was false.

  Snapshot names are now parsed by `isRestorePoint`, which strips an optional
  numeric suffix before applying the layout. The suffix stays *after* the
  trailing `Z`, which is what keeps the reverse string compare in
  `loadSnapshots` chronological: `-001` is a greater name, so the later
  snapshot still sorts first. Pinned by
  `internal/cli/rollback_test.go`, which drives the whole
  write-then-list round trip.
- **`rollback --list --json` no longer changes the type of `.snapshots`
  depending on whether anything is in it.** With snapshots present the payload
  carries an array of objects; with none it fell through to `renderNoSnapshots`,
  whose `rollbackJSON` reports the same key as a *count*. A consumer doing
  `.snapshots[]` therefore failed on precisely the instances that had nothing
  to restore. The list form now keeps its own shape and emits `[]`.
- **`rollback --list` now prints how many snapshots there are.** The summary
  line interpolated `plural(...)`, which returns the *word* and not the phrase,
  so the count was never printed: it read `snapshots, 58 B`. Every other call
  site pairs it with the number explicitly.
- **Mods whose Modrinth version number puts the game version first are no
  longer reported unmatched.** A CurseForge-mirror jar declares the bare mod
  version (`3.7.1`) where Modrinth publishes the same build decorated
  (`mc26.2-3.7.1`) — a very common Modrinth convention. Such a name match
  scores below the slug threshold, so `versionPlausible` was the deciding gate,
  and it compared against `numericCore`, which returns the *leading* dotted run
  of a version string. For an mc-first number that is the Minecraft release
  rather than the mod's own version, so the gate answered "no" every time and
  the mod fell out of migration entirely — the exact failure the fuzzy chain
  exists to prevent, since hash lookup cannot reach a mirror.

  `versionPlausible` now tests containment in both directions, keeping the
  numeric-core fallback for re-ordered decorations. Its doc comment already
  claimed containment was the right test; the code never did it.
  `versionCorroborated` and `sizeTolerance` are untouched and
  `collide_test.go` still passes. Pinned by
  `internal/resolver/helpers_test.go`, which also covers the resolver's
  orchestration and helper surface (`ResolveAll`, `ForInstance`, the version
  cache, `latestFor`, `persist` gating) — `internal/resolver` 58.8% → 85.0%.
- **Tables and panels no longer draw a box that does not close.** Four layout
  defects in `internal/ui/table.go`, all of which produced a visibly ragged
  right edge rather than an error:

  - A table's horizontal rules were one cell wider than the rows under them.
    `totalWidth` added a two-space gutter for every column, but cells are
    joined by a gutter *between* each pair, so n columns have n−1 of them.
  - When a table was wider than the terminal, the rules were drawn at the
    *unshrunk* width while the rows were correctly squeezed to fit — a
    189-cell rule over a 60-cell body on a 100-column terminal. One unbroken
    run of box-drawing characters has no break opportunity in it, so the rule
    was the part that wrapped.
  - Every titled panel's top edge was 2–3 cells wider than its body. The rule
    beside the label was sized from the title rather than from the label it
    actually draws, and the two disagreed by the label's own padding spaces.
  - A panel title longer than the terminal was never truncated, so the box was
    pushed up to 448 cells wide and `strings.Repeat` was asked for a negative
    count of the rule.

  Also: the header row is now trimmed like a body row, so no line of a table
  ends in padding, and the dead `shrinkWeights` is gone — unexported,
  unreferenced, and its comment described behaviour it did not have. All four
  fixes are pinned by `internal/ui/table_test.go`, which covers `table.go` at
  100% (`internal/ui` 31.2% → 60.1%).
- **Status messages with no arguments are no longer run through `Sprintf`.**
  `ui.Success`/`Failure`/`Warn`/`Info`/`Note` share one formatter that called
  `fmt.Sprintf(format, a...)` unconditionally, so a message passed as data with
  a literal percent in it had its tail replaced by a verb error:

  ```
  ui.Info("shards 95% done")   ->  • shards 95%!d(MISSING)one
  ```

  With no arguments the message is now returned verbatim; with arguments the
  behaviour is unchanged, so every existing call site is unaffected. No current
  message contains a stray `%`, so this changes no released output — it closes
  a trap for the next one that does. Pinned by
  `internal/ui/output_test.go`.
- **An explicit `--color` is no longer silently ignored.** `ui.InitColor`
  treated `explicit` as "the user wants colour" only when `--quiet` was *also*
  set; without `--quiet` it resolved to colour off. The two switch arms were
  swapped, so the one path that was supposed to guarantee colour produced grey
  text instead. No released behaviour changes — the CLI never passes
  `explicit`, it calls `ui.SetColorEnabled` for `--color`/`--no-color` directly
  — but the exported function contradicted its own documentation. Pinned by
  `internal/ui/color_test.go`, which covers the whole
  `quiet` × `explicit` × auto-detected matrix.
- **`release.yml` no longer re-uploads the release assets.** goreleaser already
  creates the GitHub release *and* uploads every one of its artifacts to it —
  the six archives, the four linux packages and `checksums.txt`. The extra
  `softprops/action-gh-release` step pointed at those same paths, so it could
  only ever re-upload files that already existed on the release, which GitHub
  rejects. The first tagged release would have ended with a published release
  and a red workflow run.
- **Removed the stale `README.md` install-section note.** Windows release
  artifacts are `.zip` while every other platform is `.tar.gz`, and the README
  already says so (`tar.gz` (`zip` on windows)); the `Known issues` entry
  predated that fix.
- **Durable installs: fsync the file and the containing directory.** `mrpack`
  (`downloadInto`, `writeOverride`, `copyFile`, `Save`), `migrate`
  (`downloadTo`, `copyFile`), `cli` (`fetchFile`) and `store` (`Save`)
  now fsync the temp file before rename and the
  destination directory after it, so a crash right after a passing digest
  cannot leave a jar missing or zero-length.
- **Failed `.mrpack` downloads now name the file.** A `resolveURL` failure is
  wrapped with the entry's file name, the same way `downloadInto` errors
  already were, instead of reporting a bare version with no indication which
  of thirty mods it referred to.
- **Removed the unreachable `overrideHint`.** `resolveURL` only ever sees
  `mods/` entries, never overrides, so the override branch could never print;
  the error no longer carries its `%s`.

## [0.1.0] - 2026-10-02

First public release. modharbor identifies the mods in an instance, finds the
newest build compatible with a target Minecraft version and loader, verifies
the download, and installs it — with a dry-run plan, a backup of everything it
replaces, and a written reason for every mod it declines to move.

### Added

**Commands**

- `migrate <source> <target>` — the primary workflow. Identifies every jar in
  the source instance, resolves the newest build for the target's Minecraft
  version and loader, downloads, verifies, and installs. `--dry-run`,
  `--copy-unknown` (carry private/local jars verbatim), `--with-configs` (also
  copy `config`, `defaultconfigs`, `resourcepacks`, `shaderpacks`, never
  clobbering existing directories), `--allow-downgrade`, `--include`,
  `--exclude`, `--version-channel`, `--yes`, `--quiet-summary`.
- `update` — update an instance in place, interactive by default with a
  multi-select over available updates; `--all`, `--dry-run`, `--allow-downgrade`,
  `--include`, `--exclude`, `--yes`, `--quiet-summary`.
- `outdated` — list what has a newer build for this exact game version and
  loader.
- `scan` — identify every jar, show the method and confidence of each match.
  `--force` to re-resolve, `--all` to include unmatched rows inline.
- `list` (`ls`) — installed jars with resolved identity, version, size and mod
  id. `--known` hides unmatched jars, `--force` re-resolves.
- `add <project...>` — install by slug, project id or full Modrinth URL, with
  `required` dependencies followed recursively. `--channel`, `--no-deps`,
  `--dry-run`, `--yes`.
- `remove <mod...>` (`rm`, `uninstall`) — forgiving name/mod-id/file-name
  matching. `--keep-files` moves jars to `.modharbor-backup/removed/` instead
  of deleting them.
- `info <project>`, `search <query>` (`-n/--limit`, `--loader`, `--category`,
  `-s/--sort`) — Modrinth catalogue, filtered to the in-scope instance's game
  version and loader so results are installable as-is.
- `rollback [instance]` — restore the jars the last `migrate` or `update`
  replaced. `--list` enumerates snapshots with their sizes and ages, `--to
  <stamp>` selects a specific one (exact match, not prefix, so you get the one
  you can see), `--dry-run` plans, `--yes` skips the prompt. Restoring is itself
  undoable: the current `mods/` contents are swept into a fresh snapshot before
  anything is put back, so an interrupted rollback still leaves every jar
  somewhere findable and a rollback can be rolled back. The `removed/` and
  `duplicates/` buckets are deliberately not restore points — those jars were
  removed on request — and the command says so rather than looking empty.
- `export <dir> [instance]` — write an instance as a Modrinth `.mrpack`. Each
  jar is identified by SHA-1 *only*; a resolved mod is referenced by CDN URL and
  pinned to the exact installed version, and an unresolved one is embedded under
  `overrides/` with its real digests, so the pack always round-trips. Config,
  resourcepack and shaderpack directories are packaged too
  (`--include-overrides`), staged through a scratch directory that is removed
  afterwards. `--offline` is refused rather than silently turning every mod
  into an override. `--name` overrides the pack name.
- `import <file.mrpack> [instance]` — install a `.mrpack`. The pack's own
  `downloads` list is preferred because it needs no network and survives the
  upstream project being deleted; only packs without one spend a request, and
  then in a single batched call. Every file is verified against the manifest's
  `sha1` before it is renamed into place, a digest already present is skipped so
  re-running is cheap, and `overrides/` is extracted to the instance root
  without clobbering a file that already matches. `--no-overrides`, `--dry-run`,
  `--yes`.
- `link` / `unlink` (`unpin`) — pin a jar to a project by hand. Manual links are
  authoritative: automatic resolution never overwrites them.
- `doctor` — the checks that actually cause Minecraft to fail to start with
  mods: unsupported game version, missing required dependency, two jars
  providing the same mod id, a jar left over from another Minecraft release,
  and no detectable loader with mods installed. `--fix` moves duplicate jars
  into `.modharbor-backup/duplicates/` rather than deleting them. Exits 1 when
  errors are found.
- `deps` — declared dependencies read from each jar's own metadata, so it works
  offline. `--missing` shows only unsatisfied references.
- `cache` (`state`) — `info`, `path`, `clear`, `prune`, `forget <sha1>`.
- `instances` (`profiles`), `config` (`list`, `get`, `set`, `path`),
  `completion <shell>`, `version`.

**Identification**

- A four-strategy chain, strongest first, each tagged with a confidence:
  `hash` (SHA-1 → `GET /v2/version_file/{sha1}`, 1.00), `curseforge-id` (the
  project id the launcher recorded, 0.95), `slug` (mod id / display name probed
  against Modrinth slugs, 0.90), and `name` (search ranked by similarity,
  0.60–0.90). The chain exists because launchers frequently install the
  CurseForge mirror of a mod: the bytes differ, so the hash lookup 404s even
  though the mod is on Modrinth.
- Corroboration of every fuzzy match: a hard loader veto (a jar declaring Fabric
  cannot be a Forge-only project), version agreement on the normalised string or
  its leading dotted-numeric core, and a file-size tolerance of 2× when a
  same-version build exists. Without this a private "More Tools" 1.0.0 jar
  matches an unrelated published "More Tools (Polymer)" 1.0.0 and migration
  installs a stranger's mod.
- Camel-case-aware slug derivation, so `YetAnotherConfigLib`, `libIPN` and
  `WorldEditCUI` become `yet-another-config-lib`, `libipn` and
  `world-edit-cui` without shredding acronyms.
- Resolutions are cached by SHA-1 in `state.json`. Results below 0.80
  confidence are deliberately **not** cached, so a weak match is re-checked when
  more context exists.
- `link` writes a `manual` resolution that short-circuits the chain.

**Safety**

- Every download is streamed to a temporary file in the destination directory
  and renamed into `mods/` only after its SHA-512 matches. A failed or truncated
  download never leaves a broken jar where the loader would try to read it.
  Renaming also falls back to copy-then-remove when a backup crosses a
  filesystem boundary.
- Replaced jars are moved to `<mods>/.modharbor-backup/<UTC timestamp>/`
  before anything is installed, so an interrupted migration is recoverable —
  and `rollback` puts them back without a manual `mv`.
- `install` and `copy` actions are applied concurrently and only then are
  replacements applied, one at a time, so a failure can never remove a mod
  before its replacement is on disk.
- Duplicate jars are collapsed by `dedupeByProject`, which keeps the newest
  source version, reports the rest with the file that would have been
  overwritten, and never drops them silently. Two copies of Fabric API in one
  folder is the canonical case.
- `--dry-run` on every mutating command; every prompt is gated on
  `ui.IsInteractive()`; `--json` never prompts.

**Discovery and metadata**

- Instance discovery from the vanilla `<root>/versions/<id>/` layout, with
  loader detection from the version JSON's libraries (`net.fabricmc:fabric-loader`,
  `org.quiltmc:quilt-loader`, `neoforged`, `net.minecraftforge`) and `mainClass`
  as a fallback.
- Minecraft version resolution from the version JSON arguments, then launcher
  sidecars (`TLauncherAdditional.json`, `mmc-pack.json`, `instance.cfg`,
  `ATLauncher.cfg`), then the version id — so instances named
  `26.3-fabric-mod` are understood rather than guessed at.
- `instance.ParseTLauncherMods` reads the per-mod CurseForge project ids and
  launcher's own SHA-1 out of `TLauncherAdditional.json`, which is what makes
  strategy 2 possible.
- Jar metadata reading for `fabric.mod.json`, `quilt.mod.json`,
  `META-INF/mods.toml` and legacy `mcmod.info`, including NeoForge's two-level
  `[dependencies.<modid>.<id>]` form and `breaks` mapped to conflicts.
- Mods bundled *inside* another mod's jar (`jars/`, `META-INF/jars/`) are read
  and counted as installed, with a 64 MiB cap per nested entry. Without this,
  Sodium's bundled Fabric API modules and Mod Menu's screen APIs are reported
  as a long list of phantom missing dependencies.
- `GuessModIDFromFileName` handles launcher junk in jar names: percent-escapes
  (`sodium-fabric-0.9.2%2Bmc26.2.jar`) are decoded, and loader/version noise
  tokens (`fabric`, `forge`, `mc`, `shaded`, …) are stripped without eating
  legitimate id parts like `fabric-api` or `libipn`.

**Providers**

- Modrinth API v2 client: hash lookup, project, version listing, search with
  facets, batched version fetch, and CDN URL resolution from the `/data/<hash>`
  mirror path.
- Optional CurseForge API v1 client. Without a key the client refuses to make
  requests rather than failing with confusing 403s, and modharbor is fully
  functional via Modrinth; CurseForge-only mods are reported as such instead of
  being probed with a numeric id Modrinth will never answer.
- Every provider request retries with exponential backoff and honours
  `Retry-After` on 429, and responses are cached in memory for the run.

**Configuration**

- `$XDG_CONFIG_HOME/modharbor/config.json`, written with mode `0600` because it
  can hold API keys. `config list` prints the effective settings.
- `$XDG_DATA_HOME/modharbor/state.json` for cached identities, API responses and
  instance records. Written atomically via temp file plus rename.
- Global flags: `--config`, `--minecraft`, `--instance/-i`, `--json`,
  `--no-color`, `--color`, `--quiet/-q`, `--verbose/-v`, `--offline`,
  `--channel`.

### Changed

- **`version_type` is filtered client-side, not server-side.** Modrinth's
  `version_type` query parameter accepts only a single value, so asking for
  `beta` would also exclude releases, and asking the server to filter would
  hide exactly the pre-release builds a user needs to be told about. The
  parameter is no longer sent; `FilterByChannel` and `TypeRank` filter and rank
  client-side, so a `beta` channel means "releases and betas, newest first,
  releases winning ties".
- Skip reasons are specific rather than a blanket "no compatible version":
  `only a pre-release build exists for MC 26.3 — retry with --channel beta`,
  `only an experimental build exists for MC 26.3 — retry with --channel alpha`,
  `not published on Modrinth`, `this mod does not support forge`,
  `no fabric build for MC 26.3`, `published on CurseForge only; install it from
  the CurseForge app or launcher`.
- A hash match whose version does not support the instance's Minecraft version
  is still kept — it is useful for migration — but its confidence is lowered from
  1.00 to 0.95 so the flag is visible in `scan`.
- `outdated` and `doctor` derive their plan from one dry-run pass of the
  migration engine, so version selection has exactly one implementation.

### Fixed

- **Scalar `license` and `authors` in `fabric.mod.json`.** The spec allows
  `"license": "MIT"` as well as `"license": ["MIT", "Apache-2.0"]`, and
  `"authors"` as a bare string as well as an array of objects. A strict decoder
  rejected the singular forms, which made a perfectly good mod look
  unidentifiable and dropped it out of migration entirely. Both fields now use
  tolerant unmarshalers (`flexStringList`, `flexAuthors`) that also accept
  string→object forms, and the `authors` hook lives on the slice type rather
  than its element — `encoding/json` rejects a scalar before it ever reaches an
  element unmarshaler.
- **Unexpected types elsewhere in `fabric.mod.json` no longer cost a mod its
  identity.** If the full decode fails, `parseFabricMinimal` reads only the
  scalar fields needed for identification (`id`, `name`, `version`,
  `description`) and recovers dependencies best-effort.
- **NeoForge's two-level dependency form** (`[dependencies.worldedit.incompatible]`)
  was being read as a plain dependency. It is now mapped to conflicts, and
  `mandatory = false` maps to recommendations.
- **Duplicate jars were both being carried across.** Two copies of the same
  project resolved to the same destination file name; `dedupeByProject` now
  keeps the newest source version and reports the rest.
- **Percent-escapes in launcher-downloaded jar names.** `%2B` and `%20` are
  decoded before a mod id is guessed, so
  `sodium-fabric-0.9.2%2Bmc26.2.jar` identifies as `sodium`.
- **A corrupt `state.json` blocked every command.** It is now moved aside to
  `state.json.corrupt` and a fresh document is started, because a bad cache
  must never be a hard failure.
- **Metadata reads are size-capped** (4 MiB per descriptor entry, 64 MiB per
  nested jar) so a hostile or malformed archive cannot exhaust memory.

[Unreleased]: https://github.com/MohammadMD1383/modharbor/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/MohammadMD1383/modharbor/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/MohammadMD1383/modharbor/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/MohammadMD1383/modharbor/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/MohammadMD1383/modharbor/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/MohammadMD1383/modharbor/releases/tag/v0.1.0