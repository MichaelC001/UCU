package journal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Up to 0.2.5 the log kept every key an agent pressed, and with it a password sent one key at a
// time; a recording kept those it did not know to be for a password field, and named all of them
// in its results. RemoveOldKeys takes them out of what is there already.

// RemoveOldKeys rewrites the log files and the recordings under dir without the keys that type
// characters, once: done is left behind when all of it worked, and the next start tries again
// when not. Nothing may write to the files meanwhile.
func RemoveOldKeys(logs []string, dir, done string) error {
	if _, err := os.Stat(done); err == nil {
		return nil
	}
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	for _, f := range logs {
		keep(rewrite(f, logLine))
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		dir, err = filepath.EvalSymlinks(dir) // WalkDir does not go into a link
		keep(err)
		if err == nil {
			// At any depth: a recording's name may have a slash in it.
			keep(filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
				keep(err) // a folder that cannot be read, and the others go on
				if err == nil && filepath.Base(path) == "steps.jsonl" {
					keep(rewrite(path, stepLine))
				}
				return nil
			}))
		}
	}
	if first != nil {
		return first
	}
	return os.WriteFile(done, nil, 0o600)
}

// rewrite passes each line of a file through change. The new file takes the old one's place
// whole, once it is on the disk: cut short, the old one is as it was.
func rewrite(path string, change func([]byte) []byte) error {
	path, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// One cut short before may have left this, keys and all.
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var out []byte
	for line := range bytes.Lines(old) {
		out = append(out, change(line)...)
	}
	if bytes.Equal(out, old) {
		return nil
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone already once it has taken the old one's place
	_, err = f.Write(out)
	for _, then := range []func() error{f.Sync, f.Close, func() error { return os.Chmod(f.Name(), info.Mode().Perm()&fs.ModePerm) },
		func() error { return os.Chtimes(f.Name(), info.ModTime(), info.ModTime()) }} {
		if e := then(); err == nil {
			err = e
		}
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// logLine is a line of the log without the keys.
func logLine(line []byte) []byte {
	return editStrings(line, func(string) bool { return true }, "summary")
}

// textRoles are fields that tell they are for text, and not for a password.
var textRoles = []string{"AXTextField", "AXTextArea", "AXComboBox"}

// stepLine is a step of a recording without the keys. One character in a field known not to be
// for a password stays, as it does in new recordings: replay needs it. Of several nobody knows
// where the later ones went.
func stepLine(line []byte) []byte {
	var s struct {
		Mark struct {
			Role   string
			Secure bool
		}
	}
	_ = json.Unmarshal(line, &s)
	plain := !s.Mark.Secure && slices.Contains(textRoles, s.Mark.Role)
	return editStrings(line, func(keys string) bool {
		k := strings.Fields(keys)
		return !plain || len(k) != 1 || typedBy(k[0]) != 1
	}, "result")
}

// editStrings replaces the keys among a line's arguments, where remove says so, and in its text
// told under the name result. All else stays byte for byte, also a line that cannot be read.
func editStrings(line []byte, remove func(keys string) bool, result string) []byte {
	type found struct {
		from, to int
		text     string
	}
	var keys []found
	var told *found
	err := eachString(line, func(path []string, from, to int, text string) {
		switch f := (found{from, to, text}); {
		case len(path) > 1 && path[0] == "args" && strings.EqualFold(path[len(path)-1], "key"):
			keys = append(keys, f)
		case len(path) == 1 && path[0] == result:
			told = &f
		}
	})
	if err != nil || len(keys) == 0 {
		return line
	}
	var edits []found
	var gone []string
	for _, k := range keys {
		if now := withoutTyped(k.text); now != strings.Join(strings.Fields(k.text), " ") && remove(k.text) {
			edits, gone = append(edits, found{k.from, k.to, now}), append(gone, k.text)
		}
	}
	if told != nil && len(gone) > 0 {
		if now := untold(told.text, gone); now != told.text {
			edits = append(edits, found{told.from, told.to, now})
		}
	}
	slices.SortFunc(edits, func(a, b found) int { return a.from - b.from })
	var out []byte
	at := 0
	for _, e := range edits {
		text, _ := json.Marshal(e.text)
		out = append(append(out, line[at:e.from]...), text...)
		at = e.to
	}
	return append(out, line[at:]...)
}

// eachString calls f for every string value of a JSON object, with the names that lead to it
// and where it stands.
func eachString(line []byte, f func(path []string, from, to int, text string)) error {
	type level struct {
		object, value bool // value: a name was read, and what it names comes next
		name          string
	}
	var in []level
	dec := json.NewDecoder(bytes.NewReader(line))
	for {
		from := int(dec.InputOffset())
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		top := len(in) - 1
		if text, ok := tok.(string); ok && top >= 0 {
			if in[top].object && !in[top].value {
				in[top].name, in[top].value = text, true
				continue
			}
			var path []string
			for _, l := range in {
				if l.object {
					path = append(path, l.name)
				}
			}
			f(path, from+bytes.IndexByte(line[from:], '"'), int(dec.InputOffset()), text)
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			in = append(in, level{object: tok == json.Delim('{')})
			continue
		case json.Delim('}'), json.Delim(']'):
			in = in[:top]
		}
		if len(in) == 0 {
			return nil
		}
		in[len(in)-1].value = false
	}
}

// removed is what stands for characters taken out (Keys).
var removed = regexp.MustCompile(`<\d+ characters>`)

// KeysRemoved is whether the keys of a step are not all there any more.
func KeysRemoved(keys string) bool { return removed.MatchString(keys) }

// TellRemoved is the keys of a step for the user to read, with say for what was taken out.
func TellRemoved(keys string, say func(n int) string) string {
	return removed.ReplaceAllStringFunc(keys, func(s string) string {
		n := 0
		fmt.Sscanf(s, "<%d", &n)
		return say(n)
	})
}

// withoutTyped is Keys for a text that may have been through it before.
func withoutTyped(keys string) string {
	var out []string
	at := 0
	for _, r := range removed.FindAllStringIndex(keys, -1) {
		out = append(out, Keys(keys[at:r[0]]), keys[r[0]:r[1]])
		at = r[1]
	}
	out = append(out, Keys(keys[at:]))
	return strings.Join(strings.Fields(strings.Join(out, " ")), " ")
}

// typedBy is how many characters a key types, 0 for a named one or a shortcut.
func typedBy(key string) int {
	if tellsKey(key) {
		return 0
	}
	if r := []rune(key); len(r) > 6 && strings.EqualFold(string(r[:6]), "shift+") {
		key = string(r[6:])
	}
	return len([]rune(key))
}

// misread are the errors about a key that could not be read, which named it; a text cut to its
// length may end within the name.
var misread = regexp.MustCompile(`(unknown key|unknown modifier|keyboard layout cannot type) "(?:[^"\\]|\\.)*(?:"|$)(?: in "(?:[^"\\]|\\.)*(?:"|$))?`)

const pressed = "Pressed "

// untold is what a call answered, without the keys it was given.
func untold(text string, keys []string) string {
	text = misread.ReplaceAllString(text, "$1 (not kept)")
	var out strings.Builder
	for {
		i := strings.Index(text, pressed)
		if i < 0 {
			out.WriteString(text)
			return out.String()
		}
		out.WriteString(text[:i+len(pressed)])
		text = text[i+len(pressed):]
		named, now := "", ""
		for _, k := range keys {
			// The log keeps an answer's first line, at most 300 characters of it, and a
			// recording keeps two.
			line, rest, more := strings.Cut(k, "\n")
			second, _, third := strings.Cut(rest, "\n")
			two := line + "\n" + second
			cut, short := strings.CutSuffix(text, "…")
			switch rest, ok := strings.CutPrefix(text, k); {
			case len(k) > len(named) && ok && (rest == "" || strings.ContainsRune(".:", rune(rest[0]))):
				named, now = k, withoutTyped(k)
			case named == "" && short && strings.HasPrefix(k, cut):
				named, now = cut, withoutTyped(k)
			case named == "" && third && strings.HasPrefix(text, two):
				named, now = two, withoutTyped(k)
			case named == "" && more && strings.HasPrefix(text, line):
				named, now = line, withoutTyped(k)
			}
		}
		out.WriteString(now)
		text = text[len(named):]
	}
}

// LogFiles are the files of a log, the one before it included.
func LogFiles(path string) []string { return []string{path + ".1", path} }

func typedChars(n int) string { return fmt.Sprintf("<%d characters>", n) }
