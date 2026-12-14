// Package script runs a JavaScript program an agent wrote in a process of its own. The
// program has the language and the functions of api.js, nothing else: what it asks of an app
// goes to the daemon as a Request, one at a time, and the daemon decides. The process is the
// daemon's program started again (WorkerCommand), so a program that loops for ever or eats
// memory ends with it.
package script

import (
	"encoding/json"
	"io"
	"time"
)

// WorkerCommand is the argument that has the ucu program serve as the worker.
const WorkerCommand = "script-worker"

const (
	maxSource = 64 << 10
	maxHeap   = 64 << 20
	// MaxStore is the most a connection keeps for its next program, as JSON.
	MaxStore = 1 << 20
	// MaxOutput is the most characters of what a program returns, and of what it prints,
	// that reach the agent.
	MaxOutput = 8000
)

// maxThinking is how long a program may compute without asking for anything. A variable
// for tests.
var maxThinking = 10 * time.Second

// start is the first message to the worker.
type start struct {
	Source string          `json:"source"`
	Store  json.RawMessage `json:"store,omitempty"`
}

// Request is something the program asks for. Args is as api.js sends it.
type Request struct {
	Op   string          `json:"op"`
	Line int             `json:"line"` // of the program, from 1; 0 when unknown
	Args json.RawMessage `json:"args"`
}

// Reply answers a Request. Error is thrown in the program, which may catch it; Stop ends
// the program where it is, with no chance to go on.
type Reply struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
	Stop  string `json:"-"`
	Halt  bool   `json:"halt,omitempty"`
}

// Outcome is how a program ended.
type Outcome struct {
	Value   string          `json:"value,omitempty"`   // what it returned: a string as it is, else JSON
	Printed string          `json:"printed,omitempty"` // what it printed
	Store   json.RawMessage `json:"store,omitempty"`   // nil when it could not be read
	Unkept  string          `json:"unkept,omitempty"`  // what of store is not in Store, and why
	Error   string          `json:"error,omitempty"`   // why it ended early
	Line    int             `json:"line,omitempty"`    // where, 0 when unknown
}

// message is one from the worker: a request, or the end.
type message struct {
	Request *Request `json:"request,omitempty"`
	Outcome *Outcome `json:"outcome,omitempty"`
}

type wire struct {
	dec *json.Decoder
	enc *json.Encoder
}

func newWire(in io.Reader, out io.Writer) wire {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return wire{json.NewDecoder(in), enc}
}

// Clip shortens text to about max bytes, saying how much is left out.
func Clip(text string, max int) string {
	if len(text) <= max {
		return text
	}
	for max > 0 && text[max]&0xc0 == 0x80 {
		max--
	}
	b, _ := json.Marshal(len(text) - max)
	return text[:max] + "… (" + string(b) + " more bytes left out)"
}
