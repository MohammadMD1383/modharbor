# Lockfile and sync

A lockfile records exactly which jars an instance holds, so the same set can be
reproduced later or on another machine. It is opt-in: an instance gets one when
you run `modharbor lock`, and from then on modharbor keeps it current.

```sh
modharbor lock 26.3-fabric-mod            # write modharbor.lock from mods/
git add modharbor.lock                    # share it, or send it to a friend
modharbor sync 26.3-fabric-mod --dry-run  # elsewhere: see what would change
modharbor sync 26.3-fabric-mod --yes      # make mods/ match the lock
```

## Where it lives

`modharbor.lock` sits in the instance folder, next to `mods/`:

```text
versions/26.3-fabric-mod/
├── 26.3-fabric-mod.json
├── modharbor.lock
└── mods/
```

## `modharbor lock`

Hashes every jar in `mods/` and identifies it the same way `scan` does.

- A jar Modrinth knows **by hash** is pinned to that exact upstream file:
  project, version, both digests, size and a direct download URL.
- Any other jar — a private build, or a mod only matched by name, whose bytes
  are not the ones Modrinth serves — is recorded by hash with `"local": true`.

Running `lock` again on an unchanged folder rewrites the same bytes. Every
locked jar is also put in the [jar cache](concepts.md#the-jar-cache), so `sync`
can restore it later without the network.

## `modharbor sync`

Makes `mods/` hold exactly what the lock pins:

| Situation | What sync does |
| --- | --- |
| pinned jar present with the right SHA-512 | nothing |
| pinned jar missing | installs it: from the jar cache, from identical bytes already in `mods/` under another name, or by downloading the pinned URL |
| file present with different bytes | moves it into a backup snapshot and installs the pinned jar |
| jar in `mods/` the lock does not list | moves it into a backup snapshot |

Order of work, so a jar is never lost:

1. Every jar to install is fetched into a scratch folder inside `mods/` and
   checked against its SHA-512. If any of them fails, sync stops here and
   `mods/` is exactly as it was.
2. Extra and mismatched jars are moved into a new snapshot,
   `mods/.modharbor-backup/<UTC time>/`.
3. The verified jars are renamed into place.

Because step 2 writes an ordinary snapshot, `modharbor rollback` undoes a sync
the same way it undoes an update.

A `local` jar can only come from the jar cache (or be found in `mods/` under
another name). If it is in neither, sync refuses with an error naming the jar,
and changes nothing; copy the jar into `mods/` yourself and run it again.

Flags:

| Flag | Effect |
| --- | --- |
| `--dry-run` | print the plan, change nothing, download nothing |
| `--yes`, `-y` | skip the confirmation prompt |
| `--json` | machine-readable result (see below) |
| `--offline` | use the jar cache only; a jar it lacks is an error |

## Keeping the lock current

When an instance has a lock, these commands rewrite it after they change
`mods/` successfully:

- `modharbor update`
- `modharbor add`
- `modharbor remove`
- `modharbor migrate` (the lock of the **target** instance)

Unchanged jars keep their entries as they are, so a refresh after a one-mod
update only looks up that mod. An instance without a lock never gets one
implicitly. `rollback` and manual edits to `mods/` do not touch the lock; run
`modharbor lock` to record them, or `modharbor sync` to undo them.

## Format

The lock is JSON, indented, entries sorted by file name and with no timestamps,
so it diffs cleanly in git.

```json
{
  "lockfileVersion": 1,
  "minecraft": "26.3",
  "loader": "fabric",
  "mods": [
    {
      "file": "my-tweaks.jar",
      "title": "My Tweaks",
      "sha1": "0d6b5c1e3c6b0e7a3b0b1f5f9b8f2a4e6c1d9e7f",
      "sha512": "9f2c…(128 hex digits)…",
      "size": 18342,
      "local": true
    },
    {
      "file": "sodium-fabric-0.6.13+mc26.3.jar",
      "title": "Sodium",
      "provider": "modrinth",
      "projectId": "AANobbMI",
      "versionId": "Z8BxR1sp",
      "versionNumber": "mc26.3-0.6.13-fabric",
      "sha1": "6e4b…(40 hex digits)…",
      "sha512": "c1d0…(128 hex digits)…",
      "size": 1052318,
      "url": "https://cdn.modrinth.com/data/AANobbMI/versions/Z8BxR1sp/sodium-fabric-0.6.13+mc26.3.jar"
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `lockfileVersion` | format version, currently `1`. A newer version is refused rather than misread. |
| `minecraft`, `loader` | the instance the lock was written for; informational |
| `mods[].file` | the jar's name in `mods/`; must be a plain `.jar` name |
| `mods[].title` | display name, for people reading the file |
| `mods[].provider` | where the jar comes from (`modrinth`); absent for local jars |
| `mods[].projectId`, `versionId`, `versionNumber` | the upstream project and release |
| `mods[].sha1` | SHA-1 of the jar, used for Modrinth lookups |
| `mods[].sha512` | SHA-512 of the jar; **authoritative** — sync verifies every jar against it |
| `mods[].size` | length in bytes |
| `mods[].url` | direct download URL for exactly these bytes |
| `mods[].local` | `true` for a jar with no known upstream file; never downloaded |

A lock you did not write is checked before anything happens: file names must
stay inside `mods/`, digests must be well-formed, and URLs must be `https`
(plain `http` only to `localhost`). A lock written with `--offline` may lack
URLs; sync then looks each file up by hash.

## JSON output

`modharbor sync --json`:

```json
{
  "instance": "26.3-fabric-mod",
  "lockfile": "/home/me/.minecraft/versions/26.3-fabric-mod/modharbor.lock",
  "dryRun": false,
  "inSync": false,
  "unchanged": 41,
  "install": [
    { "file": "sodium-fabric-0.6.13+mc26.3.jar", "title": "Sodium", "source": "cache" }
  ],
  "backedUp": ["old-mod.jar"],
  "snapshot": "20261221T101500Z"
}
```

`source` is `cache`, `mods` (identical bytes already in `mods/`) or `download`;
`replaces` is `true` when a file of that name with other bytes was backed up.

`modharbor lock --json` reports `instance`, `lockfile`, `mods`, `pinned`,
`local` and whether the file `changed`.
