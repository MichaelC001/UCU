package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ucu/internal/agents"
	"ucu/internal/browser"
	"ucu/internal/fileutil"
	"ucu/internal/l10n"
	"ucu/internal/platform"
)

type browserSetup struct {
	mu     sync.Mutex
	viewMu sync.Mutex
	cancel context.CancelFunc
	failed bool
}

type extensionTarget struct {
	browser.InstallTarget
	info      platform.AppInfo
	installed bool
	running   bool
}

func sameBrowser(info platform.AppInfo, app platform.App) bool {
	return platform.Identity(app.BundleID, app.Path) == platform.Identity(info.BundleID, info.Path)
}

func (t extensionTarget) matches(pid int) bool {
	app, ok := platform.AppByPID(pid)
	return ok && sameBrowser(t.info, app)
}

func extensionBrowser(links []browser.SetupLink) extensionTarget {
	apps, _ := platform.Apps()
	def, _ := platform.URLHandler("https://example.com")
	var chosen extensionTarget
	rank := 0
	for _, target := range browser.InstallTargets() {
		info, ok := platform.FindApp(target.App)
		if !ok {
			continue
		}
		t := extensionTarget{InstallTarget: target, info: info, installed: target.HasExtension()}
		for _, app := range apps {
			if sameBrowser(info, app) {
				t.running = true
				break
			}
		}
		score := 1
		if def.Path != "" && platform.Identity(info.BundleID, info.Path) == platform.Identity(def.BundleID, def.Path) {
			score += 1
		}
		if t.installed {
			score += 2
		}
		for _, link := range links {
			if link.NeedsReload && t.matches(link.PID) {
				score += 4
				break
			}
		}
		if score > rank {
			chosen, rank = t, score
		}
	}
	return chosen
}

func (d *daemon) extensionView() (platform.ExtensionView, extensionTarget) {
	var view platform.ExtensionView
	d.browserSetup.mu.Lock()
	busy, failed := d.browserSetup.cancel != nil, d.browserSetup.failed
	d.browserSetup.mu.Unlock()
	if busy {
		return platform.ExtensionView{State: l10n.T("Setting Up…"), Button: l10n.T("Cancel"), Action: "cancel"}, extensionTarget{}
	}
	links := d.eng.Browser.SetupLinks()
	var ready, outdated bool
	for _, link := range links {
		ready = ready || !link.NeedsReload
		outdated = outdated || link.NeedsReload
	}
	if ready && !outdated {
		return platform.ExtensionView{State: l10n.T("Extension Connected")}, extensionTarget{}
	}
	target := extensionBrowser(links)
	switch {
	case outdated, target.installed && target.running:
		view = platform.ExtensionView{State: l10n.T("Needs Refresh"), Button: l10n.T("Refresh"), Action: "refresh"}
	case target.installed:
		return platform.ExtensionView{State: l10n.T("Not Connected"), Button: l10n.T("Open Browser"), Action: "launch"}, target
	case ready:
		return platform.ExtensionView{State: l10n.T("Extension Connected")}, target
	default:
		view = platform.ExtensionView{State: l10n.T("Not Installed"), Button: l10n.T("Install"), Action: "install"}
	}
	if target.App == "" {
		return platform.ExtensionView{State: view.State}, target
	}
	if failed || view.Action == "install" && (d.ctl.Paused() || len(agents.BrowserInstallers()) == 0) {
		view.Button, view.Action = l10n.T("Open Extensions"), "manual"
		if failed {
			view.State = l10n.T("Setup Incomplete")
		}
	}
	return view, target
}

func (d *daemon) updateExtensionView() {
	d.browserSetup.viewMu.Lock()
	defer d.browserSetup.viewMu.Unlock()
	view, _ := d.extensionView()
	d.ctl.SetExtensionView(view)
}

func (d *daemon) watchExtensionView() {
	d.updateExtensionView()
	for range time.Tick(3 * time.Second) {
		d.updateExtensionView()
	}
}

func (d *daemon) cancelBrowserSetup() {
	d.browserSetup.mu.Lock()
	defer d.browserSetup.mu.Unlock()
	if d.browserSetup.cancel != nil {
		d.browserSetup.cancel()
	}
}

