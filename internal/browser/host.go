package browser

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// maxFrame bounds one native message; Chrome itself allows the extension far more.
const maxFrame = 64 << 20

// ReadFrame reads one Chrome native message: a 4-byte length in native byte order, then JSON.
func ReadFrame(r io.Reader) ([]byte, error) {
	var size uint32
	if err := binary.Read(r, binary.NativeEndian, &size); err != nil {
		return nil, err
	}
	if size > maxFrame {
		return nil, fmt.Errorf("native message of %d bytes is too large", size)
	}
	frame := make([]byte, size)
	_, err := io.ReadFull(r, frame)
	return frame, err
}

// WriteFrame writes one Chrome native message.
func WriteFrame(w io.Writer, message []byte) error {
	if err := binary.Write(w, binary.NativeEndian, uint32(len(message))); err != nil {
		return err
	}
	_, err := w.Write(message)
	return err
}

// LinkOp is the daemon request that makes a connection the extension's link.
const LinkOp = "browser_link"

// RunHost is the native messaging host: Chrome starts it for the extension, and it
// relays between Chrome (stdin, stdout) and the daemon's socket. hello is the request
// (LinkOp) that makes a daemon connection the link, sent first on each. It never starts
// a daemon. While none runs it keeps trying, so the extension is linked within moments
// of a daemon starting; it exits when Chrome closes its end.
func RunHost(socketPath string, hello []byte, in io.Reader, out io.Writer) {
	var mu sync.Mutex
	var daemon net.Conn
	var outMu sync.Mutex
	hello = append(hello, '\n')

	go func() {
		for {
			conn, err := net.DialTimeout("unix", socketPath, time.Second)
			if err == nil {
				if _, err = conn.Write(hello); err == nil {
					mu.Lock()
					daemon = conn
					mu.Unlock()
					lines := bufio.NewScanner(conn)
					lines.Buffer(make([]byte, 0, 64<<10), maxFrame)
					for lines.Scan() {
						outMu.Lock()
						err := WriteFrame(out, lines.Bytes())
						outMu.Unlock()
						if err != nil {
							os.Exit(0) // Chrome is gone
						}
					}
					mu.Lock()
					daemon = nil
					mu.Unlock()
				}
				conn.Close()
			}
			time.Sleep(1500 * time.Millisecond)
		}
	}()

	for {
		frame, err := ReadFrame(in)
		if err != nil {
			return
		}
		mu.Lock()
		conn := daemon
		mu.Unlock()
		if conn != nil {
			_, _ = conn.Write(append(frame, '\n'))
		}
	}
}

// Install puts the extension where Chrome can load it from and tells Chrome which program
// is its native messaging host. bundled is the extension shipped with this build and host
// the ucu binary Chrome should start. It returns the folder to load in chrome://extensions.
func Install(home, bundled, host string, registerWithChrome bool) (string, error) {
	dir := filepath.Join(home, "chrome-extension")
	if err := syncDir(bundled, dir); err != nil {
		return dir, err
	}
	if !registerWithChrome {
		return dir, nil
	}
	support, err := os.UserConfigDir() // ~/Library/Application Support
	if err != nil {
		return dir, err
	}
	// Other Chromium browsers keep the same layout under their own folder.
	chrome := filepath.Join(support, "Google", "Chrome")
	if _, err := os.Stat(chrome); errors.Is(err, fs.ErrNotExist) {
		return dir, nil // Chrome has not run on this Mac
	} else if err != nil {
		return dir, err
	}
	return dir, WriteHostManifest(filepath.Join(chrome, "NativeMessagingHosts"), host)
}

// WriteHostManifest registers host as the extension's native messaging host in dir.
func WriteHostManifest(dir, host string) error {
	manifest, _ := json.MarshalIndent(map[string]any{
		"name":            HostName,
		"description":     "UCU",
		"path":            host,
		"type":            "stdio",
		"allowed_origins": []string{"chrome-extension://" + ExtensionID + "/"},
	}, "", "  ")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, HostName+".json"), append(manifest, '\n'), 0o644)
}

// syncDir makes dst hold the same files and folders as src (the extension's _locales is
// a folder), rewriting only what differs and removing what src no longer has. The manifest
// goes last: the extension reloads itself when its manifest changes (background.js), and by
// then every other file is in place.
func syncDir(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("the extension shipped with this build was not found at %s", src)
	}
	const manifest = "manifest.json"
	copyFile := func(rel string) error {
		data, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, data) {
			return nil
		}
		return os.WriteFile(target, data, 0o644)
	}
	keep := map[string]bool{}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		keep[rel] = true
		switch {
		case d.IsDir():
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		case rel == manifest:
			return nil
		}
		return copyFile(rel)
	})
	if err != nil {
		return err
	}
	err = filepath.WalkDir(dst, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dst, path)
		if keep[rel] {
			return nil
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	return copyFile(manifest)
}
