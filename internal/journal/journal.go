// Package journal keeps the action log: one JSON line per tool call, so the user can see
// afterwards what each agent did. Typed text and written values are recorded only as
// their length, and page addresses without their query, since they may hold secrets.
package journal

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"ucu/internal/platform"
)

// Entry is one tool call.
type Entry struct {
	Time    time.Time      `json:"time"`
	Session string         `json:"session"`
	Client  string         `json:"client"`
	Tool    string         `json:"tool"`
	Args    map[string]any `json:"args,omitempty"`
	OK      bool           `json:"ok"`
	Summary string         `json:"summary"` // what happened, and the verdict when there is one
	Millis  int64          `json:"ms"`
}

// Journal appends entries to a file, starting a new file past maxSize (the previous
// one is kept as .1).
type Journal struct {
	mu   sync.Mutex
	path string
}

const maxSize = 4 << 20

func Open(path string) *Journal { return &Journal{path: path} }

// Add records a call. Logging never fails a call; errors are ignored.
func (j *Journal) Add(e Entry) {
	if j == nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if info, err := os.Stat(j.path); err == nil && info.Size() > maxSize {
		_ = os.Rename(j.path, j.path+".1")
	}
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// Redact keeps the arguments that say where and how an agent acted, without the text it
// typed or wrote, at any depth (a batch holds its steps' arguments).
func Redact(raw json.RawMessage) map[string]any {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return nil
	}
	redact(args)
	return args
}

func redact(v any) {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			redact(x)
		}
	case map[string]any:
		for k, x := range v {
			s, isText := x.(string)
			name := strings.ToLower(k) // the tools read their arguments in any case
			switch {
			case isText && name == "key":
				v[k] = Keys(s)
			case isText && (name == "text" || name == "value" || name == "message" || name == "code"):
				v[k] = typedChars(len([]rune(s)))
			case isText && name == "url":
				v[k] = cleanURL(s)
			default:
				redact(x)
			}
		}
	}
}

// Keys is a sequence of keys without the characters it types, as a password may be sent one key
// at a time, or all of it as if it were one. Only keys known by name and shortcuts stay: they
// tell what was done.
func Keys(spec string) string {
	var out []string
	typed := 0
	put := func() {
		if typed > 0 {
			out = append(out, typedChars(typed))
			typed = 0
		}
	}
	for _, k := range strings.Fields(spec) {
		if n := typedBy(k); n > 0 {
			typed += n
			continue
		}
		put()
		out = append(out, k)
	}
	put()
	return strings.Join(out, " ")
}

var modifiers = map[string]bool{"cmd": true, "command": true, "super": true, "meta": true, "ctrl": true, "control": true,
	"alt": true, "option": true, "opt": true, "shift": true, "fn": true}

// tellsKey is whether a key is a named one or a shortcut, rather than a character.
func tellsKey(k string) bool {
	name, shortcut := k, false
	for {
		m, rest, ok := strings.Cut(name, "+")
		if !ok || rest == "" || m == "" {
			break
		}
		m = strings.ToLower(m)
		if !modifiers[m] {
			return false
		}
		// With Option alone a Mac types another character.
		typing := m == "shift" || m == "fn" || runtime.GOOS == "darwin" && (m == "alt" || m == "option" || m == "opt")
		name, shortcut = rest, shortcut || !typing
	}
	if _, ok := platform.NamedKeys[strings.ToLower(name)]; ok {
		return true
	}
	return shortcut && len([]rune(name)) == 1
}

// cleanURL drops what may hold a secret from an address: its query, fragment and user.
// An address that does not parse (host:port/path) is cut at its query.
func cleanURL(s string) string {
	host, _, _ := strings.Cut(s, "?")
	host, _, _ = strings.Cut(host, "#")
	if at := strings.LastIndex(host, "@"); at >= 0 && !strings.Contains(host[:at], "/") {
		s = s[at+1:]
	}
	if u, err := url.Parse(s); err == nil {
		u.RawQuery, u.Fragment, u.User = "", "", nil
		return u.String()
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	return s
}

// addresses finds the web addresses in a result (a page read starts with its address).
var addresses = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// Summarize fits a result's gist (what the call did and its verdict, in one line) to the
// log: addresses without their query, at most 300 characters.
func Summarize(gist string) string {
	out := addresses.ReplaceAllStringFunc(gist, cleanURL)
	if r := []rune(out); len(r) > 300 {
		out = string(r[:300]) + "…"
	}
	return out
}

// Reader reads a journal from where it stopped last time, so following it sees every
// call once, in the order calls finished (a long call is written after shorter ones that
// started later). It finishes the previous file when the journal was rotated.
type Reader struct {
	path   string
	file   os.FileInfo // the file offset is in
	offset int64
}

func NewReader(path string) *Reader { return &Reader{path: path} }

// Read returns the entries added since the last Read: the whole journal the first time.
func (r *Reader) Read() ([]Entry, error) {
	info, err := os.Stat(r.path)
	if err != nil {
		return nil, err
	}
	var out []Entry
	if r.file != nil && !os.SameFile(info, r.file) {
		if old, err := os.Stat(r.path + ".1"); err == nil && os.SameFile(old, r.file) {
			out, _, _ = readFrom(r.path+".1", r.offset)
		}
		r.offset = 0
	}
	r.file = info
	entries, end, err := readFrom(r.path, r.offset)
	r.offset = end
	return append(out, entries...), err
}

// readFrom reads the complete lines from offset on; a line still being written is left
// for the next read.
func readFrom(path string, offset int64) ([]Entry, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	var out []Entry
	br := bufio.NewReaderSize(f, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil { // EOF, with or without a partial line
			return out, offset, nil
		}
		offset += int64(len(line))
		var e Entry
		if json.Unmarshal(line, &e) == nil {
			out = append(out, e)
		}
	}
}

// Format renders an entry as one line for `ucu log`.
func Format(e Entry) string {
	mark := "✓"
	if !e.OK {
		mark = "✗"
	}
	var args []string
	for _, k := range []string{"app", "window", "element", "x", "y", "key", "path", "url", "text", "value", "action", "direction", "message"} {
		if v, ok := e.Args[k]; ok {
			args = append(args, fmt.Sprintf("%s=%v", k, v))
		}
	}
	return fmt.Sprintf("%s %-12s %-16s %s  %s %s (%d ms)", e.Time.Local().Format("01-02 15:04:05"),
		e.Client, e.Tool, strings.Join(args, " "), mark, e.Summary, e.Millis)
}
