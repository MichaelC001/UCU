// Webfixture serves the end-to-end test pages (test/e2e/fixtures/web) on a port the system
// picks, for testing UCU's Chrome extension on Windows with made-up content. It prints the
// address; every event a page reports is written as a JSON line to the file named by -log
// (by default ucu-web.jsonl in the temporary folder), so a test reads what the page really
// got rather than what UCU reported. So is each request for a page, to tell a slow browser
// from a slow page. Pages at a.localhost and b.localhost (Chrome sends
// *.localhost to this machine) count as different sites of one domain.
//
// With -dir tasks it serves the made-up office's pages that a real agent is given jobs on:
// a sign-up form, three shops to compare, a file list to fill in and a sign-in page.
//
//	webfixture.exe [-dir web] [-log file]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func main() {
	exe, _ := os.Executable()
	dir := flag.String("dir", filepath.Join(filepath.Dir(exe), "web"), "the pages")
	logPath := flag.String("log", filepath.Join(os.TempDir(), "ucu-web.jsonl"), "where events go")
	flag.Parse()
	out, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var mu sync.Mutex
	write := func(ev map[string]any, r *http.Request) {
		ev["at"] = time.Now().Format("15:04:05.000")
		ev["site"] = r.Host
		line, _ := json.Marshal(ev)
		mu.Lock()
		out.Write(append(line, '\n'))
		mu.Unlock()
	}
	files := http.FileServer(http.Dir(*dir))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".html") || strings.HasSuffix(r.URL.Path, "/") {
			write(map[string]any{"type": "request", "path": r.URL.Path}, r)
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) {
		var ev map[string]any
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &ev) == nil {
			write(ev, r)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	fmt.Printf("http://127.0.0.1:%d/index.html\nhttp://a.localhost:%d/index.html\nhttp://b.localhost:%d/drag.html\nhttp://127.0.0.1:%d/login.html\nevents: %s\n", port, port, port, port, *logPath)
	fmt.Fprintln(os.Stderr, http.Serve(ln, mux))
}
