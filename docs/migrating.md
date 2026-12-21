# Moving to a new Minecraft version

When a new Minecraft release comes out, the usual routine is: install the new
version with your loader, then rebuild the mod list by hand. `modharbor migrate`
does the second part.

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

If the target already has mods, the ones that match are kept or replaced by the
right build, and anything replaced goes into a snapshot —
`modharbor rollback <target>` undoes the migration.

## Shared .minecraft/mods folder

If all your profiles share `.minecraft/mods`, there is only one folder, so there
is nothing to migrate *between*. Either give the new profile its own game
directory in the launcher (then migrate into it), or keep the shared folder and
run `modharbor update .minecraft --mc-version <new version>` after switching
profiles — modharbor installs builds for the version you name.
