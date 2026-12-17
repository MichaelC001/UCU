package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReplaySameNamedWindowsDocuments(t *testing.T) {
	e, _ := testEngine(t)
	const form = `param([string]$State,[string]$Path,[string]$Caption)
Add-Type -AssemblyName System.Windows.Forms
$window = New-Object Windows.Forms.Form -Property @{Text=$Caption}
$button = New-Object Windows.Forms.Button -Property @{Text='Save'}
$edit = New-Object Windows.Forms.TextBox -Property @{Top=50; Text=[IO.File]::ReadAllText($Path)}
$window.Controls.AddRange(@($button,$edit))
[void]$window.ShowDialog()`
	create := func() string {
		path := filepath.Join(t.TempDir(), "draft.txt")
		if err := os.WriteFile(path, []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first, other := create(), create()
	var mark *Mark
	for _, full := range []bool{false, true} {
		for _, path := range []string{first, other, first} {
			title := filepath.Base(path)
			if full {
				title = path
			}
			t.Run(title, func(t *testing.T) {
				f := showForm(t, []byte(form), title, "-Path", path, "-Caption", title)
				if mark == nil {
					args, _ := json.Marshal(onWindow(f.pid, f.window, map[string]any{"target": "Save"}))
					mark = markFor(args)
					if mark == nil || mark.Label != "Save" || full && mark.Document != first {
						t.Fatalf("did not record the document: %+v", mark)
					}
					if !full {
						if _, err := e.Locate(*mark); err == nil {
							t.Error("a document title alone was accepted in the original window")
						}
					}
					return
				}
				found, err := e.Locate(*mark)
				if full && path == first {
					if err != nil || found["element"] == nil {
						t.Errorf("original not found: %v, %v", found, err)
					}
				} else if err == nil {
					t.Errorf("replay picked a window without proof of the file: %v", found)
				}
			})
		}
		mark = nil
	}
}

func TestReplayOriginalForm(t *testing.T) {
	e, _ := testEngine(t)
	f := startForm(t)
	args, _ := json.Marshal(onWindow(f.pid, f.window, map[string]any{"target": "Save row"}))
	mark := markFor(args)
	if mark == nil || mark.Label != "Save row" {
		t.Fatalf("button not recorded: %+v", mark)
	}
	found, err := e.Locate(*mark)
	if err != nil || found["element"] == nil {
		t.Fatalf("cannot replay in the same form: %v, %v", found, err)
	}
}

func TestReplaySameTitledPages(t *testing.T) {
	e, call := testEngine(t)
	two := startChrome(t)
	args, _ := json.Marshal(onWindow(two.pid, two.agent, map[string]any{"target": "Count up"}))
	mark := markFor(args)
	if mark == nil || mark.Label != "Count up" {
		t.Fatal("button was not recorded")
	}
	if found, err := e.Locate(*mark); err != nil || found["element"] == nil {
		t.Fatalf("cannot replay on the original page: %v, %v", found, err)
	}
	navigate := func(path, name string) {
		t.Helper()
		address := two.address + path + "?w=Agent&n=" + name + "#section"
		call("open_url", onWindow(two.pid, two.agent, map[string]any{"url": address}))
		if !two.events.got(pageEvent{"Agent", "opened", name}) || windowSize(two.pid, two.agent).Title != mark.Window {
			t.Fatalf("page %q did not open with the original title", name)
		}
	}
	navigate("/", "second")
	if found, err := e.Locate(*mark); err != nil || found["element"] == nil {
		t.Fatalf("a change to query and fragment prevented replay: %v, %v", found, err)
	}
	navigate("/other", "third")
	if _, err := e.Locate(*mark); err == nil {
		t.Fatal("replay accepted another path with the same page title")
	}
}
