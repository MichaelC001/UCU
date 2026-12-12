# The Go toolchain on this machine may be x86_64; build native arm64 binaries regardless.
# Without -trimpath Go keys its build cache by each package's folder, so every worktree
# compiled everything again; with it, worktrees share one cache, and binaries hold no local paths.
GOARCH ?= arm64
GOENV := GOARCH=$(GOARCH) GOFLAGS=-trimpath CGO_ENABLED=1 CC="clang -arch $(GOARCH)" CGO_CFLAGS="-O2 -g -mmacosx-version-min=14.0" CGO_LDFLAGS="-mmacosx-version-min=14.0"

.PHONY: build extension app icon test vet e2e install clean cursor-preview window-preview readme-window site-window window-preview-tool version

# UCU's identity: bundle identifier, browser host, extension key, command, team.
include internal/identity/identity.env

# The version is written once, in internal/version; the app, the extension and the
# release script (make -s version) take it from here.
VERSION := $(shell sed -n 's/^var Version = "\(.*\)"/\1/p' internal/version/version.go)
BUILD := $(shell git describe --always --dirty 2>/dev/null)-$(shell date +%s)
APP := build/UCU.app

# Releases build with LDFLAGS="-s -w" (scripts/release.sh).
build: extension
	$(GOENV) go build -ldflags "-X ucu/internal/version.Version=$(VERSION) -X ucu/internal/version.Build=$(BUILD) $(LDFLAGS)" -o bin/ucu ./cmd/ucu

# The Chrome extension with UCU's key and native messaging host.
extension:
	rm -rf bin/chrome-extension
	mkdir -p bin
	cp -R integrations/chrome bin/chrome-extension
	sed -i '' -e 's|UCU_EXTENSION_KEY|$(UCU_EXTENSION_KEY)|' -e 's|UCU_VERSION|$(VERSION)|' -e 's|UCU_BUILD|$(BUILD)|' bin/chrome-extension/manifest.json
	sed -i '' 's|UCU_BROWSER_HOST|$(UCU_BROWSER_HOST)|' bin/chrome-extension/background.js

# UCU.app holds macOS permissions itself (the daemon is started through LaunchServices).
# It is signed for development here (scripts/sign.sh); install gives it the Developer ID.
app: build
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS
	mkdir -p $(APP)/Contents/Resources
	cp bin/ucu $(APP)/Contents/MacOS/ucu
	cp packaging/AppIcon.icns $(APP)/Contents/Resources/AppIcon.icns
	cp -R packaging/l10n/ $(APP)/Contents/Resources/
	cp -R bin/chrome-extension $(APP)/Contents/Resources/chrome-extension
	sed -e 's/VERSION/$(VERSION)/g' -e 's/UCU_BUNDLE_ID/$(UCU_BUNDLE_ID)/' packaging/Info.plist > $(APP)/Contents/Info.plist
	scripts/sign.sh $(APP)

version:
	@echo $(VERSION)

# Only what a change touches: make test PKG=./internal/engine/ RUN=TestParseKey, make e2e RUN=TestAppKit.
PKG ?= ./...
RUN ?=
test:
	$(GOENV) go test $(if $(RUN),-run '$(RUN)') $(PKG)

vet:
	$(GOENV) go vet ./...

e2e: build
	$(GOENV) go test -tags e2e -count=1 -v $(if $(RUN),-run '$(RUN)') ./test/e2e/

# The system Applications folder when this user can write to it (admin), else ~/Applications.
# The Developer ID signature (scripts/devid.sh, Apple signs it over the network) is the
# download's, so the permissions granted to UCU stay with every install.
APPDIR ?= $(shell [ -w /Applications ] && echo /Applications || echo "$(HOME)/Applications")
CLI := $(HOME)/.local/bin/$(UCU_COMMAND)

