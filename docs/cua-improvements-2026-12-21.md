# Cua Driver Comparison Improvements Checklist (2026-12-21)

Temporary tracking checklist for the 8 improvements. Remove this file before final merge and note removal in the commit message.

- [x] **1. Mac native document dirty-marking & single-line bound text field commit**
  - Verified pre-fix failure on `TestSetValueSwiftUIBinding`, `TestSetValueSingleLineCommitsWithoutSubmit`, `TestDocumentDirtyAfterAXWrite` (against `a755f33`), and on `TestSetValueFormattedFieldNoSecondOverwrite`, `TestSetValueValidatedFieldRefusingEndEditingReportsUncertain`, `TestDocumentWindowMaxLengthFieldNoDeletion` (against `e0451dc`).
  - Added net-zero space+delete document dirty-marking (restricted to `AXTextArea` in file-backed or untitled document windows) with verified caret collapse, exact UTF-16 space insertion confirmation before Delete, multi-window key routing restoration, strict AppKit loctable `"Edited"` title verification, and single stat-gated disk check (reporting `Partial`/not confirmed otherwise).
  - Routed Mac native non-password single-line text fields (`AXTextField`, `AXSearchField`, `AXComboBox`) in `set_value` through verified UTF-16 selection, guarded non-IME unicode key input, and three-state focus-verified Tab/AXUnfocus commit without pressing Return or activating default buttons; never falls back to whole-field `AXSetValue` overwrite once edit keys were sent.
  - Guarded user takeover and IME composition across `type_text` focus, multi-line `writePlainLines`, `typeRunes`, `markDocumentEdited`, and `setSingleLineByEdit`; added platform loctable title tests, engine unit tests, and untitled document e2e test. Pending Astra re-review before merge.

- [x] **2. Slim tool catalog, on-demand MCP guide resources, and consecutive single-step nudge**
  - Kept all 34 tools and all parameters intact; reduced tools JSON from 29,903 to 19,993 chars and instructions to 376 chars (Codex combined = 32,777 chars, well under 40,000).
  - Added MCP `resources/list` and `resources/read` serving 4 embedded guides (`ucu://guides/run-script`, `gestures`, `browser`, `troubleshooting`) shared with `help("examples")`.
  - Added per-session consecutive single-step action nudge (`nudgeTracker`) recommending `run_script` or `batch` after 2 consecutive single steps and every 3 thereafter (reset on compound calls, 60s gap, or `EndSession`; skipped in batch/script or on error).
  - Documented the new three-tier tool description structure in `docs/design.md` and `DETAILS.md`.
  - Verified with `internal/mcp` and `internal/engine` unit tests + Windows cross-vet.

- [x] **3. Non-blocking cursor flight & optional lossy JPEG screenshot compression**
  - Removed pre-action blocking wait in `moveCursor` (`timeout_ms = 0` on both macOS and Windows) while keeping cursor appearance, cubic Bezier curve, and tip alignment intact; deferred click ripple to arrival when an action completes while still in flight.
  - Added optional JPEG screenshot compression (`screenshot_format`, `screenshot_quality`, config/env `UCU_SCREENSHOT_FORMAT`/`UCU_SCREENSHOT_QUALITY`, `auto` mode), preserving lossless PNG for internal OCR, pixel diffing, password dot detection, and annotation.
  - Auto-detected image MIME type (`image/jpeg` vs `image/png`) in MCP server and file extension in CLI/recorder.
  - Verified with `internal/engine` (`TestEncodeOutputImage`, PNG 483 KB -> JPEG q85 137 KB), `internal/mcp` (`TestToolResultImageMIME`, `TestToolCatalogBudget`), e2e `TestMCPJPEGAndOCR` & `TestSwiftUI` (also observed ~29% wall-clock speedup on `TestAppKit` steps vs v0.4.6), and `GOOS=windows go vet ./...`.

- [x] **4. Mac AX background hover (`AXShowAlternateUI`) & Windows unowned tooltip reading**
  - Mac: exposed `ShowAlternateUI` in element listings; added `AXHover`/`AXUnhover` walking up to 6 ancestors, collapsing any previously expanded element via `AXShowDefaultUI` on the next hover, registry drop, or `EndSession`, and verifying element tree changes within 400 ms before treating background hover as succeeded (falling back smoothly to real pointer otherwise).
  - Windows: added `tooltip_windows.go` reading visible unowned tooltips on the target window's UI thread (`tooltips_class32` and custom tooltip classes excluding shadows) via 100 ms `SendMessageTimeoutW` `WM_GETTEXT`, deduplicating and appending them as read-only `AXHelpTag` nodes in window snapshots.
  - Verified Mac e2e `TestBackgroundHoverAX` (14.91s, undisturbed), `TestAddressesReachTheSystemWhole`, `GOOS=windows go vet ./...`, and Windows amd64 test binary build (`TestIsTooltipClass`, `TestUnownedTooltipRead`, ready for Windows Test conversation).

