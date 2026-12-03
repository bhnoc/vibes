# Archive replay — replaying HOPE 26 from S3

The conference firewall was shut down when the event ended, so the live feed is
frozen. Everything that was captured is in the archive, and this is how you play
it back.

Replay is a **separate capture source**, not a mode of the live one. It reports
itself as `syslog_replay` everywhere — the packet `source` field, the WebSocket
mode message, `/api/replay/status` — so an operator can never mistake history for
live traffic.

---

## Running it

```
vibes-server \
  -replay-dir /data/archive \
  -hot-patterns hot-patterns.json \
  -replay-speed 60 \
  -lockdown-capture-sources
```

Then connect a viewer:

| URL | Effect |
|---|---|
| `/ws?replay=1` | whole archive, server default speed |
| `/ws?replay=1&pattern=telnet-botnet-sweep` | one curated pattern |
| `/ws?replay=1&pattern=dns-baseline&replay_speed=300` | pattern at 300x |
| `GET /api/replay/patterns` | the menu (ids, titles, severities, record counts) |
| `GET /api/replay/status` | counters, speed, archive clock |

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `-replay-dir` | *(off)* | directory of `*.jsonl[.gz]` archives, sorted chronologically |
| `-replay-file` | *(off)* | explicit comma-separated file list; **takes precedence** over `-replay-dir` |
| `-replay-speed` | `60` | server default multiplier (60 = one archive minute per wall second) |
| `-replay-max-speed` | `500` | ceiling on what a client may request |
| `-replay-loop` | `false` | restart when exhausted (wall-display mode) |
| `-hot-patterns` | *(off)* | preset menu; without it replay works but the menu is empty |

Archive resolution happens **once at startup**. A bad path or a preset with an
unimplemented filter key is a fatal boot error, not a 500 that a viewer discovers
later. `replayPaths` is immutable for the process lifetime, so no request can grow
the file set.

---

## What a client may and may not control

This is the part that matters on a public host, and it is deliberately narrow.

**A client may choose:** which curated preset (`pattern=<id>`) and how fast
(`replay_speed=`, clamped to `-replay-max-speed`). That is all.

**A client may never choose the archive path.** `replay_dir`, `replay_file`,
`replay_path`, `replay_paths`, `archive`, `archive_dir` are refused with 403
**unconditionally** — on every host, lockdown or not — because a client-named path
is arbitrary server-side file disclosure, not a hardening preference. Matching is
case-insensitive, so `?REPLAY_FILE=` does not slip past.

Three more refusals, each for a specific misreading it prevents:

- **Unknown `pattern=` → 404, never an empty filter.** Falling through to
  unfiltered would replay the entire multi-day archive to someone who asked for one
  narrow pattern.
- **`pattern=` without `replay=1` → 400.** Otherwise the viewer connects to
  whatever the default source is while believing they are watching their pattern.
- **`replay=1&syslog=1` → 400.** Guessing either way risks conclusions drawn from
  the wrong dataset.

**A start failure never falls back to simulated data.** Someone replaying the
conference is drawing conclusions from history; handing them synthetic traffic
labelled as a capture would be worse than an error. Replay joins `dumpcap` as the
second source that fails loudly instead.

Replay is **not** in `lockedDownCaptureParams`, and that is intentional: it reads
the same FortiOS syslog the host already serves, through the same classifier,
behind the same 45-key allow-list. It touches no NIC, binds no port, spawns no
process.

### Privacy

Replay calls the same `classifyFortiOSLine` as the live path, so the 45-key
allow-list applies identically — client MACs, DNS `qname`, and `msg`/`logdesc`
free text are dropped at parse time. This is a structural guarantee, not a second
implementation to keep in sync.

Verified end-to-end against the real 18,498-record archive: **0 leaks** across
14,969 packets unfiltered, and 0 across every preset tested.
`/api/replay/status` reports only the archive file's **base name**, never its
directory.

---

