---
hide:
  - navigation
---

# modharbor

**Keep your Minecraft mods up to date, consistent and recoverable — from the command line.**

modharbor looks at the mods you already have, works out exactly which Modrinth
project and version each jar is (by its SHA-1, not by guessing from the file
name), and then tells you what is outdated, what is broken and what is missing.
It updates them, moves them to a new Minecraft version, and keeps a snapshot of
everything it replaces so one command puts things back.

It works with the folders the **official launcher** and **TLauncher** create
(`.minecraft/mods` or `.minecraft/versions/<id>/mods`), with the instances of
**Prism Launcher**, **MultiMC**, the **Modrinth App**, the **CurseForge app**
and **ATLauncher**, and with any folder that has a `mods` folder in it. One
static binary for Windows, macOS and Linux.

```console
--8<-- "docs/examples/outdated.txt"
```

## What it does

<div class="grid cards" markdown>

- **Update safely** — `modharbor update` installs only builds made for *your*
  Minecraft version and loader, verifies every download, and refuses a build
  that needs a newer loader than you have.
- **Undo anything** — every change first moves the old jars into a snapshot;
  `modharbor rollback` restores them.
- **Diagnose** — `modharbor doctor` finds duplicate mods, missing or
  mismatched dependencies and mods built for another Minecraft version.
- **Upgrade Minecraft** — `modharbor migrate 1.21.1 1.21.4` rebuilds your
  mod list for the new version, picking builds that fit each other.
- **Share** — export an instance as a Modrinth `.mrpack`, import one back.
- **Script it** — every command takes `--json` and `--dry-run`.

</div>

## Get started

1. [Install modharbor](install.md) — a zip for Windows, tarballs, deb/rpm, or `go install`.
2. Follow the [quick start](quickstart.md) — update the mods of an existing
   launcher profile in five commands.
3. Read [concepts](concepts.md) when you want to know how instances,
   channels and backups work.

The [command reference](reference/commands/index.md) lists every command and
flag; it is generated from the binary's own help, so it never drifts.