- [x] **5. Windows hidden Chromium helper window guard during background UIA actions**
  - Added `SetWindowLongPtrW` / `setExStyle` in `win32_windows.go` and `guardHiddenChromium` in `front_windows.go` (`shielded()`), disabling and marking `WS_EX_NOACTIVATE` on hidden (`!visible`) same-process `Chrome_WidgetWin_*` and `Chrome_RenderWidgetHostHWND` helper windows only, with idempotent deferred restoration and zero effect on visible browser windows.
  - Added `TestIsChromiumHelperClass` and `TestHiddenChromiumGuard` in `front_windows_test.go`; verified `TestAddressesReachTheSystemWhole` and Windows amd64 cross-compile (`go vet` + `go test -c`), ready for real Windows execution via Windows Test conversation.

- [x] **6. Mac covered native popup button silent selection & unowned popup host lookup**
  - Mac covered native `AXPopUpButton`: added `ucu_window_rect_covered` and `ucu_choose_item_silent` (non-space ASCII prefix type-ahead with non-IME key events, multi-window key routing restoration, unexpected menu/panel guard, and readback verification over AppKit's ~1 s commit window) before falling back smoothly to the menu-open path.
  - Mac unowned popup windows: added `ucu_popup_host_window` (bounded 300 ms center hit test + 40-level ancestor walk + SkyLight parent fallback) wired into both `ucu_ax_snapshot` (`Snapshot.HostWindow`) and `windowIn` (`Window.PopupOf`).
  - Verified with `TestCoveredPopupSilentSelect` (`menuOpens == 0`, 13.64s, undisturbed), `TestUnownedPopupHostLookup` (`popup -> host` resolved, 3.50s, undisturbed), and `GOOS=windows GOARCH=amd64 go vet ./internal/platform ./internal/engine`.

- [x] **7. Unattended isolated VM/Sandbox regression runner & 8-check zero-disturbance sentinel**
  - Expanded Mac e2e sentinel (`watch.swift` + `harness_test.go`) and Windows sentinel (`front.ps1` + `fgwatch.ps1`) to cover all 8 zero-disturbance checks: focus loss, activation change, window raise/Z-order (true below-to-above transition), real pointer drift >1 px (strict mode), clipboard change (`NSPasteboard.changeCount` / `GetClipboardSequenceNumber`), Space/desktop switch, unexpected popup on user app, and dual-use concurrent user typing loss/misdirection (`TestSentinelDualUseTyping`).
  - Added unattended macOS VM runner `scripts/vm-e2e-macos.sh` reusing existing local Tart images (APFS CoW clone with offline guest `TCC.db` provisioning, host-prebuilt arm64 `ucu`/`e2e.test`/cached Swift fixtures, headless `--no-graphics` Aqua execution, non-indexed directory outside Documents, auto-cleanup).
  - Verified live in headless macOS 27.3 (`26C62`) VM (`UCU_E2E_FOCUS=1 UCU_E2E_STRICT_SENTINEL=1`): 12/12 applicable tests passed (including `TestSentinelDualUseTyping`, `TestSentinelBackgroundChecks`, `TestBackgroundHoverAX`, `TestCoveredPopupSilentSelect`, `TestUnownedPopupHostLookup`, and 7 document/single-line tests; 2 IME-only tests cleanly skipped in vanilla English VM and passed on host Mac with Pinyin IME), 359 MB transient disk delta, clone and temporary VM directory removed.
  - Added Windows Sandbox runner (`test/windows/sandbox/run-sandbox.ps1`, `sandbox-entry.ps1`) packaged with `make windows-tests-all`; Windows real-machine verification passed items 3, 4, 5, installer, and updated sentinel scripts (`front.ps1`/`fgwatch.ps1`), while Windows Sandbox itself was not enabled on the test PC (requires admin + reboot).

- [x] **8. Mac first-run permission guide panel docked beneath System Settings**
  - Added `permission_guide.m` with a non-activating Liquid Glass floating panel (`UCUGuidePanel`) that tracks System Settings at 30 Hz via permissionless `CGWindowListCopyWindowInfo`, narrows to `[340, 480]` pt centered 8 pt below System Settings (flipping 8 pt above near the screen bottom, resting at the bottom-right corner if System Settings is absent).
  - Polls permissions at 1 Hz, auto-advancing through Accessibility -> Screen Recording -> Input Monitoring (auto-opening the next System Settings pane once the previous switch is toggled on) and fading out cleanly after all permissions are granted; disabled automatically under `UCU_HOME` isolated test runs.
  - Added Simplified Chinese translations (`go test ./internal/l10n/` PASS), unit-tested dock geometry (`TestPermissionGuideDockFrame` PASS), and generated offscreen light/dark en/zh-Hans previews via `make guide-preview` (ready to send to coordinator for user approval before merge).
