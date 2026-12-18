package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"ucu/internal/fileutil"
	"ucu/internal/l10n"
)

// wsl is what UCU knows of the Linux systems. Looking does not start a system that is not
// running: what was seen of it last counts, and is kept in a file between runs.
var wsl struct {
	mu   sync.Mutex
	seen map[string]map[string]seat // a system's id in the registry -> agent -> its state

	work sync.Mutex // one look or connection at a time
}

func wslFile() string { return filepath.Join(Dir, "wsl.json") }

// seenWSL is what is known so far; wsl.mu is held.
func seenWSL() map[string]map[string]seat {
	if wsl.seen == nil {
		wsl.seen = map[string]map[string]seat{}
		if b, err := os.ReadFile(wslFile()); err == nil {
			_ = json.Unmarshal(b, &wsl.seen)
		}
	}
	return wsl.seen
}

func noteWSL(id string, seats map[string]seat) {
	wsl.mu.Lock()
	defer wsl.mu.Unlock()
	if maps.Equal(seenWSL()[id], seats) {
		return
	}
	wsl.seen[id] = seats
	if b, err := json.MarshalIndent(wsl.seen, "", "  "); err == nil {
		_ = fileutil.WriteWhole(wslFile(), b)
	}
}

// elsewhere adds the Linux systems to an agent of Windows'. With several they go by name.
func elsewhere(a Agent) Agent {
	systems := linuxSystems()
	if len(systems) == 0 {
		return a
	}
	wsl.mu.Lock()
	defer wsl.mu.Unlock()
	var places []Place
	for _, id := range slices.SortedFunc(maps.Keys(systems), func(x, y string) int { return strings.Compare(systems[x], systems[y]) }) {
		name := "WSL"
		if len(systems) > 1 {
			name = l10n.F("WSL (%s)", systems[id])
		}
		seats, seen := seenWSL()[id]
		switch {
		case !seen:
			places = append(places, Place{name, placeUnseen})
		case seats[a.ID].Installed:
			places = append(places, Place{name, seats[a.ID].state()})
		}
	}
	return a.withPlaces(places)
}

// linuxSystems lists the Linux systems WSL has, name by id, from the registry: asking
// wsl.exe on a computer without WSL offers to install it. The systems Docker and the like
// make for themselves are not anyone's to work in.
func linuxSystems() map[string]string {
	const lxss = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	out := map[string]string{}
	k, err := registry.OpenKey(registry.CURRENT_USER, lxss, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return out
	}
	defer k.Close()
	ids, _ := k.ReadSubKeyNames(-1)
	for _, id := range ids {
		sub, err := registry.OpenKey(k, id, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, err := sub.GetStringValue("DistributionName")
		sub.Close()
		if err != nil || slices.ContainsFunc([]string{"docker-desktop", "rancher-desktop", "podman-"}, func(tool string) bool {
			return strings.HasPrefix(name, tool)
		}) {
			continue
		}
		out[id] = name
	}
	return out
}

func wslCommand(ctx context.Context, args ...string) *exec.Cmd {
	dir, _ := windows.GetSystemDirectory()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "wsl.exe"), args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1") // or its own output is UTF-16
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	return cmd
}

// runningSystems keeps the systems that are running.
func runningSystems(ctx context.Context, systems map[string]string) map[string]string {
	out := map[string]string{}
	if len(systems) == 0 {
		return out
	}
	// With none running it says so in the user's language, and fails.
	b, _ := wslCommand(ctx, "--list", "--running", "--quiet").Output()
	var names []string
	for line := range strings.Lines(wslText(b)) {
		names = append(names, strings.TrimSpace(line))
	}
	for id, name := range systems {
		if slices.Contains(names, name) {
			out[id] = name
		}
	}
	return out
}

// wslText reads wsl.exe's own output; one too old for WSL_UTF8 writes UTF-16.
func wslText(b []byte) string {
	if !bytes.Contains(b, []byte{0}) {
		return string(b)
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(units))
}

func shellIn(system string) linuxShell {
	return func(ctx context.Context, script string) ([]byte, error) {
		cmd := wslCommand(ctx, "--distribution", system, "--exec", "/bin/sh", "-s")
		var said bytes.Buffer
		cmd.Stdin, cmd.Stderr = strings.NewReader(script), &said
		out, err := cmd.Output()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return out, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.As(err, &exit) && linuxErrors[exit.ExitCode()] != "":
			return nil, errors.New(linuxErrors[exit.ExitCode()])
		}
		return nil, fmt.Errorf("%w: %.500s", err, strings.TrimSpace(wslText(said.Bytes())))
	}
}

func windowsCodex() string {
	home, _ := os.UserHomeDir()
	return filepath.Dir(codexConfig(home))
}

// lookElsewhere reads the agents' settings in the Linux systems now running.
func lookElsewhere() {
	wsl.work.Lock()
	defer wsl.work.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for id, name := range runningSystems(ctx, linuxSystems()) {
		if s, err := readLinux(ctx, shellIn(name)); err == nil {
			noteWSL(id, s.seats(windowsCodex()))
		}
	}
}

// connectElsewhere adds ucu to an agent in every Linux system that has it, starting those that
// are not running.
func connectElsewhere(agent string) error {
	wsl.work.Lock()
	defer wsl.work.Unlock()
	var failed error
	for id, name := range linuxSystems() {
		if err := connectIn(id, name, agent); err != nil {
			failed = errors.Join(failed, fmt.Errorf("in WSL's %s: %w", name, err))
		}
	}
	return failed
}

func connectIn(id, name, agent string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	sh, codex := shellIn(name), windowsCodex()
	s, err := readLinux(ctx, sh)
	if err != nil {
		return err
	}
	seats := s.seats(codex)
	noteWSL(id, seats)
	if at := seats[agent]; !at.Installed || at.Connected || at.Disabled {
		return nil
	}
	if agent == "codex" && s.sharesCodex(codex) {
		codexSettingsMu.Lock()
		defer codexSettingsMu.Unlock()
	}
	if err := connectLinux(ctx, sh, s, agent, ucuCommand(), codex); err != nil {
		return err
	}
	if s, err = readLinux(ctx, sh); err == nil {
		noteWSL(id, s.seats(codex))
	}
	return err
}