## The hot-pattern menu

Presets live in a JSON file passed with `-hot-patterns` (not shipped in this
repository: build yours from your own archive). Each entry names a filter, a
severity (`info`, `notable`, `suspicious`) and the record count you measured, so a
preset that suddenly replays nothing is visible as a discrepancy rather than an
empty screen. `LoadHotPatterns` in `backend/internal/capture/syslog_replay.go`
documents and validates the format.

Filter keys: `type`, `subtype`, `action`, `proto`, `srcip`, `dstip`, `srcport`,
`dstport`, `app`, `apprisk`, `level`, `crlevel`, `qtype`, `policyid`,
`time_start`, `time_end`. Values are lists (OR within a key, AND across keys,
case-insensitive); time bounds are strings.

**An unknown filter key is a hard error**, at load time. Silently ignoring one
would *widen* the filter — a viewer asking about one suspicious host would get the
whole archive with no way to tell.

**Time bounds must be day-qualified.** `"14:17:45"` is rejected; write
`"2026-08-16 14:17:45"`. The archive spans 08-13..08-16, so a bare clock time is
ambiguous and guessing a day replays the wrong one. (Three presets were caught by
exactly this.)

---

## Notes from building it

- **Pacing anchors once.** Wall-clock ↔ archive-time is fixed on the first record
  rather than recomputed per record, which would accumulate drift over a multi-hour
  replay.
- **Backpressure requeues, it does not drop.** Unlike live capture, replay has no
  real-time obligation — a slow client should see all the data late, not a sampled
  subset. This is the opposite of the live path's choice, on purpose.
- **`parse_failures` counts real upstream corruption.** The seam-fill archive
  contains a genuinely truncated record (`<189>dat`). It is counted, not hidden;
  a rising failure rate is a data signal, not a replay bug.
- **`records_skipped` is not an error.** Event records (wireless, VPN, system)
  legitimately carry no flow to plot. 1,897 of 18,498 in the seam-fill window.
- **`DiscoverArchives` sorts lexicographically**, which is chronological *only*
  because the naming is zero-padded ISO-8601. A future naming scheme without that
  property would silently replay out of order.

## The edge also has an allow-list, and it had to be widened

The backend refusals above are only half the story on the public host. Caddy
enforces a **default-deny allow-list on `/ws` query keys** (a CEL match over the
raw query string), and until 2026-08-17 the only permitted key was `syslog`.

That meant replay worked perfectly on `127.0.0.1:8080` and returned **403 at the
edge** — the failure looked like a replay bug and was not one. Shipping the UI
picker required adding exactly three keys:

    syslog | replay | pattern | replay_speed

**Deliberately not added:** `replay_dir`, `replay_file`, `replay_path`,
`replay_paths`, `archive`, `archive_dir`. Those stay refused at *both* layers —
by omission from the edge allow-list and unconditionally in the handler. The
alternation is exact-key (the literal `=` must follow the name), so `replay=`
matches while `replay_dir=` does not; verified against all six aliases plus
mixed-case forms through TLS.

If a future capture selector needs to reach the backend from a browser, it needs
a line here too. A working localhost test proves nothing about the public path.

## A regression this shipped with, and the test that now prevents it

The change that added replay pasted `resolveReplaySources()` **over**
the `if *syslogEnable { startSyslogIngest() }` block in `main()` instead of beside
it. Consequences: `-syslog-enable` was still accepted, the binary still booted,
replay still worked — and live capture plus the S3 archiver that *produces this
archive* were silently dead. The only symptom was a log line reading `poller is
stopped — start the server with -syslog-enable` on a host whose ExecStart passed
exactly that flag.

`TestSyslogIngestIsStartedAlongsideReplay` now asserts on the source of `main.go`
that both calls are present and reachable. Asserting on source text is unusual;
it is right here because the failure mode is "correct function, never called",
which no test of that function can catch. It was verified to fail when the call
is removed again.
