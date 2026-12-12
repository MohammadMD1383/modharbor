# Troubleshooting & FAQ

## "no instance matches"

```console
--8<-- "docs/examples/not-found.txt"
```

Run `modharbor instances` to see what modharbor found. If the list is empty or
wrong, it is looking in the wrong Minecraft directory: pass
`--minecraft "C:\path\to\.minecraft"` or set `minecraftDir` once with
`modharbor config set minecraftDir <dir>`. On Windows the default is
`%APPDATA%\.minecraft`.

## "matches more than one instance"

The short reference fits several ids. Use a longer part of the id, or the full
id from `modharbor instances`.

## "cannot tell which Minecraft version … runs"

The profile does not say which Minecraft version it is for, so no build can be
chosen safely. Tell modharbor: `--mc-version 1.21.1` (and `--loader fabric` if
the loader is unknown too).

## The game crashes after an update

```sh
modharbor rollback --yes
```

restores the jars the last update replaced. Then run `modharbor doctor` to see
which mod is the problem, and exclude it next time:
`modharbor update --all --exclude <mod>`.

## doctor says a mod "needs a different version of" another

```console
--8<-- "docs/examples/doctor-error.txt"
```

The installed version of one mod declares a version range for another that is
not met. Usually `modharbor update` fixes it, because the newer build declares
the right range. If it needs a newer loader, install that loader version with
the Fabric installer or your launcher.

## A mod is "held back" or "newer builds need fabricloader …"

The newest build of that mod needs a newer Fabric Loader than the instance has.
modharbor installed (or kept) the newest build that runs on your loader. Update
the loader, then run `modharbor update`.

## A mod is shown as unidentified

The jar is not on Modrinth by hash (a private build, a CurseForge-only mod, or a
repackaged file). If you know which project it is:
`modharbor link <jar> <modrinth-slug>`. CurseForge-only mods are left alone;
update them in the CurseForge app.

## A beta was offered on the release channel

The channel follows the author's tag on Modrinth, not the version string. Some
projects tag builds named `-beta` as releases. Exclude the mod, or pin the build
you want with `modharbor rollback` after updating.

## It is slow / I am offline

The first run looks every jar up on Modrinth; later runs answer from
`state.json`. `--offline` uses only cached data. `modharbor cache prune` drops
stale API responses; `modharbor cache clear` starts over.

## Seeing what it decided

`-v/--verbose` prints how each mod was resolved, which build was chosen and why,
to stderr. `--json` gives machine-readable output for every command.

## Does it modify my launcher or game files?

Only the mods folder (and, with `--with-configs` or an import's overrides, the
config and pack folders). It reads `launcher_profiles.json` and version JSON
files but never writes them, and it never installs loaders.

## Reporting a bug

Open an [issue](https://github.com/MohammadMD1383/modharbor/issues/new/choose)
with the output of `modharbor version`, the command you ran with `-v`, and
`modharbor instances`. Security problems: see the
[security policy](https://github.com/MohammadMD1383/modharbor/security/policy).
