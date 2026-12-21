# Configuration

modharbor works with no configuration at all. Settings live in one JSON file,
created the first time you change something:

| OS | Config file | State (cache) file |
| --- | --- | --- |
| Windows | `%APPDATA%\modharbor\config.json` | `%USERPROFILE%\AppData\Local\modharbor\state.json` |
| macOS | `~/Library/Application Support/modharbor/config.json` | `~/.local/share/modharbor/state.json` |
| Linux | `~/.config/modharbor/config.json` | `~/.local/share/modharbor/state.json` |

`XDG_CONFIG_HOME`, `XDG_DATA_HOME` and `XDG_CACHE_HOME` override these on every
OS, and `--config <file>` points at a different config file for one run.
`modharbor config path` prints the file in use.

## Reading and changing settings

```console
--8<-- "docs/examples/config-list.txt"
```

```sh
modharbor config get channel
modharbor config set defaultInstance fabric-loader-0.16.10-1.21.1
modharbor config set minecraftDir "D:\Games\.minecraft"
```

The file is written with `0600` permissions because it can hold API keys.

## Keys

| Key | Default | Meaning |
| --- | --- | --- |
| `minecraftDir` | auto-detected | Minecraft directory. Detection tries `$MODHARBOR_MINECRAFT_DIR`, `%APPDATA%\.minecraft`, `~/.minecraft`, `~/Library/Application Support/minecraft`, the CurseForge and MultiMC folders, and takes the first with a `versions` folder. |
| `defaultInstance` | none | Instance used when a command is not given one. |
| `channel` | `release` | Lowest release channel to install: `release`, `beta` or `alpha`. |
| `concurrency` | `6` | Parallel downloads and lookups. |
| `modrinth.url` | `https://api.modrinth.com/v2` | Modrinth API base URL. Read-only in `config set`; edit `modrinth.baseUrl` in the file to point at a mirror. |
| `modrinth.apiKey` | not set | Optional Modrinth token (raises rate limits). |
| `curseForge.apiKey` | not set | Optional CurseForge API key; see [providers](concepts.md#providers). |
| `verifyDownloads` | `true` | Check every download against its published SHA-512. |
| `autoBackup` | `true` | Snapshot replaced jars so [rollback](concepts.md#backups-and-rollback) works. |

## Environment variables

| Variable | Effect |
| --- | --- |
| `MODHARBOR_MINECRAFT_DIR` | Minecraft directory, ahead of auto-detection |
| `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME` | where config, state and cache live |
| `NO_COLOR` | disable colour (same as `--no-color`) |
| `CLICOLOR_FORCE=1` | force colour when piped (same as `--color`) |
| `MODHARBOR_NONINTERACTIVE=1` | never ask; take every default, as without a terminal |
| `MODHARBOR_NO_PICKER=1` | ask with the numbered prompt instead of the [arrow-key list](concepts.md#choosing-from-a-list) |

## Global flags

Flags that apply to every command — `--instance`, `--minecraft`,
`--mc-version`, `--loader`, `--channel`, `--json`, `--offline`, `--quiet`,
`--verbose` — are listed in the [global flags](reference/commands/global-flags.md)
reference.
