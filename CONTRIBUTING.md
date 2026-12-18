# Contributing

English | [简体中文](CONTRIBUTING.zh-CN.md)

## Building from source

Requires the command line tools of Xcode 26 or later and Go. The interface uses Liquid Glass, which needs the macOS 26 SDK to compile; the app itself runs on macOS 14 and later, with frosted glass before macOS 26.

```bash
make build      # bin/ucu, for development
make test       # unit tests, no interface
make vet
make install    # builds and signs UCU.app, puts it in Applications, links the command to ~/.local/bin/ucu
```

During development, use `bin/ucu`; its daemon has the permissions of the app that started it (your terminal, for example), so another terminal or agent app needs granting again.

`make install` replaces the downloaded UCU. It signs UCU.app with the team's Developer ID, the signature of the download, so the permissions granted to UCU are kept across installs. That needs the team's Apple Development certificate in the keychain and the team's Apple account signed in to Xcode: the Developer ID certificate is held by Apple, which signs over the network (`scripts/devid.sh`). Without them, `make app` signs ad hoc and the permissions have to be granted again after each build.

UCU keeps its settings, logs and recordings in `~/Library/Application Support/com.infinite-explorations.UCU`. The bundle identifier (also the data folder's name), browser host name, extension key and command name are in `internal/identity/identity.env`.

Releases: `scripts/release.sh` signs the same way, has Apple notarize the app, and produces `dist/UCU.zip` and `dist/UCU.dmg` for Mac. It also builds the unsigned Windows installer, `dist/UCU-Setup-amd64.exe`. Use `make windows-release` to build and scan only the Windows installer.

## Tests

```bash
make test                 # unit tests, no interface
test/e2e/setup.sh         # downloads Chrome for Testing and Electron (once)
make e2e                  # end-to-end tests: opens test windows on screen
```

While working on a change, run only what it touches: `make test PKG=./internal/engine/ RUN=TestParseKey`, `make e2e RUN='TestAppKit|TestSwiftUI'`. Run everything once before a release. Builds and tests pass `-trimpath`, so every checkout of the repository shares Go's build cache; the end-to-end fixtures are compiled once and kept in `~/Library/Caches/ucu-e2e-fixtures` by the hash of their source.

The Windows build is cross-compiled on the Mac: `make windows` produces `bin/windows`, `make windows-test PKG=...` builds Windows test programs; [docs/windows.md](docs/windows.md) (in Chinese) says how to test on a Windows PC.

The end-to-end tests drive real apps of these kinds:
- an AppKit test app, including a custom-drawn canvas with no accessibility information;
- a SwiftUI test app, checking that text really reaches its data model;
- web pages in Chrome for Testing, Electron and WebKit (a test app with an embedded WKWebView).

Only the state the test apps record themselves and the events the pages report count as results. A watcher process meanwhile checks four things:
- no test app was activated;
- the keyboard focus did not move;
- the input source did not change;
- the real mouse did not move.

The end-to-end tests use a daemon and settings of their own (`UCU_HOME`), so your approvals are untouched; the tests of approval, countdowns, handing steps to the user and pausing press the buttons on ucu's panels through accessibility.

By default only the tests that do not move the focus run, so you can keep using the Mac. `UCU_E2E_BIN` picks the program to test, the installed `/Applications/UCU.app/Contents/MacOS/ucu` for example. Tests that move the focus (the foreground fallback, opening menus, new tabs, launching Chrome, which brings itself forward) need `UCU_E2E_FOCUS=1`; run them when you are not using the Mac. `UCU_E2E_RECORD=1` also records the cursor's motion into `bin/cursor-motion.png`. The test windows go to a second display when there is one; where web pages read empty there (seen on a MacBook's built-in screen next to a main display, 2026-12-17), set `UCU_E2E_ORIGIN="x,y"` to a point on the main display, such as `10,40`.

## Conventions

- One change per commit, with a message that says what changed and why. Include screenshots for interface changes.
- Keep personal information (names, email addresses, local paths, certificate names) out of commits; `scripts/check-public.sh install` installs the check that runs before a push.
- The interface follows the system language and falls back to English. To add a language, copy `packaging/l10n/zh-Hans.lproj`, translate the right-hand side of each line, then run `go test ./internal/l10n/`; no code changes. See [docs/localization.md](docs/localization.md) (in Chinese).
- What each file does is in [DETAILS.md](DETAILS.md), plans in [TODO.md](TODO.md), design notes in [docs/design.md](docs/design.md) (all in Chinese).
- Contributions are released under the MIT license.