func (d *daemon) browserSetupAction(action string) {
	if action == "cancel" {
		d.cancelBrowserSetup()
		return
	}
	switch action {
	case "install", "refresh", "manual", "launch":
	default:
		return
	}
	view, target := d.extensionView()
	if action != view.Action {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	d.browserSetup.mu.Lock()
	if d.browserSetup.cancel != nil {
		d.browserSetup.mu.Unlock()
		cancel()
		return
	}
	d.browserSetup.cancel = cancel
	d.browserSetup.failed = false
	d.browserSetup.mu.Unlock()
	d.updateExtensionView()
	var err error
	switch {
	case target.App == "":
		err = fmt.Errorf("no supported browser")
	case action == "launch":
		_, _, err = platform.LaunchApp(target.info.Path)
	case action == "manual":
		log.Printf("opening browser extensions in %s", target.info.Name)
		var folder string
		folder, err = prepareBrowserExtension()
		if err == nil {
			err = d.openExtensionSettings(ctx, target, folder, !target.installed)
		}
	default:
		err = d.runBrowserSetup(ctx, target, action)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("browser extension setup: %v", err)
	}
	d.browserSetup.mu.Lock()
	d.browserSetup.failed = err != nil && ctx.Err() != context.Canceled
	d.browserSetup.cancel = nil
	d.browserSetup.mu.Unlock()
	cancel()
	d.updateExtensionView()
}

func (d *daemon) openExtensionSettings(ctx context.Context, target extensionTarget, folder string, showFolder bool) error {
	pageErr := d.eng.OpenExtensionPage(ctx, target.info, target.Page)
	if !showFolder || ctx.Err() != nil {
		return pageErr
	}
	_, _, folderErr := platform.LaunchApp(folder)
	return errors.Join(pageErr, folderErr)
}

func prepareBrowserExtension() (string, error) {
	folder, err := InstallExtension()
	if err != nil || os.Getenv("UCU_HOME") != "" {
		return folder, err
	}
	exe, err := fileutil.Executable()
	if err != nil {
		return folder, err
	}
	return folder, browser.PrepareHost(Dir(), fileutil.CommandLine(exe))
}

func (d *daemon) runBrowserSetup(ctx context.Context, target extensionTarget, action string) error {
	folder, err := prepareBrowserExtension()
	if err != nil {
		return err
	}
	h := d.eng.Browser
	connected := func() bool {
		ready := false
		for _, link := range h.SetupLinks() {
			if !target.matches(link.PID) {
				continue
			}
			if action == "refresh" && link.NeedsReload {
				return false
			}
			ready = ready || !link.NeedsReload
		}
		return ready
	}
	if action == "refresh" {
		h.TryExtensionReload(ctx, target.matches)
		if waitForExtension(ctx, 4*time.Second, connected) {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	candidates := agents.BrowserInstallers()
	if d.ctl.Paused() || len(candidates) == 0 {
		return d.openExtensionSettings(ctx, target, folder, !target.installed)
	}
	if err := d.ctl.Ready(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "ucu-browser-setup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	prompt := browserSetupPrompt(target, folder, action == "refresh")
	for _, candidate := range candidates {
		if ctx.Err() != nil || connected() {
			break
		}
		err = runBrowserInstaller(ctx, connected, func(ctx context.Context) error {
			return candidate.Run(ctx, dir, prompt)
		})
		if err == nil {
			return nil
		}
		if errors.Is(err, errExtensionNotLinked) {
			break // The agent reached the end of its turn. Do not start another turn after a denial or partial install.
		}
		log.Printf("browser extension setup: %s did not complete its turn", candidate.Name)
	}
	if connected() {
		return nil
	}
	return errExtensionNotLinked
}

var errExtensionNotLinked = errors.New("the extension did not connect")

func runBrowserInstaller(ctx context.Context, connected func() bool, run func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			<-done
			return ctx.Err()
		case <-tick.C:
			if connected() {
				cancel()
				<-done
				return nil
			}
		case err := <-done:
			if connected() || err == nil && waitForExtension(ctx, 8*time.Second, connected) {
				return nil
			}
			if err != nil {
				return err
			}
			return errExtensionNotLinked
		}
	}
}

func waitForExtension(ctx context.Context, limit time.Duration, connected func() bool) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for !connected() {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return true
}

func browserSetupPrompt(target extensionTarget, folder string, refresh bool) string {
	steps := "Enable Developer mode, then load the UCU folder with Load unpacked."
	if refresh {
		steps = "If UCU is already listed, enable Developer mode, switch UCU on and click Reload for UCU only. If it is missing, use Load unpacked."
	}
	return strings.TrimSpace(fmt.Sprintf(`
The user asked UCU to set up its browser extension in %s. Use only UCU's desktop tools.
Use %q as the app when opening or operating this browser. Open %s with open_url and new_tab=true. If the browser has just started and shows a different page, you can open that address again once its window is ready.
If an optional welcome or browser sign-in screen gets in the way, you can skip or dismiss it and continue in the same browser. Installing the extension needs no account or sync.
%s
If a folder chooser opens, use the window reported by the click result. The chooser may belong to a separate browser process. If the app name or path matches several processes, use the reported window numbers to find the chooser, and pass its numeric process ID as app and its window number as window. Select this exact folder: %q.
In Edge, Developer mode may be under the left sidebar menu. Leave Developer mode enabled. Keep the setup in the extension page and its folder chooser once the browser is ready.
Respect all permission prompts and stop if denied. Do not interact with other extensions, tabs, or apps. Stop once UCU is loaded and enabled.
`, target.info.Name, target.info.Path, target.Page, steps, filepath.Clean(folder)))
}
