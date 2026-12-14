// Command pages serves made-up web pages to try an agent on, on a port the system gives,
// and keeps what was really done in them: every page reports it to /log (common.js), one
// line of JSON each, to the file named as the argument and at /log itself (?run= for one run).
//
//	go run ./test/pages results.jsonl
//
// http://127.0.0.1:PORT and http://localhost:PORT are two sites: ads.html embeds a page of
// the other one.
package main

import (
	"embed"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed *.html *.js *.css
var pages embed.FS

func main() {
	var out io.Writer = io.Discard
	if len(os.Args) > 1 {
		f, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		out = f
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var mu sync.Mutex
	var lines []string
	files := http.FileServerFS(pages)
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/log" {
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodPost {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			for _, line := range lines {
				if run := r.URL.Query().Get("run"); run == "" || strings.Contains(line, `"host":"`+run+`"`) {
					_, _ = io.WriteString(w, line)
				}
			}
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		line := fmt.Sprintf("{\"at\":%q,\"event\":%s}\n", time.Now().Format("15:04:05.000"), body)
		lines = append(lines, line)
		_, _ = io.WriteString(out, line)
	})
	port := l.Addr().(*net.TCPAddr).Port
	fmt.Printf("http://127.0.0.1:%d/\nhttp://localhost:%d/\nresults: http://127.0.0.1:%d/log\n", port, port, port)
	if six, err := net.Listen("tcp", fmt.Sprintf("[::1]:%d", port)); err == nil { // localhost may be this one
		go func() { _ = http.Serve(six, nil) }()
	}
	fmt.Fprintln(os.Stderr, http.Serve(l, nil))
}
