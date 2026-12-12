# Modpacks (.mrpack)

modharbor reads and writes Modrinth's [`.mrpack` format](https://support.modrinth.com/en/articles/8802351-modrinth-modpack-format-mrpack),
which Prism Launcher, the Modrinth app and others can import too.

## Export

```console
--8<-- "docs/examples/export.txt"
```

Each jar is looked up on Modrinth by its SHA-1 and recorded with its download
URL and hashes, pinning the exact version installed now. A jar Modrinth does
not publish is copied into the pack's `overrides/mods` with its own hashes.
Configs, resource packs and shader packs are included unless you pass
`--include-overrides=false`. `--name` sets the pack name.

## Import

```sh
modharbor import my-pack.mrpack 1.21.1 --dry-run
modharbor import my-pack.mrpack 1.21.1
```

Files are downloaded from the URLs in the pack and verified against its SHA-1
before they become visible to the loader. A jar already present is skipped, so
re-running an import is harmless. `--no-overrides` installs only the mods.

A pack is tied to one Minecraft version and loader. Importing it into a
different one is refused, because its mods would not load:

```console
--8<-- "docs/examples/import-guard.txt"
```

To move a pack's mods to another version, import it into a matching instance
and [migrate](migrating.md) from there. `--force` imports anyway.
