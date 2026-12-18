package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadStepsRejectsCorruptOrOutOfOrderFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	ok := write("ok.jsonl", "{\"n\":1,\"tool\":\"click\",\"args\":{}}\n{\"n\":2,\"tool\":\"type_text\",\"args\":{}}\n")
	steps, err := readSteps(ok)
	if err != nil || len(steps) != 2 {
		t.Fatalf("valid file: steps=%d err=%v", len(steps), err)
	}

	trunc := write("trunc.jsonl", "{\"n\":1,\"tool\":\"click\",\"args\":{}}\n{\"n\":2,\"tool\":\n")
	if _, err := readSteps(trunc); err == nil || !strings.Contains(err.Error(), ":2:") {
		t.Fatalf("truncated line: err=%v, want line 2 error", err)
	}

	gap := write("gap.jsonl", "{\"n\":1,\"tool\":\"click\",\"args\":{}}\n{\"n\":3,\"tool\":\"click\",\"args\":{}}\n")
	if _, err := readSteps(gap); err == nil || !strings.Contains(err.Error(), ":2:") {
		t.Fatalf("non-sequential step: err=%v, want line 2 error", err)
	}

	for name, line2 := range map[string]string{
		"missing_args": `{"n":2,"tool":"click"}`,
		"null_args":    `{"n":2,"tool":"click","args":null}`,
		"array_args":   `{"n":2,"tool":"click","args":[]}`,
		"string_args":  `{"n":2,"tool":"click","args":"bad"}`,
	} {
		p := write(name+".jsonl", "{\"n\":1,\"tool\":\"click\",\"args\":{}}\n"+line2+"\n")
		if _, err := readSteps(p); err == nil || !strings.Contains(err.Error(), ":2:") {
			t.Fatalf("%s: err=%v, want line 2 error", name, err)
		}
	}
}

func TestFindRecordingPicksLatestSameSecondSuffix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("UCU_HOME", home)
	recDir := filepath.Join(home, "recordings")
	for _, name := range []string{
		"demo-20261218-115959-99",
		"demo-20261218-120000",
		"demo-20261218-120000-2",
		"demo-20261218-120000-10",
		"demo-20261218-120000-abc",
		"demo2-20261218-120001",
	} {
		if err := os.MkdirAll(filepath.Join(recDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findRecording("demo")
	if err != nil {
		t.Fatalf("findRecording: %v", err)
	}
	want := filepath.Join(recDir, "demo-20261218-120000-10")
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