# The new app is copied beside the installed one and checked before it takes its place, so an
# interrupted copy leaves the installed UCU as it was.
install: app
	scripts/devid.sh "$(APP)"
	mkdir -p "$(APPDIR)" "$(HOME)/.local/bin"
	rm -rf "$(APPDIR)/UCU.app.new" "$(APPDIR)/UCU.app.old"
	ditto "$(APP)" "$(APPDIR)/UCU.app.new"
	codesign --verify --deep --strict "$(APPDIR)/UCU.app.new"
	[ ! -e "$(APPDIR)/UCU.app" ] || mv "$(APPDIR)/UCU.app" "$(APPDIR)/UCU.app.old"
	mv "$(APPDIR)/UCU.app.new" "$(APPDIR)/UCU.app"
	rm -rf "$(APPDIR)/UCU.app.old" build # one UCU in Spotlight and Launchpad
	ln -sf "$(APPDIR)/UCU.app/Contents/MacOS/ucu" "$(CLI)"

clean:
	rm -rf bin build

# The app icon and the Chrome extension's icons, drawn from the cursor art; the results are committed.
icon:
	mkdir -p bin
	clang -arch $(GOARCH) -fobjc-arc -fmodules -mmacosx-version-min=14.0 -Iinternal/platform \
		packaging/make_icon.m internal/platform/cursor_art.m -framework AppKit -framework QuartzCore -o bin/make-icon
	rm -rf bin/AppIcon.iconset
	bin/make-icon bin/AppIcon.iconset integrations/chrome
	iconutil -c icns bin/AppIcon.iconset -o packaging/AppIcon.icns

# Offscreen render of the agent cursor (no windows, no input) to bin/cursor-preview.png.
cursor-preview:
	mkdir -p bin
	clang -arch $(GOARCH) -fobjc-arc -fmodules -mmacosx-version-min=14.0 -Iinternal/platform \
		test/visual/cursor_preview.m internal/platform/cursor_art.m internal/platform/cursor_motion.m internal/platform/cursor.m \
		-framework AppKit -framework QuartzCore -o bin/cursor-preview
	bin/cursor-preview bin/cursor-preview.png

# The UCU window with made-up data, in both languages, light and dark, to bin/window-preview.
# Nothing shows on screen; the terminal needs the Screen Recording permission.
window-preview: window-preview-tool
	for lang in en zh-Hans; do for look in light dark; do \
		bin/window-preview/draw bin/window-preview/$$lang-$$look.png bin/window-preview/still $$look -AppleLanguages "($$lang)" || exit 1; \
	done; done

# The README's pictures of the window. The version shown is this one, or VERSION=0.2.2. Apps'
# icons follow the Mac's icon style; fixed here, so a picture changes only where UCU did.
readme-window: window-preview-tool
	bin/window-preview/draw docs/images/window.png "" readme -AppleLanguages "(en)" -AppleIconAppearanceTheme ClearDark
	bin/window-preview/draw docs/images/window.zh-CN.png "" readme -AppleLanguages "(zh-Hans)" -AppleIconAppearanceTheme ClearDark

# The web site's pictures of the window, dark, to bin/site-window.
site-window: window-preview-tool
	mkdir -p bin/site-window
	bin/window-preview/draw bin/site-window/window.en.png bin/window-preview/still site -AppleLanguages "(en)" -AppleIconAppearanceTheme ClearDark
	bin/window-preview/draw bin/site-window/window.zh-CN.png bin/window-preview/still site -AppleLanguages "(zh-Hans)" -AppleIconAppearanceTheme ClearDark

window-preview-tool:
	mkdir -p bin/window-preview
	cp -R packaging/l10n/ bin/window-preview/
	clang -arch $(GOARCH) -fobjc-arc -mmacosx-version-min=14.0 -Iinternal/platform -DUCU_VERSION='"$(VERSION)"' test/visual/window_preview.m \
		-framework AppKit -framework QuartzCore -framework CoreImage -framework IOKit -framework UniformTypeIdentifiers \
		-framework ApplicationServices -o bin/window-preview/draw
	swiftc -parse-as-library -O test/visual/window_still.swift -o bin/window-preview/still
