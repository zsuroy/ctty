# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- **⌨️ `ctty quickcmd` — configure the assistant quick-command bar from the shell** — the serial and telnet assistants' `Alt+1..8` slots could previously only be edited one by one in the in-app F9 form, leaving agents and scripts with no way to provision them. `ctty quickcmd <serial|telnet> list [--format json] | add | set | rm | import | export` reads and writes the exact JSON the TUI uses, so changes show up in the assistant on its next launch. Slots are 1-based (matching the Alt keys); `add` appends or inserts with `--at`, `set` edits label/value/hex, `import` validates and replaces the whole table, and `export` prints it back. Invalid input and failed writes never corrupt the saved file.
- **☑️ Multi-select and bulk delete/download in all four remote browsers** — the SSH host list has had `Space`/`Ctrl+A` multi-select and bulk actions for a while, but SFTP/FTP/WebDAV/S3 could only act on one row at a time. In every remote browser, `Space` now toggles a file (and advances the cursor), `Ctrl+A` selects or clears every visible entry, and selected names are marked with `✓`. `D` deletes all selected entries behind one confirmation, and `Y` queues all of them for download through each protocol's existing progress/cancel pipeline. Selection is scoped to the current directory and cleared when you navigate, so a stale name from another folder can never be acted on.
- **🔍 Site search covers connection fields** — the main SSH list can be searched by user, port, proxy and identity, but the per-protocol site lists only matched a subset of their own fields. Telnet search now also matches port, login user and connect mode; serial matches baud rate, data bits, stop bits, parity, flow control and mode; FTP matches port. Fixed a related bug where the serial filter reused its backing slice and permanently dropped devices from the list after a partial-match search.

- **⌨️ mkdir/rename/password inputs are editable** — the FTP, SFTP, local, WebDAV and S3 browsers hand-rolled a `string` buffer that only appended a backspaced rune, so the caret was stuck at the end. They now share a `bubbles/textinput` line (the same component as the search bar), which means `←`/`→`, `Home`/`End`, `Delete` and `ctrl+w` edit mid-name, an IME paste of several characters is no longer dropped, and a CJK password masks as `*` per display column instead of per byte.

### Fixed

- **📋 The first row no longer vanishes after a refresh** — `table.SetRows` re-renders the content but never touches the viewport offset, so replacing a scrolled list with a shorter one left `YOffset >= 1` and hid the first row even with the cursor back at 0; `g`, up-directory, sort and delete now reset through `GotoTop`, and a row refresh inside the first page replays the cursor from the top instead of trusting the stale offset.
- **🪟 A toast no longer makes the pane jump a row** — the table height budget only reserved the extras row while a toast/input/loading line was up, so the table grew by one row when a toast appeared and shrank again on the next keypress after it expired. The row is now always reserved.
- **⚙️ Settings no longer hide the WebDAV/S3 layout fields** — the auto-scroll that follows the focused field had no title lookup for those two keys, so on a short terminal they stayed off-screen and looked like empty rows. Both are mapped now, and a test walks every field to confirm it stays visible.

### Changed

- **❓ The help page advertises the assistant keys** — the serial and telnet entries were a single "F12 in monitor: full key map" line, which gave new users no reason to open v1.4.0's flagship assistants. They now name the quick-command key (`F9`) and the key map (`F12`), and telnet also points at its raw passthrough (`F8`).
- **🔌 `ctty serial` / `ctty telnet` open the assistant by default** — the CLI used to fall back to raw passthrough for a standalone launch while the TUI opened the monitor, so the same saved device landed in two different UIs depending on how it was started. The default is now the assistant everywhere; a device or global `raw` choice and `--raw` still select the passthrough, and `ResolveMode` no longer takes the now-meaningless `standalone` argument.

## [1.4.3] - 2026-12-02

### Added

- **🗂️ One config directory for every protocol** — on Windows `config.json`, history and credentials lived in `%APPDATA%\ctty` while every protocol store and quick-command file went to `~/.config\ctty`, so a backup silently missed half the settings. Saved snippets were worse: they were pinned to `~/.config/ctty` on every platform and ignored `XDG_CONFIG_HOME` entirely, so a Unix user who set it had them stranded outside the directory the app read. All of these are now moved into the active directory on startup, where an existing file is never replaced; `XDG_CONFIG_HOME` still selects the directory on Unix, and Windows keeps using `%APPDATA%`.
- **💾 Sort order is remembered and search is wider** — `s`/`r`/`n` no longer reset on relaunch; search now matches port, `ProxyJump`, `ProxyCommand`, identity file, identity agent and remote command too.

### Fixed

- **📥 Transfers no longer save truncated or misdirected files** — a proxy that rewrote `Content-Length` along with a short body was renamed into place and reported as success; the byte count is now checked against `Stat` for WebDAV and the listing `<Size>`/`HEAD` for S3, which also covers chunked responses with no length. Remote entry names containing `../` are rejected instead of escaping the download directory, SFTP writes go through a temp file and rename, and cancelling a stalled transfer no longer deadlocks.
- **🛡️ Operations report their real outcome** — WebDAV/S3 `RemoveAll`/`MkdirAll`/`Rename` failures were discarded behind a success toast, a failed `config.json` save, host delete or move returned silently to the list, and an FTP upload reported an error when a concurrent `mkdir` had simply won the race. Backup now reports files it could not read, `restore --overwrite` keeps a `.bak` of each replaced file, and a damaged `config.json` is preserved as `config.json.corrupt-<timestamp>` instead of being wiped.
- **🔑 SFTP honors `StrictHostKeyChecking` and `UserKnownHostsFile`** — both were ignored for unconditional trust-on-first-use into a hardcoded `~/.ssh/known_hosts`. The effective `ssh -G` values now apply: `yes` rejects unknown keys without writing, `no`/`off` skip verification, and `ask` keeps TOFU since a TUI cannot prompt. A failed bastion connection also no longer re-prompts for the target's password.
- **📺 Telnet reports its window size** — the client answered `WONT NAWS` to `DO NAWS`, so compliant servers never asked and `less`/`vim` saw stale dimensions; it now accepts `DO NAWS`, pushes every resize, and stores them atomically.
- **⌫ Non-ASCII input survives** — the FTP/WebDAV/S3 password fields and SFTP mkdir/rename/passphrase fields cut UTF-8 bytes and filtered to ASCII, so Chinese or emoji passwords failed and non-ASCII names could not be typed.
- **🖥️ The startup probe no longer flashes garbage in VS Code, JetBrains or Git Bash** — the glyph-width probe wrote sample emoji and cursor-position queries on the primary screen before the TUI started, and in VS Code (especially over Remote-SSH) that burst stayed visible as garbage until the alternate screen took over. It now runs inside `CSI ?1049h`/`?1049l`, so JediTerm and mintty are covered by the same window. On Windows the probe also enables virtual-terminal processing on `CONOUT$` first, since Bubble Tea normally does that and these terminals would otherwise paint the escapes literally, and it flushes leftover cursor-position reports so a reply that lands after the 2s timeout cannot reach the TUI as typed input. Classic ConHost is still not probed.
- **🌐 WebDAV "skip certificate check" keeps `HTTP(S)_PROXY`** — the custom TLS transport discarded proxies; it now clones the platform defaults.
- **⏳ A silent SSH peer no longer hangs the host check or SFTP connect, and connecting can be cancelled** — after TCP connected, the handshake had no deadline (`ssh.ClientConfig.Timeout` is ignored by `NewClientConn` and by `ssh.Dial`), so a tarpit or fake-ip sinkhole left a ping on "connecting" forever and froze SFTP, including through ProxyJump. The ping handshake now uses the ping timeout and a timed-out ping is offline. SFTP bounds the TCP connect and each hop's handshake and reports "ssh handshake with X timed out after N" while closing earlier hops. `Esc`/`q`/`Ctrl+C` on the "Connecting SFTP…" screen now aborts the dial at once (and kills a ProxyCommand child) instead of waiting out the timeout, and `put`/`get`/`sftp …` abort on `Ctrl+C` with exit status 130; a cancel is never offered as a password retry. The timeout is the host's SSH `ConnectTimeout` (seconds or `30s`/`1m`, default 15s when unset, `0` or invalid), and `--connect-timeout` on `sftp`, `put`, `get` and `scp` overrides it. `sftpconfig.Connect*` now take a `context.Context`.
- **🚪 Port forwarding validates on Ctrl+S** — the shortcut bypassed validation, passing an invalid port to `ssh` and exiting the TUI.
- **✅ Windows test suite is green** — six tests failed or hung on Unix paths, config-directory isolation and file modes, and shell completion deadlocked on an undrained pipe; `go test ./cmd/...` now finishes in about a second instead of timing out after 580s.

