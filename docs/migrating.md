# Moving to a new Minecraft version

When a new Minecraft release comes out, the usual routine is: install the new
version with your loader, then rebuild the mod list by hand. `modharbor migrate`
does the second part, and `modharbor upgrade` does both.

## The one-command way: `upgrade`

```sh
modharbor upgrade 26.3-fabric-mod --to 26.4 --check     # can I upgrade yet?
modharbor upgrade 26.3-fabric-mod --to 26.4 --dry-run   # what exactly would happen
modharbor upgrade 26.3-fabric-mod --to 26.4             # do it
```

`upgrade` runs the whole routine below in one confirmed step:

1. **Readiness.** Every mod is checked for a build for the target version:
   `21/25 mods are ready for 26.4; waiting on Mod Menu, voxy`, with the reason
   for each blocker. `--check` stops here and exits 1 while anything is
   blocked, so it works from a script or a scheduled job.
2. **Target instance.** An existing instance running the target version with
   the same loader is used (pick one with `--into` if there are several).
   Otherwise modharbor creates one next to the old instance:
    - **Fabric and Quilt, `versions/<id>` layout** (official launcher,
      TLauncher): it writes `versions/<new id>/<new id>.json` from the loader's
      official metadata service (newest stable loader, or `--loader-version`)
      and, when `launcher_profiles.json` exists, adds an installation for it.
      Launch it once so the launcher downloads the game.
    - **Fabric and Quilt, Prism Launcher / MultiMC**: it creates a sibling
      instance with an `mmc-pack.json`; Prism fills in the rest when it opens
      the instance.
    - **Forge, NeoForge and other launchers**: their installers have to run in
      the launcher, so modharbor prints the exact steps instead. Create the
      instance, then run `upgrade … --into <new id>`.

    The new id is the old one with the version swapped (`26.3-fabric-mod` →
    `26.4-fabric-mod`); `--name` picks another.
3. **Migration**, exactly as `migrate` does it, plus configs with
   `--with-configs` and unidentified jars with `--copy-unknown`.
4. **Doctor** on the new instance, so what still needs a decision is listed
   at the end.

The old instance is never touched; switch back to it any time.

## Step by step

## 1. Create the new instance

Install the new Minecraft version with Fabric (or Forge/NeoForge/Quilt) the way
you normally do — the Fabric installer or TLauncher's version list.
Start it once so the launcher writes its files, then check modharbor sees it:

```sh
modharbor instances
```

## 2. Preview

```console
--8<-- "docs/examples/migrate-dry-run.txt"
```

For each mod in the source, modharbor identifies it, finds the newest build for
the target's Minecraft version and loader, and plans to install it. Mods with
no build for the new version yet are listed with the reason, so you know what
you would be giving up. The source instance is never modified.

The preview resolves the set the way the real run will: it reads what each new
build requires of the others and what it cannot run with, and holds a mod back
to an older build when the newest one would not load next to the rest (for
example Iris 1.11.4, which requires Sodium 0.9.x when the newest Sodium for the
target is 0.8.9). Each held-back mod is listed with the constraint behind it,
and a mod no build of which fits is listed with the explanation. To do that the
preview downloads the jars into a temporary directory; the target is not
touched. See [Resolving the set together](concepts.md#resolving-the-set-together).

## 3. Migrate

```console
--8<-- "docs/examples/migrate.txt"
```

The real run applies the same resolution. Here the target still
has Fabric Loader 0.16.10, and the newest Fabric Language Kotlin and YACL need
0.19.5 and 0.17.0, so modharbor installed the newest builds that run on 0.16.10.
Update the loader later and `modharbor update` will move them forward.

## 4. Check

```console
--8<-- "docs/examples/migrate-doctor.txt"
```

## Options

| Flag | Use it to |
| --- | --- |
| `--with-configs` | also copy `config`, `defaultconfigs`, `resourcepacks` and `shaderpacks` |
| `--copy-unknown` | copy jars modharbor cannot identify (private builds) as they are |
| `--include <mod>` / `--exclude <mod>` | migrate only some mods, or skip some (repeatable) |
| `--channel beta` | allow beta builds where no release exists yet |
| `--allow-downgrade` | let the target end up with an older build than it has |
| `--side server` / `--side client` | migrate only mods that run there, e.g. build a dedicated server from a client instance |

## Client and server mods

Some mods only make sense on one side: a minimap or shader mod does nothing on
a dedicated server and can stop it from starting. `--side server` skips
client-only mods and lists each one as `client-only mod; not needed on a
server`; `--side client` skips server-only ones. The side comes from the mod's
Modrinth project, or from the jar's own metadata when Modrinth does not say. A
mod whose side is unknown is always migrated. `modharbor list` shows each mod's
side in its `SIDE` column.

If the target already has mods, the ones that match are kept or replaced by the
right build, and anything replaced goes into a snapshot —
`modharbor rollback <target>` undoes the migration.

## Shared .minecraft/mods folder

If all your profiles share `.minecraft/mods`, there is only one folder, so there
is nothing to migrate *between*. Either give the new profile its own game
directory in the launcher (then migrate into it), or keep the shared folder and
run `modharbor update .minecraft --mc-version <new version>` after switching
profiles — modharbor installs builds for the version you name.
