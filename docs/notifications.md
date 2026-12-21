# Update notifications

`modharbor watch` reports new mod updates in the terminal while it runs. Two
more pieces let you hear about them without a terminal open:

- `--notify` and `--webhook` send a desktop notification or an HTTP POST when a
  check finds updates the previous check did not.
- `modharbor schedule install` has the operating system run that check on a
  timer, so nothing has to stay open.

```bash
modharbor watch --notify                         # foreground, with desktop notifications
modharbor watch --once --notify                  # one check, then exit
modharbor schedule install --every 6h            # run that check every 6 hours
modharbor config set notify.webhook https://ntfy.sh/my-mods
```

## When a notification is sent

Each check fingerprints the set of available updates (which mod, installed
version, offered version) and remembers it per instance in the state file
(`state.json`, see [configuration](configuration.md)). A notification is sent
only when the set changed **and** contains an update the previous check had not
reported. So:

- the first check of an instance notifies about whatever is pending;
- later checks stay quiet until a new release appears;
- installing some of the updates shrinks the set, which is a change but not
  news, so nothing is sent;
- restarting `watch`, or the next scheduled run, does not repeat a notification
  you already got.

If a notification or webhook fails, the check is not remembered, so the next
run (the next interval, never sooner) tries again. Nothing is retried in a loop.

## Desktop notifications

| OS | How |
| --- | --- |
| Linux and BSD | `notify-send` (libnotify), or `gdbus` calling `org.freedesktop.Notifications` when `notify-send` is not installed |
| macOS | `osascript`, shown in Notification Center (attributed to Script Editor) |
| Windows | a toast posted by Windows PowerShell, with no extra modules |

If none of these tools exists, `watch` prints one warning and carries on
without desktop notifications.

Mod names come from third-party metadata, so they are always passed to these
tools as data: as separate arguments to `notify-send` and `osascript`, and in
environment variables read by a fixed PowerShell script on Windows. They are
never pasted into script code.

## Webhooks

`--webhook <url>` (or the `notify.webhook` config key, which `watch` uses when
the flag is absent) receives a POST when new updates appear. The payload
depends on the URL, or on `--webhook-format` / `notify.webhookFormat`:

| Format | Chosen when | Body |
| --- | --- | --- |
| `discord` | the URL is `https://discord.com/api/webhooks/...` | `{"content": "..."}`, with mentions disabled so a mod called `@everyone` pings nobody |
| `ntfy` | the host is `ntfy.sh`, or `--webhook-format ntfy` for a self-hosted server | plain text, with a `Title` header |
| `json` | anything else | the JSON below |

```json
{
  "event": "updates.changed",
  "text": "1 mod update available for 26.3-fabric-mod\n• Sodium 0.9.3 → 0.9.4\n...",
  "instance": "26.3-fabric-mod",
  "mcVersion": "26.3",
  "loader": "fabric",
  "checkedAt": "2026-12-21T09:00:00Z",
  "updates": [{"mod": "Sodium", "projectId": "AANobbMI", "current": "0.9.3", "available": "0.9.4"}],
  "new": [{"mod": "Sodium", "projectId": "AANobbMI", "current": "0.9.3", "available": "0.9.4"}]
}
```

`updates` is everything available now; `new` is what this check added. Each
delivery is one request with a 15-second timeout. A webhook URL often contains
a secret, so it is never printed in errors, and `config list` only says whether
one is set.

## One-shot checks

`modharbor watch --once` runs one check, prints the table when something
changed since the last check (or a single line when nothing did), sends any
notifications, and exits. `--json` prints one line with a `changed` field. It
is meant for schedulers, including ones modharbor does not know about:

```cron
0 */6 * * * /usr/local/bin/modharbor watch --once --webhook https://ntfy.sh/my-mods my-instance
```

`--every` cannot be combined with `--once`; the scheduler decides when it runs.

## Scheduled checks

```bash
modharbor schedule install [instance] [--every 6h] [--notify=false] [--dry-run]
modharbor schedule status
modharbor schedule remove [instance] [--dry-run]
```

`install` registers `modharbor watch --once --notify <instance>` with the
system scheduler, using the absolute path of the binary you ran it with (so
reinstall the schedule after moving modharbor). Running `install` again
replaces the existing schedule. `--every` must be at least 15 minutes.
`--config`, `--minecraft`, `--channel`, `--mc-version` and `--loader`, when
given, are carried into the scheduled command. On a headless server, pass
`--notify=false` and configure a webhook.

`--dry-run` prints every file it would write and every command it would run,
and changes nothing.

### Linux: systemd user timer

Two units are written to `~/.config/systemd/user/` (or
`$XDG_CONFIG_HOME/systemd/user/`), named `modharbor-check-<instance>.service`
and `.timer`, then enabled with:

```bash
systemctl --user daemon-reload
systemctl --user enable --now modharbor-check-<instance>.timer
```

The timer first fires 5 minutes after login, then every `--every`, with up to
2 minutes of random delay. Output goes to the journal:
`journalctl --user -u modharbor-check-<instance>`.

If there is no systemd user session (a container, WSL without systemd, a
distribution without systemd), `install` prints a crontab line to add with
`crontab -e` instead. The line sets `DBUS_SESSION_BUS_ADDRESS` so
`notify-send` can reach your desktop, and cron can only express intervals that
divide an hour or a day (for example `30m`, `2h`, `6h`, `24h`).

### macOS: launchd agent

A property list is written to
`~/Library/LaunchAgents/io.github.mohammadmd1383.modharbor-check-<instance>.plist`
and loaded with `launchctl bootstrap gui/<uid>` (falling back to
`launchctl load -w` on older systems). Output goes to
`~/Library/Logs/modharbor-check-<instance>.log`.

### Windows: Task Scheduler

A task named `modharbor-check-<instance>` is created with
`schtasks /Create /SC MINUTE /MO <minutes>` (or `/SC DAILY` for whole days over
24 hours). The task runs a console program, so a console window may flash
briefly when it starts.

`schedule status` lists the installed checks with their interval and state;
`schedule remove` disables and deletes them.

See the command reference for [watch](reference/commands/modharbor_watch.md)
and [schedule](reference/commands/modharbor_schedule.md).