## [1.4.2] - 2026-11-30

### Fixed

- **🌐 SFTP now honors `ProxyJump` and `ProxyCommand` (issue #69)** — interactive SSH could reach a private host through a bastion, but the built-in SFTP client ignored both proxy settings and dialed the target address directly, failing on Windows with `connectex: No connection could be made...`. SFTP now resolves the effective `ProxyJump` chain (including nested and comma-separated jumps, `user@host:port` and bracketed IPv6), authenticating each hop with its own config and saved credential, keeping the bastion connections alive for the whole session and detecting loops. Hosts using `ProxyCommand` now run it through the system shell and tunnel the SSH handshake over its stdin/stdout, with `%h/%p/%r/%n/%C/%%` expansion, a handshake timeout and a child process that is reaped on disconnect. Both settings are read from `ssh -G` and ctty's own parser; `ProxyJump` wins when both are present, and hosts with neither keep the existing direct connection path.
- **💾 Backup missed the core config files** — the manifest listed `settings.json` and `history.json`, names no package ever writes, so the main `config.json` and the connection history were silently never backed up (and `s3.json` was missing too). The list now matches the real files: `config.json`, `ctty_history.json`, `credentials.json`, `snippets.json` and every protocol store, including the serial/telnet prefs and quick-command files.
- **⚠️ WebDAV `rm` deleted directories recursively and silently** — `rm` and `rmdir` both called the same recursive delete, so a plain `ctty webdav rm site /dir` wiped the whole tree while the help text promised "delete a remote file". `rm` now refuses directories with a hint to use `rmdir`; recursive deletion stays behind `rmdir`.
- **🔑 Renaming an SSH host left the saved password behind** — the vault's `RenameHost` helper existed but was never called, so the credential stayed under the old name (and a stale entry lingered there forever). The edit form now migrates the credential on rename; a re-entered password still wins.
- **⏳ S3 control-plane operations could hang the TUI forever** — list/delete/mkdir/rename went out with no timeout and an uncancellable context, so a stalled server froze the browser with no way out. They are now bounded to 30 seconds; large transfers keep their own cancellable context. An S3 probe also closes its idle connections again, and a rejected directory-marker PUT no longer reports success.
- **🔩 Config files written non-atomically** — the main `config.json`, the connection history, the credential vault, serial/telnet prefs and quick-command files, and snippets were saved with a plain overwrite, so an interrupted process could leave a truncated file behind (a broken vault then wedges credentials until repaired by hand). They now all go through one shared temp-file + rename helper, like the protocol stores already did. The main config also normalizes WebDAV/S3 layout values on save, not just FTP/SFTP.
- **🗂️ A damaged connection history no longer kills the session** — a torn or hand-edited `ctty_history.json` used to fail `NewHistoryManager` outright, printing "could not initialize history manager: invalid character '}' after top-level value" and disabling history for the whole run. Loading is now tolerant: a readable prefix is salvaged and rewritten clean, and an unreadable file is backed up as `ctty_history.json.corrupt-<timestamp>` before starting fresh. Concurrent record calls are serialized too.
- **🚄 Monitor repaint storms on bursty output** — the receive pane used to rebuild and re-join its whole buffer once per flushed line (N+1 full repaints per received chunk) and the telnet pane rescanned the entire pending buffer for every byte to skip colour codes, making one long decorated line cost O(n²). Painting now happens once per received chunk, and the telnet width accounting is maintained incrementally, so a busy device no longer spikes the CPU.

## [1.4.1] - 2026-11-24

### Added

- **🔇 Quiet mode (`-q` / `--quiet`) and persistent `quiet` setting (issue #67)** — added global `-q` / `--quiet` flag to suppress `ctty`'s own informational output (`Connecting to ...`, `Connected to ...`, and non-fatal history warnings) during direct SSH, telnet, and raw serial connections while preserving actual errors and remote command output. Can be persisted via `"quiet": true` in `~/.config/ctty/config.json` or toggled in System Settings (`S` → *Quiet connect mode*), and overridden per invocation with `--quiet=false`.

### Changed

- **📤 Direct-connection informational and error routing** — `Connecting to ...`, telnet `Connected to ...`, history/config warnings, and direct SSH error messages now write to `stderr` instead of `stdout`, keeping `stdout` clean for scripts and automation.

## [1.4.0] - 2026-11-24

### Added

- **🔌 Serial Assistant** — serial devices opened from the main TUI now land in a built-in console instead of suspending to a raw terminal. The monitor gives you a scrollable receive pane (`PgUp`/`PgDn`, mouse wheel, `Alt`+`↑`/`↓`) with `LIVE`/`PAUSED +N` follow-on-scroll, timestamps (`F3`), ASCII / HEX / aligned HEX+ASCII receive views (`F1`), HEX send (`F2`), live RX/TX rate and byte counts, a send box with `↑`/`↓` history, drag-a-file-to-send, loop send (`F5`, interval via `F6`/`F7`), raw RX logging (`Ctrl+L`) and buffer search with next/previous jumps (`Ctrl+F`). Eight quick-command slots per page fire with `Alt+1`..`8` (`Tab` to focus, Alt/Ctrl+`←`/`→` to page); the `F9` editor adds, renames, switches encoding and deletes entries, and each slot keeps its own ASCII/HEX flag so a global send-mode change can never mis-decode a plain `AT` command or split a binary frame. `F10` persists everything to `~/.config/ctty/serial-prefs.json` (HEX send/receive, timestamps, HEX+ASCII view, line ending CRLF/CR/LF/LFCR/none with CRLF-on-send, loop interval, buffer cap 100–50000 lines, log directory and append mode, quick-key modifier, page key, TX/RX prefix and `[label]` prefix toggles). That quick-key setting (**Auto / Alt / Option**) also fixes `Alt+1`..`8` on a stock Mac, where Option emits `¡™£¢…` instead of ESC+1; session toggles (`F1`/`F2`/`F3`/`F8`) apply immediately without overwriting the saved defaults. `F8` hands the port to the classic raw bridge (`Ctrl+]` returns). A device can also choose Raw passthrough, Assistant monitor, or Follow settings, with a matching global **Serial connect mode** (Auto / Assistant / Raw) resolved CLI flag → device → global → built-in default (raw for `ctty serial`, monitor from the TUI); `ctty serial <name|device>` connects straight away (`--raw`, `--monitor`, `--baud`), and `list`/`info` now handle Mark/Space parity and 1.5 stop bits.
- **📡 Telnet Assistant** — connecting to a host opens an assistant-style **plain-text terminal** instead of a bare passthrough: timestamps, RX/TX counters with a live rate, input history, search with match jumping, session logging, and `F8` hand-off to a raw passthrough terminal (`Ctrl+]` returns). The receive pane scrolls by page, wheel or `Alt`+`↑`/`↓`, and a view parked in history is not dragged along by arriving bytes (`PAUSED +N`, `End` returns to live). Eight plain-text quick commands per page fire with `Alt+1`..`8` (`Tab` to focus, Alt/Ctrl+`←`/`→` to page, `F9` edits the selected slot), and `F10` persists display mode (ASCII by default, or HEX), **Render ANSI colours** (on by default — peer SGR codes render while other control sequences are filtered, and HEX view plus logs keep the raw bytes), **Show TX/RX prefix** (off by default), **Show [label] on quick TX** (on by default) and the quick-key modifier (**Auto / Alt / Option**, so `Alt+1`..`8` also work on a stock Mac where Option sends `¡™£¢…`). All traffic goes through the shared RFC 854 session, so IAC negotiation, CR-NUL handling and the refusal-first policy stay active, NAWS reports the monitor's real window size, and automatic login answers `login:`/`Password:` prompts inside the monitor with the credentials echoed as TX. Each device carries a connect mode (follow / assistant / raw) plus a global **Telnet connect mode** (auto / assistant / raw, `auto` keeping the historical default), and `ctty telnet <name|host[:port]> [--raw|--monitor] [--port N]` connects from the shell. As a text terminal it deliberately has no HEX send/receive, MODBUS frames, configurable line endings (NVT is always CRLF), timed resend or binary file transfer — those are serial-port debugging concepts.

## [1.3.6] - 2026-11-18

### Fixed

- **🪟 Garbled output after failed SSH on Windows** — OpenSSH restores stale console modes on its failed-auth path, clearing processed output/VT so Bubble Tea's resume/quit escape sequences print literally. Interactive children now restore the console input mode and TUI output mode (VT/processed, plus legacy ConHost newline handling); the non-TUI `ctty <host>` fallback restores the shell's original modes. Affects cmd, PowerShell, and Windows Terminal.

## [1.3.5] - 2026-11-17

### Fixed

- **📂 SFTP leaked an SSH agent connection per session** — the agent connection used for public-key signers is now closed once authentication completes instead of staying open for the life of the process.
- **🔍 Telnet search bar on Chinese Windows cmd** — the zh placeholder ended with a DBCS-ambiguous ellipsis that ConHost paints two cells wide, pushing the search box's right border one column out. The placeholder now uses ASCII dots, and all search bars are re-aligned after their border is drawn (like the tables), so ambiguous glyphs typed into the field cannot overflow the frame.
- **🪣 S3 site list header on Windows cmd** — truncated column titles (such as the zh bucket label) end in an ellipsis that ConHost paints two cells wide, pushing the header's right border out of the table. Legacy consoles now fold the ellipsis to a one-cell dot at paint time, so truncated headers and cells stay inside their border.
- **🪟 Native Windows cmd / PowerShell host list alignment** — classic ConHost paints ambiguous glyphs such as `●`, `✓`, and `◆` two cells wide even when the code page is not a DBCS page, so the SSH host list's right border overflowed one column and checking a host did not change the row. Legacy consoles now fold the remaining ambiguous glyphs to one-cell ASCII before layout, so the border stays aligned and selection rows no longer shift. Windows Terminal and IDE terminals are unchanged.

## [1.3.4] - 2026-11-17

### Added

- **🪟 Windows console / Git Bash layout support** — glyph-width compensation, per-font startup calibration (`CONOUT$`/`CONIN$` with static ConHost fallbacks), row-tail clearing, and DBCS ambiguous-width budgeting for `cmd.exe`/PowerShell (ConHost) and Git Bash/mintty. Windows Terminal and IDE terminals keep the normal Unicode path.

### Fixed

- **📂 SFTP on Windows cannot use the SSH agent (issue #52)** — the built-in SFTP client only dialed the agent over a Unix socket (`SSH_AUTH_SOCK`), so it never reached the OpenSSH named pipe `\\.\pipe\openssh-ssh-agent` on Windows. SFTP now uses that pipe when IdentityAgent / `SSH_AUTH_SOCK` are unset (and still honors `IdentityAgent none`). Encrypted identity files prompt for a key passphrase instead of being skipped, and key load/parse failures are shown instead of falling through to a server-password prompt.

- **🖥️ ConHost / JetBrains / VS Code frame and border rendering** — dynamic glyph advances and paint-time ASCII substitutes for characters ConHost cannot draw or advances differently, real-advance alignment for tables, cards, bordered forms and the standalone `ctty browse` pipeline, uniform header/body borders on DBCS code pages, and the Telnet host list's right border in JetBrains/JediTerm (a compensated status circle no longer pushes a row past the canvas).
- **🌐 Telnet multi-select help line** — now the `telnet.help_list_multi` i18n key, rendered in Chinese on zh-CN.

## [1.3.3] - 2026-11-09

### Added

- **🔑 Telnet automatic login (issue #46)** — saved telnet devices can carry a user name and a password; on connect, ctty answers the console's login prompts automatically (`login:` / `Username:` / `user:` / `login as:` → user, `Password:` / `passwd:` → password), covering classic dev boards and lab gear such as `(none) login: …` + `Password: …`. Prompts must end the display line and start at a word boundary, so motd text or file contents containing the words cannot trigger an answer. If a user prompt and a password prompt arrive in the same read, only the user name is answered and the password waits for a genuinely later prompt. The user name is optional, so password-only devices work. Passwords are stored in the same AES-256-GCM encrypted vault as SSH/FTP/WebDAV/S3 credentials (`telnet:` namespace, `~/.config/ctty/credentials.json`), never in `telnet.json`. Safety by construction: each prompt is answered at most once (a wrong password never retries in a loop and locks the account), and a session deadline stops the watcher when the device never prompts — handing the session back for manual input. Configure per device in the telnet add/edit form (`a` / `e`); both the TUI and `ctty telnet <name>` use it. Telnet remains cleartext: this saves typing, it does not add security.

### Fixed

- **📡 Telnet list cursor position** — saving an add/edit no longer snaps the list cursor up by the table's visible height; the cursor now stays on the edited item (clamped only to the filtered list bounds).
- **📂 SFTP private key authentication (issue #49)** — the SFTP client now resolves effective SSH settings via `ssh -G` (with parser fallback), so `IdentityFile` entries from `Host *` / `Include` / merged config and multiple identity files work the same as interactive SSH; explicit key files are loaded in resolved order instead of only the single parsed host entry plus hardcoded defaults. Hosts that authenticate by key no longer fall through to the password prompt.

## [1.3.2] - 2026-10-13

### Fixed

- **🧩 TUI frames render cleanly on JetBrains and VS Code embedded terminals** — several compounding defects corrupted frames there, most visibly in the FTP site manager on PyCharm, where the tag drawer appeared with list content beside it:
  - **Canvas rows were truncated by the wrong metric** — `RenderCanvas` / `fillTerminal` cut and padded rows with `ansi.StringWidth`, which over-counts glyphs that advance one column narrower on IDE terminals (⚫, ⚡, ⏳, ✅ in JediTerm). Affected rows came out one column short, leaving cells from the previous frame visible next to freshly drawn frames. Rows are now padded by the real terminal advance, using the same deficit tables `placeBox` already applied.
  - **The 🏷️ drawer title overhung its card border** — the title glyph is U+1F3F7 **plus the emoji variation selector U+FE0F**, a two-codepoint grapheme that renders one column wider than `ansi.StringWidth` counts on PyCharm's JediTerm and VS Code's xterm.js (the selector takes a visible cell there). Compensating for it as if it were narrow pushed the row past the terminal width, soft-wrapping it and desyncing the whole frame; the tables were even keyed on the bare codepoint — measuring the wrong string. It is now probed and counted as its exact sequence, with a mirrored *excess* table that `alignJetBrainsBox` trims back.
  - **List table rows misaligned by one column** — the site/device tables (FTP, S3, WebDAV, serial, telnet) are budgeted by bubbles with `ansi.StringWidth`, so every row carrying the ⚫ status circle came out one column short of the emoji-free header row. The rendered tables now go through `alignJetBrainsBox` *after* the border is drawn — any earlier, and lipgloss pads block lines to the widest one by `ansi.StringWidth`, undoing the correction.
  - **Glyph widths are now measured, not guessed** — on JetBrains/VS Code terminals ctty measures the real column advance of every layout-critical glyph at startup via cursor-position reports (`ESC[6n`) and builds the deficit/excess tables from the measurement, falling back to the static per-terminal values when the terminal does not answer. The hidden `ctty probe-terminal` command prints the same measurements.
  - **Stale cells are cleared by the terminal itself** — canvas rows on compensation terminals are emitted trailing-space-free with an explicit `EraseLineRight`, so the terminal clears the row tail. Trailing padding is never relied on to fill the canvas (the FTP table is budgeted to the full terminal width, so its right border *is* the last column and must never be trimmed), and `RenderCanvas` keeps a hard clamp so no row can exceed the canvas width and soft-wrap.

  Other terminals are unchanged. Regression tests cover all five drawers (SSH / FTP / S3 / WebDAV / Telnet) in both languages on JetBrains-pattern, VS Code and standard terminals; every table row's right border landing on one shared column (FTP and telnet); an adversarial case that re-introduces a wrong deficit and proves the frame still cannot wrap; and the startup calibration against a fake terminal (measured deltas, override precedence, silent-terminal fallback).

## [1.3.1] - 2026-09-24

### Fixed

- **☁️ S3 browser error exit no longer retry-loops** — `Esc` / `q` / `Enter` / `Ctrl+C` on the S3 connection-error screen now closes the client and returns directly to the S3 site list (`s3DoneMsg`) instead of re-issuing `fetchS3EntriesCmd` and looping on unreachable endpoints; error view now renders with priority even while `loading`, and bucket-root (`cwd == bucket`) load failures correctly enter the error state.

## [1.3.0] - 2026-09-24

### Added

- **☁️ S3 and S3-compatible object storage support** — Native object storage integration supporting AWS S3, MinIO, Cloudflare R2, Aliyun OSS, Ceph, and S3-compatible APIs:
  - **Zero-Dependency Native SigV4 Client**: Built using pure Go standard-library HTTP, crypto/hmac, and encoding/xml, completely eliminating heavy third-party S3 SDKs and transitive dependencies to keep the compiled binary compact (~15.6MB, saving ~2.5MB bloat).
  - **TUI Site Manager & Browser (`O` or `[`/`]` tabs)**: Saved sites inventory in `~/.config/ctty/s3.json` (`0600` permissions), Secret Access Key stored securely in the AES-256-GCM credential vault (`s3:` prefix), add/edit site form with SSL, PathStyle (path-style vs virtual-hosted addressing), and Insecure TLS toggles. Full keyboard navigation (`Tab`, `Shift+Tab`, `Up`, `Down`, `Enter`, `Ctrl+S`).
  - **Dual & Single-Pane Browser**: Dual-pane local|remote object browser with single/dual layout toggle (`v`), remote bucket/prefix navigation, search filtering (`/`), directory marker creation (`n`), rename (`R`), recursive object deletion (`d`), item details (`i`), and transfer queue with cancel support (`Esc`).
  - **Settings & Help Integration**: Configurable default S3 browser layout (`dual` or `single`) in System Settings (`S` form), help modal (`h` / `?`) with dedicated S3 category, and dynamic viewport budget management to ensure bottom help text is always visible across all terminal dimensions.
  - **Headless CLI for Agents & Scripts**: `ctty s3 list [--format json]`, `ctty s3 search [query] [--format json]`, `ctty s3 info <site> [--format json]`, `ctty s3 ls <site> [path] [--format json]`, `ctty s3 get <site> <remote> <local>`, `ctty s3 put <site> <local> <remote>`, `ctty s3 mkdir <site> <remotePath>`, `ctty s3 rm <site> <remotePath> [-r]`, `ctty s3 rename <site> <oldPath> <newPath>` (alias: `mv`), with shell completions and progress on stderr.
  - **Agent Skill & Documentation**: Updated `skills/ctty/` specifications and bilingual `README.md` / `README_CN.md`.
  - **Comprehensive Unit Testing**: End-to-end tests with mock S3 HTTP server, CLI tests, terminal width adaptation, form navigation, and layout toggle persistence.

## [1.2.0] - 2026-09-23

### Added

- **🎯 `exec --list-hosts`** — preview the exact Host set for `--tags` / `--hosts` without SSH (`--dry-run` alias). One alias per line, or a JSON string array with `--format json`; empty selection exits `0` (no remote command required). Same `HostHasAnyTag` filter as a real `exec` / `export --tags`.

- **💾 Backup & restore CLI** — `ctty backup [-o file] [-p passphrase] [--include-ssh] [--format json]`, `ctty restore <file> [-p passphrase] [--overwrite] [--dry-run] [--restore-ssh]`: archives snippets, FTP/WebDAV sites, serial/telnet devices, preferences and vault credentials; optional AES-256-GCM passphrase encryption for cross-device migration; `--dry-run` previews, `--overwrite` controls conflicts.
- **📤 Export CLI** — `ctty export [--format json|ssh] [--tags t1,t2]`: dumps SSH/FTP/WebDAV/Serial/Telnet profiles as structured JSON or OpenSSH config (e.g. `ctty export --format ssh --tags prod > ~/.ssh/config.d/prod.conf`).
- **📦 Multi-source host import** — `ctty import` now supports `termius` (JSON export), `finalshell` (`conn` dir, incl. directory scan of `*.json`), and generic `json` (`hosts.json`), alongside existing `tabby`; shell completion updated accordingly.
- **🔑 Credential vault portable migration** — new `ExportAll`/`ImportAll` (decrypt with local machine key → re-encrypt on target, optional overwrite) backing backup/restore flows.
- **📡 Headless `ping` CLI** — `ctty ping [hosts...] [--tags t1,t2] [--all] [--timeout 3s] [--concurrency N] [--json | --format json]`: checks SSH connectivity/latency for one, many, tagged, or all visible hosts; aligned status table by default, JSON array with `--json`; exit `0` all online, `1` otherwise.
- **👀 Headless `peek` CLI** — `ctty peek [hosts...] [--tags t1,t2] [--all] [--timeout 7s] [--concurrency N] [--json | --format json]`: inspects real-time host metrics (uptime, load, memory %, root disk %) without opening the TUI; human-readable card view by default, JSON array with `--json`; exit `0` all succeeded, `1` otherwise.

## [1.1.2] - 2026-09-23

### Fixed

- **🔄 Port forwarding reuses saved passwords** — `f` Local/Remote/Dynamic forwarding now injects the same `SSH_ASKPASS` vault bridge as direct connect, so hosts with stored credentials no longer fall back to an interactive password prompt.

## [1.1.1] - 2026-09-22

### Fixed

- **🔌 Serial connections — `Ctrl+C` is now forwarded to the device** — `Ctrl+C` (0x03) is now sent to the device and disconnect is `Ctrl+]` only

## [1.1.0] - 2026-09-19

### Added

- **🌐 WebDAV support** — Complete WebDAV protocol integration matching FTP and SFTP:
  - **TUI Site Manager & Browser (`W` or `[`/`]` tabs)**: Inventory in `~/.config/ctty/webdav.json`, AES-256-GCM vault password storage (`webdav:` prefix), site add/edit form with Insecure TLS (Skip TLS Verify) toggle and left-aligned controls, dual-pane local|remote browser with single/dual layout toggle (`v`), search (`/`), mkdir (`n`), delete (`d`), rename (`R`), and item details (`i`).
  - **Settings Integration**: Configurable default WebDAV browser layout (`dual` or `single`) in System Settings (`S` form).
  - **Symmetric headless CLI**: `ctty webdav ls <site> [path] [--format json]`, `get <site> <remote> <local>`, `put <site> <local> <remote>`, `mkdir`, `rm`, `rmdir` (recursive), `rename`, with shell completion and progress output on stderr.
  - **Robust Mock Testing**: 100% offline unit and TUI integration tests utilizing in-process `httptest.Server` WebDAV mocks without relying on external live servers.

### Fixed

- **JetBrains update-success dialog alignment** — Corrected the one-column right-border offset caused by the check mark emoji (U+2705) in English and Chinese update-success messages.
- **Quick Peek SSH error details** — Failed health probes now show SSH diagnostic output alongside the exit status instead of only `exit status 255`. Terminal control sequences are removed and long diagnostics are limited to their final 512 characters. This improves error reporting; it does not resolve the underlying intermittent SSH disconnection.
## [1.0.1] - 2026-09-16

### Fixed

- **🔌 Serial connections — disconnect, navigation and feedback** — `Ctrl+]`/`Ctrl+C` now correctly disconnects (previously sent to device); disconnect returns to the serial device list with a `Disconnected.` toast (fixes jump to SSH list / stuck `Esc`/`t`/`[`/`T`/`F`/`b`, `ctty serial` still exits); `/dev/cu.Bluetooth-Incoming-Port` on macOS no longer shows `Serial: bad file descriptor` on intentional disconnect (real I/O errors still surface as `Serial: ...`)

## [1.0.0] - 2026-09-16

### Added

- **📦 FTP headless CLI** — `ctty ftp ls <site> [path] [--format json]`, `get <site> <remote> <local>`, `put <site> <local> <remote>`, `mkdir`, `rm`, `rmdir` (recursive), `rename`; dirs recursive, progress on stderr, shell completions for site names, `--format json` for `ls`
- **📋 SFTP headless CLI** — `ctty sftp ls <host> [path] [--format json]`, `mkdir`, `rm`, `rmdir` (recursive), `rename` under `ctty sftp` (root `put/get/scp` unchanged); host completions, JSON for `ls`

### Notes

This is the first stable release of `ctty`. It includes all features from `1.0.0-rc1`, plus the FTP and SFTP headless operations above. 🕹️

## [1.0.0-rc1] - 2026-09-15

### Milestone 1.0 Release Candidate 🎉

This milestone release marks the transition of `ctty` from an SSH host manager into a complete, production-ready, all-in-one terminal connection workstation across SSH, Serial, Telnet, SFTP, FTP, and local filesystem browsing.

### Added

- **⚡ Host Health Quick Peek (`v` or `P`)** — Press `v` (or `P`) on any host to open a centered non-interactive health inspection modal card:
  - Background probe collects real-time metrics: system uptime, logged-in users, 1/5/15-minute load averages, memory usage with colored gradient progress bar `[████████░░░░░░░░]`, and root disk space with colored progress bar.
  - Modal keyboard controls: `Enter` to connect directly, `r` to refresh/re-probe, `y` to copy SSH command, `Esc`/`q`/`v` to dismiss.
- **📦 Multi-Select & Batch Operations (`Space`, `Ctrl+A`, `x`, `p`, `y`)** — Powerful multi-host workflows directly from the main list:
  - `Space` toggles host selection with clear `[ ]` / `[✓]` checkboxes and auto-advances the cursor down by 1 row.
  - `Ctrl+A` toggles select-all/deselect-all for all visible hosts; `Esc` clears all selections.
  - Search bar header displays dynamic count badge (`[已选 N 台]` / `[N selected]`).
  - `p` (Probe): Concurrently pings only the selected hosts.
  - `y` (Copy): Copies newline-separated SSH commands for all selected hosts to the system clipboard / OSC 52.
  - `x` (Batch Exec): Enters Batch Snippet Execution mode, concurrently running commands across all selected hosts with a 15-second timeout, and displays an aggregated, scrollable results modal with status, execution duration, and per-host output.
- **🔄 Unified Cross-Protocol Navigation (`[` / `]`, `t`, `T`, `F`, `b`)** — Direct switching across all protocol modules without having to exit to the main menu:
  - Interactive header tab bar (`● SSH (N)  t 串口  T Telnet  F FTP  b 本地`) showing live inventory counts.
  - `[` and `]` cycle through previous/next protocol tabs; `t` (Serial), `T` (Telnet), `F` (FTP), and `b` (Local Browser) provide instant direct access from anywhere.
- **🏷️ Interactive Tag Filter Drawer (`w`)** — Press `w` to open a centered tag drawer listing all tags with host counts, sorted by frequency; filter instantly using number keys `1`-`9` or `Enter`; clear active tag filter with `c`.
- **📝 Direct Config Editing (`E`)** — Press `E` to open the active SSH configuration file directly in `$EDITOR` / `$VISUAL` (falls back to `vim`, `nano`, or `notepad`), automatically reloading changes upon editor exit.
- **🔍 Search-to-Add Host** — Typing an unrecognized host name in the search bar and pressing `a` pre-populates the host name in the Add Host form.
- **🔔 Terminal Transfer Bell (`\a`)** — Dispatches standard ASCII bell (`\a`) alerts upon SFTP, FTP, and local background file transfer completion.
- **📈 Latency Gradient Indicators** — Dynamic multi-tier ping latency thresholds (🟢 <100ms, 🟡 100–300ms, 🔴 >300ms / offline, ⚪ connecting).
- **🚀 Geek Navigation Shortcuts** — `g` / `Home` to jump to top, `G` / `End` to jump to bottom, `1`-`9` for 1-key row jumping.
- **📋 Universal Clipboard with OSC 52** — Clipboard copy (`y`) automatically falls back to OSC 52 escape sequences, enabling seamless remote clipboard synchronization over SSH and tmux sessions.
### Improved & Fixed

- **Zero Layout Shifts** — Repositioned status toast notifications from the top header to the bottom status bar directly below the table, eliminating vertical screen jitter.
- **Semantic Toast Icons & Styling** — Status messages feature contextual icons (`⏳` for async/probing, `✓` for success/copied, `ℹ` for info/cleared, `✗` for errors) unified across all protocol views.
- **Unified Modal Dialog Architecture** — Standardized all delete confirmations and form card boxes across SSH, Telnet, Serial, FTP, SFTP, and Snippet views to centered modal canvases.
- **100% ANSI & Checkbox Compatibility** — Stripped ANSI formatting in table row parser, ensuring host name extraction works reliably across all action keys (`Enter`, `e`, `i`, `f`, `m`, `o`, `x`, `y`).

## [0.8.0] - 2026-09-13

### Added

- **Standalone local file browser (`ctty browse [path]`)** — Single-pane local filesystem manager: navigate, search, mkdir/delete with confirm (recursive)/rename, file details, open-with-default-app; bilingual help.

### Fixed

- **Self-update on Android (`ExecPath not implemented for android`)** — minio's internal executable lookup doesn't handle GOOS=android, so `ctty update` failed on Termux. ctty now resolves its own binary path (`os.Executable` with PATH fallback) and passes it explicitly.

## [0.7.3] - 2026-09-12

### Added

- **SFTP aligned with FTP interactions** — `R` renames remote files/directories (new `Rename` passthrough to pkg/sftp); `i` shows file details (name/type/size/modified/path) in both remote and upload views; the upload selector gains local `n` mkdir, `d` delete with confirm, and `R` rename via os calls; footer help grouped and bilingual, help menu synced.
- **SFTP dual-pane browser** — The modal upload selector is replaced by persistent remote/local panes with `Tab`/`u` focus switching (same as FTP); `v` toggles single/dual layout persisted as `sftp_layout` (narrow terminals force single); per-pane search filtering; frame height fits the terminal so the header is never scrolled away.

### Fixed

- **Recursive directory delete (FTP+SFTP)** — `d` on a directory now deletes it with all contents after an explicit confirm dialog (`Delete 'x' and everything inside?`); files keep the plain confirm. Applies to remote and local panes.

## [0.7.2] - 2026-09-12

### Added

- **Android (Termux) release builds** — cgo `ctty_Android_arm64`/`ctty_Android_armv7` artifacts (NDK, API 24+): DNS goes through the bionic resolver, fixing `connection refused` on devices where the pure-Go resolver picks a dead stub (e.g. `[::1]:53`). The installer picks the Android asset on Termux with Linux fallback; the password vault is shared with the Linux build.

## [0.7.1] - 2026-09-12

### Fixed

- **FTP site list panic on narrow terminals** — Switching between 3-column (narrow) and 4-column (wide) layouts on a populated table panicked (`index out of range`) because bubbles `renderRow` indexes columns by row length. Rows are now drained before the column swap. Affected e.g. phones in portrait (`ctty ftp` crashed on launch).

## [0.7.0] - 2026-09-12

### Added

- **FTP support** — Separate FTP transport (github.com/jlaffaye/ftp), not SFTP/SSH:
  - Site inventory in `~/.config/ctty/ftp.json` (0600) with tags; passwords encrypted in the shared `credentials.json` vault under `ftp:` names.
  - Agent CLI: `ctty ftp list|search|info --format json` (non-interactive); `ctty ftp` site manager, `ctty ftp <name>` browser.
  - Human TUI: `ctty ftp` site manager (add/edit/delete/search/info, tags with SSH-style colors); dual-pane local|remote browser (list/chdir/upload/download, refresh status).
  - SFTP-aligned keybindings: `Enter` download confirm, `d` delete, `n` mkdir, `R` rename, `i` file details — in both panes; `v` toggles single/dual layout (persisted, narrow terminals force single).
  - Frame height fits the terminal so the header is never scrolled away; bilingual help and footer.
  - Agent skill updated: agents use JSON CLI only; never open FTP TUI; warn cleartext traffic. FTPS/TLS follow-up.

## [0.6.4] - 2026-09-11

### Added

- **SSH `IdentityAgent` Support** — Full support for `IdentityAgent` directives in `~/.ssh/config` (including global inheritance from `Host *` and per-host declarations). Supports custom UNIX domain socket paths with `~` tilde expansion and quoted path handling (e.g. 1Password SSH Agent at `~/Library/Group Containers/XXXXX.com.1password/t/agent.sock`), `none` to disable the agent, and `SSH_AUTH_SOCK` fallback per OpenSSH specification.

### Fixed

- **SFTP standalone CLI hang (`ctty sftp <host>`)** — Fixed an issue where running `ctty sftp <host>` directly from the command line would hang indefinitely on `"正在建立 SFTP 连接..."`. `Model.Init()` now properly dispatches `sftpForm.Init()` when started in `ViewSFTP` mode, scheduling the asynchronous SSH/SFTP connection immediately (#20).

## [0.6.3] - 2026-09-07

### Fixed

- **Host list border alignment** — Host-list table uses a manual ASCII box + JetBrains gray-circle (U+26AB) padding; search keeps rounded chrome. On JetBrains/JediTerm, only the gray status circle advances as one column; green/red/yellow ping circles keep width 2 so ping results do not overflow; VS Code unchanged. Original status circles kept; no ellipsis from width hacks.

- **SFTP upload local browse (Windows)** — Upload picker starts in the process working directory (where ctty was launched) instead of the user home. At a drive root (`C:\`), ← opens a drive list so other volumes are reachable; it no longer jumps back to the remote browser. Tab/Esc still return to remote.
- **SFTP upload local browse (Unix)** — At filesystem root `/`, ← stays on the local picker instead of switching to remote (Tab/Esc still leave).
- **SFTP connecting / password / error layout** — Those full-page SFTP states use `renderFormPage` so the bordered box tracks terminal width on resize; long error text wraps inside the box.

## [0.6.2] - 2026-09-07

### Added

- **Agent CLI: non-interactive `add` / `edit`** — Skip Bubble Tea forms when `--non-interactive` is set or any host-config flag is provided (`--name`, `--hostname`, `--user`, `--port`, `--identity-file`, `--proxy-jump`, `--proxy-command`, `--option`/`-o`, `--tags`, `--password`, `--force`). Writes OpenSSH config via the existing backup/validation path; optional `--password` goes to the credential vault only; `--format json` emits a success payload for agents.
- **Agent CLI: file transfer** — `ctty put <host> <local> <remote>`, `ctty get <host> <remote> <local>`, and `ctty scp` (host:path notation) using the built-in SFTP client; recursive directories; progress on stderr; non-zero exit on failure.
- **Agent CLI: serial / telnet JSON** — `ctty serial list|search|info` and `ctty telnet list|search|info` with `--format json`. No-args still opens the TUI; `ctty telnet <name>` connect is unchanged.
- **Agent CLI: batch exec** — `ctty exec --tags prod -- uptime` and/or `--hosts a,b` with `--concurrency` (default 8) and `--format json` array of `{host,ok,exit_code,stdout,stderr}`; aggregate exit 0 iff all succeed.

### Fixed

- **SFTP host key verify (post-#11)** — Trusted hosts verify against `known_hosts` read-only; the file is created/appended only for unknown keys (accept-new). Setup no longer fails solely because `~/.ssh` is not writable or `chmod` is denied.
- **SFTP host key algorithms** — Prefer host key types already recorded in `known_hosts` for the dial target and Host alias (OpenSSH-compatible). Avoids false `knownhosts: key mismatch` when the server offers a different algorithm than the one OpenSSH previously trusted (golang/go#29286).
- **SFTP error details** — The SFTP error screen shows the underlying Dial/host-key error text instead of only the generic “failed to start SFTP session” message.

## [0.6.1] - 2026-09-03

### Added

- **Agent Skill (`skills/ctty/`)** — Cursor / Claude Code / Codex agent skill with full non-interactive usage guide, install commands, workflow checklists, and JSON reference. Lets AI agents drive ctty's CLI (search, info, remote exec, import) without launching the TUI.

### Fixed

- **SFTP transfer cancel deadlock** — Pressing ESC during an upload/download now truly cancels the in-flight goroutine via `context.WithCancel`, releasing the SFTP session mutex immediately. Previously the goroutine kept running and held the lock, so subsequent ESC (exit) or any directory operation would deadlock the entire TUI.

## [0.6.0] - 2026-09-02

### Added

- **Full Telnet Support** — Native RFC 854 telnet client for lab equipment, console servers, and legacy network gear (no system `telnet` binary required — macOS ≥ 10.13 ships without one, and Windows/Termux need optional extras):
  - `ctty telnet` opens a dedicated device-manager TUI mirroring the serial workflow: list, connect, add, edit, delete, search (`/`), info (`i`), and reachability probe (`p` — concurrent TCP dial with 3s timeout, 🟢/🔴 indicators). List columns are Name / Host / Port / Tags (host no longer repeats `:port`); help wraps onto two lines; delete confirm stays on the list instead of replacing the whole screen. Add/edit/info form borders track the terminal width; field prompts align by display width (Chinese labels included). Add/edit save from any field with Ctrl+S. Tags use the same per-tag colors as the SSH host list.
  - `ctty telnet <name>` connects to a saved device; `ctty telnet <host[:port]>` dials directly (bracketed IPv6 supported); shell completions offer saved names
  - `T` key from the main SSH host list opens the same manager
  - Conservative negotiation: accepts ECHO / SGA / BINARY, refuses everything else with WONT/DONT; answers NAWS window-size queries with 80×24 (IAC-escaped); swallows subnegotiations; CR-NUL handled per RFC
  - Interactive bridge with raw terminal mode via `golang.org/x/term`; disconnect with `Ctrl+]` or SIGINT/SIGTERM
  - Saved devices in `~/.config/ctty/telnet.json` (0600, atomic temp+rename writes), separate from SSH config
  - Full bilingual i18n (English / 简体中文) for all new UI strings
  - Unit tests: IAC parser state machine (split sequences across chunks, IAC unescaping, subnegotiation framing), negotiation replies, NAWS encoding, `ParseHostPort` edge cases, config CRUD round-trip
- **Shared Raw-Mode Package (`internal/rawterm`)** — Terminal raw-mode enter/restore unified on `golang.org/x/term`, replacing hand-rolled termios on Unix and fixing the previous no-op Windows stub; used by both serial and telnet sessions

## [0.5.3] - 2026-09-02

### Fixed

- **SFTP multi-file transfer** — Sequential queue so a second Enter no longer overlaps the first transfer. Progress shows one file at a time (`[1/2]`, `[2/2]`) instead of flickering names. The SFTP subsystem is reused and serialized; transfer or refresh errors stay in the browser instead of dumping the session.
- **SFTP delete confirm** — The `[Y/n]` prompt closes as soon as you confirm, so it no longer sits under the “Deleted successfully” toast.

## [0.5.2] - 2026-09-02

### Added

- **Host Import** — From Tabby: `ctty import --from tabby` reads Tabby's `config.yaml`, converts `type: ssh` profiles into OpenSSH host blocks, and appends them to `~/.ssh/config.d/tabby.conf` (adding an `Include` to the main SSH config if needed). Existing host names are skipped; Tabby vault passwords are not imported. Use `--dry-run` to preview. Import sources are registered behind a `Source` interface so additional apps can be added without changing the CLI.

## [0.5.1] - 2026-09-02

### Added

- **In-App Self-Update** — Check for and install new releases directly from ctty:
  - `ctty update` checks GitHub for a newer release; `ctty update --yes` downloads and installs it
  - From the TUI, press `U` when an update banner is visible to open the update modal (confirm with `y`)
  - Downloads the raw `ctty-<os>-<arch>` asset from GitHub Releases, sha256-verifies it against the published `checksums.txt`, and atomically replaces the running binary (via [minio/selfupdate](https://github.com/minio/selfupdate))
  - Progress phases (downloading → verifying → applying) rendered live in the TUI; success prompts a restart
  - goreleaser config now publishes raw binaries for darwin/linux/windows × amd64/arm64 alongside the existing archives

## [0.5.0] - 2026-08-18

### Added

- **Remote Command Execution (`x` key)** — Execute commands on remote hosts directly from the TUI without opening an interactive SSH session:
  - Press `x` on a selected host to open the command input form
  - Built-in common command snippets (`docker ps`, `df -h`, `free -m`, `uptime`, `top`, `last`, `ps`, `du`)
  - Custom snippets manageable directly from the TUI (`n` to add, `D` to delete), persisted to `~/.config/ctty/snippets.json` with `0600` permissions
  - User snippets marked with ★ in the list; built-ins cannot be deleted
  - `Tab` to fill input with selected snippet, `↑/↓` to browse, `Enter` to run
  - SSH auto-login (saved passwords) supported via `SSH_ASKPASS` injection
- **SSH First-Connection Host Key Auto-Accept** — Automatically accepts and saves new host keys on first connection (`StrictHostKeyChecking=accept-new`), eliminating the interactive `Are you sure you want to continue connecting (yes/no)?` prompt that blocked TUI connections

## [0.4.3] - 2026-08-16

### Fixed

- **Serial Table Height on Empty Device List** — Fixed table filling the entire terminal window with blank rows when no serial devices are detected (e.g. Termux on Android without serial hardware); table height is now capped to actual content (header + data rows)
- **SSH Host Table Not Expanding** — Fixed SSH host list table staying at content width when the terminal window is widened; table now fills the full available width by distributing extra space proportionally across all visible columns
- **SSH Auto-Login from TUI** — Fixed saved SSH passwords not being used when connecting via the TUI (pressing Enter on a host); the TUI now injects `SSH_ASKPASS` environment variables into the SSH process, matching the CLI `ctty <host>` behavior that already worked correctly

## [0.4.2] - 2026-08-16

### Fixed

- **Narrow Terminal Overflow (SSH / Serial / SFTP)** — Search bars, host tables, and help text no longer overflow the screen width on narrow terminals (e.g. Termux on phones, tmux splits):
  - SSH host list: progressive column hiding on narrow terminals (4 cols → 3 cols hiding Tags → 2 cols hiding Tags + Last Login); fixed `distributeWidths` return-value mapping bug that caused Last Login column to silently get width 0 in 3-column mode
  - Search bars (all views): `textinput.View()` always renders `Width+1` display cols (cursor char); `searchInputWidth` now accounts for this; content truncated via `ansi.Truncate` to prevent CJK placeholder text from pushing borders off-screen
  - Serial table: fixed `getColumns` to account for bubbles table's per-cell `Padding(0,1)` (2 extra cols per cell) so table width matches search bar
  - SFTP table: same per-cell padding fix in `getColumns`
  - Help text: `MaxWidth` truncation to prevent long help strings from inflating `JoinVertical` width and padding all lines
  - Empty hosts message: truncated to table content width to prevent it from inflating the table beyond terminal width

## [0.4.1] - 2026-08-16

### Fixed

- **Empty Host List Navigation Panic** — Fixed panic when pressing arrow keys (↑/↓/←/→) on empty SSH host list by preventing table navigation updates when no hosts are available and ensuring proper table height for empty states

## [0.4.0] - 2026-08-15

### Added

- **SSH Password Storage & Zero-Touch Auto-Login** — Save passwords securely for SSH hosts with automated, hands-free login:
  - Added optional masked `Password` (`••••••`) field in Add & Edit Host forms with instant toggle and validation
  - Local AES-256-GCM encrypted credential vault stored at `~/.config/ctty/credentials.json` with strict `0600` permissions (never pollutes or modifies standard `~/.ssh/config`)
  - Seamless OpenSSH `SSH_ASKPASS` protocol bridge: connects automatically without installing `sshpass` or third-party binaries, fully compatible with macOS, Linux, Windows, and Termux
  - Integrated with SFTP client: hosts with saved passwords automatically connect to SFTP with 0 password prompts
  - Host details modal (`i` key) indicates whether a password is saved (`•••••••• (Saved)`)
- **Responsive Auto-Scrolling Across All Views & Modals** — Completely eliminated height restrictions and overflow clipping across the entire TUI:
  - **Add & Edit Host Forms (`a`/`e`)**: Dynamic focus-following viewport scrolling with fixed headers/footers, removing `Terminal height is too small!` entirely
  - **Help Menu (`h`/`?`)**: Multi-column responsive layout with dedicated page and line scrolling (`↑`/`↓`/`PgUp`/`PgDn`/`j`/`k`)
  - **Host Information Modal (`i`)**: Dynamic viewport scrolling for host parameters with compact padding on small terminals
  - **Port Forwarding Form (`f`)**: Focus-following auto-scroll viewport for Local, Remote, and Dynamic forwarding setup
  - **Config File Selector (`m`)**: Windowed viewport list scrolling when multiple include configs exist
- **Port Forwarding Localization & Enhancements (`f` key)** — Complete bilingual localization for port forwarding setup forms (Local, Remote, Dynamic SOCKS proxy), including input placeholders, descriptions, and localized validation errors
- **Seamless Zero-Host TUI Support** — Removed blocking CLI prompts when `~/.ssh/config` has no hosts; users can directly enter the TUI to use serial management, change settings, or press `a` to add hosts with friendly empty-state guidance
- **Universal Tab Navigation** — `Tab` / `Shift+Tab` key now smoothly switches between Remote and Local file browsers in SFTP mode, toggles between search input and list in Serial mode, and cycles focus across all tables
- **Multi-Line Main Help Bar** — Split bottom help footer into two clean, well-spaced lines displaying all core operations and tools (`a`, `e`, `d`, `s`, `p`, `f`, `i`, `o`, `t`, `S`, `H`, `h`, `q`)

### Fixed

- **Port Forwarding Input Validation** — Added robust validation for local and remote ports in port forwarding forms with localized error messaging
- **CJK Settings Form Alignment** — Fixed visual misalignment in Settings modal under Chinese mode by replacing byte-padding with `ansi.StringWidth` column calculation
- **Search Mode Escape Key** — Pressing `Esc` while searching now properly cancels search and refocuses the table instead of immediately quitting the app
- **Empty Host List Navigation Panic** — Fixed panic when pressing arrow keys (↑/↓/←/→) on empty SSH host list by preventing table navigation updates when no hosts are available and ensuring proper table height for empty states

## [0.3.0] - 2026-08-14

### Added

- **SSH Tag Color Highlighting** — Automatic color-coding for SSH host tags across the TUI host list, host info popup, and `ctty search` CLI output:
  - Built-in semantic color mapping for common tags (`prod`, `staging`, `dev`, `db`, `web`, `api`, `k8s`, `work`, `personal`, `home`, `hidden`, etc.)
  - Deterministic hash-based palette for arbitrary custom tags (same tag consistently gets the same vibrant color)
  - Custom tag color overrides supported via `tag_colors` field in `~/.config/ctty/config.json`
  - Dynamic color profile adaptation (TrueColor ➔ ANSI 256 ➔ ANSI 16 ➔ plain ASCII) for seamless compatibility across macOS, Windows, Linux, and Termux
  - Precise ANSI-aware character width and safe truncation via `x/ansi` to prevent escape sequence corruption and preserve selection backgrounds
- **i18n Internationalization Support** — Full bilingual (English & Simplified Chinese) support across TUI and CLI:
  - Automatic language detection from system environment (`$LC_ALL`, `$LC_MESSAGES`, `$LANG`, `CTTY_LANG`, macOS `AppleLocale`, Windows Win32 API, Android `getprop`)
  - Configurable in `~/.config/ctty/config.json` via `"language": "zh_CN"` (or `"en"`, `"auto"`)
  - Command-line override via `--lang zh` or `--lang en`
  - Complete translations for SSH host list, Serial Device Manager, SFTP file browser, search bars, help menus, status/relative time strings, host details, and delete confirmation dialogs
- **Interactive Settings Modal (`S` key)** — Dedicated settings & preferences screen in TUI to configure Interface Language (Auto / 简体中文 / English), Automatic Update Checking, and ESC Key Behavior, with instant auto-save to `~/.config/ctty/config.json`
- **CLI `ctty sftp <host>` Command** — Direct entrypoint to open the SFTP file browser TUI for a specified host with full shell tab completion
- **Termux (Android) install support** — `install/unix.sh` auto-detects Termux (via `$PREFIX`/`$TERMUX_VERSION`), installs to `$PREFIX/bin`, and skips `sudo`

### Fixed

- **TUI Sort Mode Cycling** — Fixed `s` key cycling to loop through all 4 columns (`Name ↓` ➔ `Hostname ↓` ➔ `Tags ↓` ➔ `Last Login ↓`) instead of only toggling between first and last; added column sort indicators for Hostname and Tags
- **TUI & CLI Search Filtering** — Fixed an issue where viewport height calculation truncated matching search results; improved multi-word search intersection and added `#` prefix support for tag searches

## [0.2.0]  - 2026-08-14

### Added

- **SFTP file transfer support** — full-featured SFTP browser with:
  - Remote and local file browsing
  - Upload/download with progress and cancel
  - **Search functionality (`/` key) for both remote and local files**
  - Two-line help for better readability
  - Clear [LOCAL] and [REMOTE] labels (no confusing emoji)
  - Error handling with friendly messages
  - **Upload progress display (same as download)**
  - **Cancel message shows filename instead of generic "Download cancelled"**
  - **Search input with real-time filtering**
  - **Consistent search behavior across SSH, Serial, and SFTP**

## [0.1.0] - 2026-08-13

### Added

- **Serial connection support** — new `serialconfig` package with device config storage (`~/.config/ctty/serial.json`), port enumeration, and serial connection bridge via `tea.ExecCommand`
- **Serial TUI device list** — auto-detected available ports with saved devices at top; detected ports listed with default settings (115200 8N1)
- **Serial device add form** — name, device path (`←/→` to pick from detected ports), baud rate, data bits, parity, stop bits
- **Serial parameter edit form** — tweak parameters before connecting; baud rate supports direct input or `←/→` to cycle presets (9600/19200/38400/57600/115200/230400/460800/921600)
- **`t` keybind** — open serial device manager from SSH host list
- **Help page updated** — serial shortcuts added to help screen
- **Chinese README** — `README_CN.md` with full translation
