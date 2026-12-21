# Quick start

This walks through the everyday loop on a real Fabric 1.21.1 profile: see what
modharbor found, check for updates, apply them, and undo if something breaks.
Every block below is real output.

## 1. Find your instance

An *instance* is one mods folder plus the Minecraft version and loader it
belongs to. modharbor finds your Minecraft directory on its own
(`%APPDATA%\.minecraft` on Windows, `~/Library/Application Support/minecraft`
on macOS, `~/.minecraft` on Linux) and lists what it sees:

```console
--8<-- "docs/examples/instances.txt"
```

Three kinds of instance show up here, and modharbor handles them all:

=== "Shared folder (launcher default)"

    The official launcher and TLauncher put every profile's mods in
    `.minecraft/mods` unless you gave the profile its own game directory. That
    folder appears as the `.minecraft` instance. Its Minecraft version comes from
    the most recently played modded profile in `launcher_profiles.json`.

    ```console
    modharbor outdated .minecraft
    ```

=== "One folder per version"

    With *separate game directories* (TLauncher's "use separate folders" option,
    or a profile whose game directory is `versions/<id>`), each version has its
    own `versions/<id>/mods`. Refer to it by its id, or any unique part of it:

    ```console
    modharbor outdated 1.21.1
    ```

=== "Other launchers"

    Prism Launcher, the Modrinth App, the CurseForge app and ATLauncher keep
    each instance in a folder of its own, with a manifest that names the
    Minecraft version and loader. Their instances are listed with the launcher
    beside them; refer to one by its folder name, or by its path:

    ```console
    modharbor outdated "Fabulously Optimized"
    ```

    A portable MultiMC or Prism is not found on its own; see
    [instances](concepts.md#instances) for how to add it.

If your Minecraft lives somewhere unusual, pass `--minecraft <dir>` (or set it
once with `modharbor config set minecraftDir <dir>`). To avoid typing the
instance every time:

```console
--8<-- "docs/examples/config-set.txt"
```

## 2. See what is installed

```console
--8<-- "docs/examples/list.txt"
```

Every jar was identified by its exact hash. `modharbor scan` shows how each one
was matched.

## 3. Check for updates

```console
--8<-- "docs/examples/outdated.txt"
```

## 4. Check for problems

```console
--8<-- "docs/examples/doctor-error.txt"
```

Iris 1.8.7 asks for Sodium 0.6, but 0.8 is installed — the updated Iris fixes it.

## 5. Update

Preview first, then apply. Without `--all`, modharbor asks which mods to
update: move with the arrow keys, `space` toggles a mod, `enter` applies and
`esc` cancels (see [choosing from a list](concepts.md#choosing-from-a-list)).

```console
--8<-- "docs/examples/update-all.txt"
```

```console
--8<-- "docs/examples/doctor-clean.txt"
```

## 6. Something broke? Roll back

The jars an update replaces go into a snapshot under
`mods/.modharbor-backup/`. List them, preview, restore:

```console
--8<-- "docs/examples/rollback-list.txt"
```

```console
--8<-- "docs/examples/rollback.txt"
```

The restore is itself undoable: the jars it displaced went into a new snapshot.

## Next steps

- Add mods: `modharbor search`, `modharbor info` and `modharbor add` — see the
  [command reference](reference/commands/modharbor_add.md). `modharbor add`
  on its own asks for a search and lets you pick from the results;
  `modharbor remove` on its own lets you pick installed mods to remove.
- Set up [shell completion](install.md#shell-completion): it completes
  instance ids, installed mods and Modrinth slugs, not just commands.
- New Minecraft release? [Migrate your mods](migrating.md).
- Learn [how it works](concepts.md).
