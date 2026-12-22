package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ucu/internal/fileutil"
	"ucu/internal/platform"
	"ucu/internal/script"
)

// run_script runs a program an agent wrote (internal/script) and answers what it asks. Each
// thing it does is a tool call through Call, with the approvals, confirmations, pausing,
// turns and log of any other; program_ops.go turns the program's requests into those calls.

const scriptTool = "run_script"

// Limits of one program; variables for tests. The time the user takes to answer does not
// count as running, but the whole call has to return before its agent gives it up: Codex
// (0.177.0, 2026-12-12) does after five minutes.
var (
	programSteps = 200
	programRun   = 2 * time.Minute
	programCall  = 225 * time.Second
)

const (
	programShots     = 4    // most screenshots a program sends
	programListed    = 30   // most of its steps listed when it stopped early
	programState     = 5000 // most bytes of the window's elements after it, when it ended well
	programFailState = 9000
	programNodes     = 1500 // most elements a program is given of a window; an agent gets maxNodes
)

// program is one run of run_script.
type program struct {
	keyField        *axField // bound for the full duration of a key or text call
	e               *Engine  // makes its calls; its prog is this program
	session, client string
	started         time.Time
	asked           time.Duration // spent waiting for the user's answers
	line            int           // of the request being served
	steps           int
	done            []doneStep // what it did to apps, in order
	stop            string     // why it has to end now: the user said no
	last            *target    // the window it last worked in
	shots           [][]byte
	notes           []string // for the report, what no step failed for

	// What the call just made found, for the program instead of the agent.
	seen         *observation
	quiet        bool // skip before/after reads on a step the program checks itself
	chooseOption bool // set_value selects an option by name (platform.AXChoose)
	inTool       bool // inside explicit tool(name, args), where standalone tool syntax applies
	// The last listing may have been read while the previous action was settling.
	readNow  listing
	readAt   time.Time
	actedAt  time.Time
	after    listing   // the elements as the last action left them, which may not have been through with yet
	filledIn bool      // the last action filled a field, which was read back
	relied   []relied  // read since then without waiting
	stableAt time.Time // last decision read that settled after an action
	// The last action was seen to have done what it was for, so an element to act on is taken
	// as soon as it is there (seeks); what is only read still gets its time.
	proven, seeks bool
	moved         bool // the last action was seen to change more than what it was aimed at
	early         bool // readNow was so taken, and the window may have been changing still

	listed []platform.Window
	found  []platform.Node
	// Of the window last read: the texts of the rows shown in one line, by element, and
	// whether it has more elements than were read.
	cells map[int][]string
	items map[int][]string // the cells of its rows (program_items.go)
	rows  map[int]*rowText
	cut   bool
	// The field last written without the focus: keys pressed next are meant for it.
	filled *axField
	// What rows showed when their elements were given to the program, by ref, and the refs by
	// what they stand for (program_record.go).
	kept map[int64]*rowText
	refs map[string]int64

	// The windows an app had, by pid, before the program first acted on it.
	before map[int]map[uint32]platform.Window

	acted bool // the call being made has begun to act

	web webRun // its work in web pages
}

type doneStep struct {
	line int
	what string
	seen bool   // it visibly did something, or says nothing about that
	cut  string // why it failed after it had begun
}

type scriptArgs struct {
	Code string `json:"code"`
}

// workerProgram is what runs the programs: this one, started again.
var workerProgram = func() (script.Program, error) {
	exe, err := fileutil.Executable()
	return script.Program{Path: exe, Args: []string{script.WorkerCommand}}, err
}

func (e *Engine) runScript(session string, a scriptArgs) Result {
	if strings.TrimSpace(a.Code) == "" {
		return errorResult("code is empty; pass a JavaScript program, e.g. return app(\"Finder\").windows()")
	}
	worker, err := workerProgram()
	if err != nil {
		return errorResult("%v", err)
	}
	ctx, cancel := context.WithTimeout(e.ctx, programCall)
	defer cancel()
	p := &program{session: session, client: e.clientOf(session), started: time.Now(), kept: map[int64]*rowText{}, refs: map[string]int64{}, before: map[int]map[uint32]platform.Window{}}
	p.e = &Engine{core: e.core, ctx: ctx, prog: p, pngOnly: e.pngOnly}
	var kept json.RawMessage
	if e.lasting {
		turn := e.turnOf("program:" + session)
		if !turn.take(ctx, session) {
			return errorResult("%v", ctx.Err())
		}
		defer turn.give()
		store, _ := e.stores.Load(session)
		kept, _ = store.(json.RawMessage)
	}
	o, err := script.Run(ctx, worker, a.Code, kept, p.serve, p.over)
	if err != nil {
		o.Error = err.Error()
	}
	if o.Store != nil && e.lasting && e.ctx.Err() == nil {
		e.stores.Store(session, o.Store)
	}
	return p.report(e, o)
}

// over says why the program has to end, "" while it may go on.
func (p *program) over() string {
	switch {
	case p.stop != "":
		return p.stop
	case errors.Is(p.e.ctx.Err(), context.Canceled):
		return "the call was cancelled"
	case p.e.ctx.Err() != nil:
		return fmt.Sprintf("one call may last %.0f s with the time the user takes to answer", programCall.Seconds())
	case time.Since(p.started)-p.asked > programRun:
		return fmt.Sprintf("a program may run for %.0f s; do the rest in another one", programRun.Seconds())
	}
	if err := p.e.stillLet(); err != nil {
		return err.Error()
	}
	return ""
}

// serve answers one request of the program.
func (p *program) serve(r script.Request) script.Reply {
	p.line = r.Line
	if why := p.over(); why != "" {
		return script.Reply{Stop: why}
	}
	if r.Op != "sleep" && r.Op != "help" {
		if p.steps >= programSteps {
			return script.Reply{Stop: fmt.Sprintf("a program may take %d steps; do the rest in another one", programSteps)}
		}
		p.steps++
	}
	value, err := p.do(r)
	if p.stop != "" { // the user said no: the program is not to try something else instead
		return script.Reply{Stop: p.stop}
	}
	if err != nil {
		if why := p.over(); why != "" { // it ended this step, which may tell how far it got
			if text := err.Error(); strings.Contains(text, why) {
				why = text
			}
			return script.Reply{Stop: why}
		}
		return script.Reply{Error: strings.TrimSpace(err.Error())}
	}
	return script.Reply{Value: value}
}

// heard takes the user's answer, or the lack of one, to a question a call asked since start.
// A yes is of no use to a call that was given up meanwhile.
func (e *Engine) heard(start time.Time, err error) error {
	p := e.prog
	if p != nil {
		p.asked += time.Since(start)
	}
	if err == nil {
		return e.ended()
	}
	if p != nil {
		p.stop = err.Error()
	}
	return err
}

// mayRead is asked before each look at an app that no tool call stands for, as while waiting.
func (p *program) mayRead(app platform.App) error {
	return p.e.stillAllowed(p.session, appKey(app), app.Name)
}

// state is Engine.state for a call of the program: the window goes to the program, not the
// agent, so what the agent saw last stays what it was, and a screenshot is taken only when
// asked for or needed to tell whether the action did anything.
func (p *program) state(t target, note string, opt stateOpts) Result {
	opt.session = ""
	if !opt.asked && p.e.rec.Load() == nil { // it sees no picture it did not ask for
		opt.shot = shotNever
	}
	p.hadWindows(t, opt)
	o := p.e.observe(t, opt)
	p.seen, p.last = &o, &o.t
	if opt.action {
		p.actedAt, p.after, p.moved = opt.actedAt, nil, false
		if o.snap != nil && o.t.win.ID == t.win.ID {
			p.after = listingFrom(o.snap)
			p.moved = opt.probe != nil && opt.probe.nodes != nil && opt.probe.nodes.diff(p.after).moves(opt.probe.nodes, p.after)
		}
	}
	return p.e.present(o, note, opt)
}

// tell has the report say something about the line at work.
func (p *program) tell(format string, args ...any) {
	if line := fmt.Sprintf("Line %d: ", p.line) + fmt.Sprintf(format, args...) + "."; len(p.notes) < 10 && !slices.Contains(p.notes, line) {
		p.notes = append(p.notes, line)
	}
}

// settled waits until the last action has had the time every action is given to show.
func (p *program) settled() { time.Sleep(time.Until(p.actedAt.Add(settleTime))) }

// justRead is what a program's step has just read of the window it acts in, nil for nothing or
// when the last action may still have been changing it.
func (p *program) justRead(t target) listing {
	if p == nil || p.last == nil || p.last.win.ID != t.win.ID || time.Since(p.readAt) > 250*time.Millisecond || p.early || p.cut || len(p.readNow) > maxNodes || p.last.app.PID != t.app.PID {
		return nil
	}
	return p.readNow
}

func (p *program) hadWindows(t target, opt stateOpts) {
	if opt.probe != nil && p.before[t.app.PID] == nil {
		p.before[t.app.PID] = opt.probe.windows
	}
}

// called is the outcome of one tool call, as the program gets it.
type called struct {
	Text    string `json:"text"`              // what the call reports, in a line or two
	Changed *bool  `json:"changed,omitempty"` // whether something visibly changed, when the call tells
	Opened  []int  `json:"opened,omitempty"`  // windows that opened
	full    string
}

// beginsToAct are the tools that call Engine.begin before they change anything, so that an
// error of theirs tells whether they may have.
var beginsToAct = map[string]bool{"click": true, "type_text": true, "press_key": true, "scroll": true, "drag": true,
	"perform_action": true, "set_value": true, "browser_click": true, "browser_type": true, "browser_drag": true, "browser_scroll": true}

// movesFocus are the tools after which the keyboard may be elsewhere in the window.
var movesFocus = map[string]bool{"click": true, "type_text": true, "press_key": true, "drag": true, "perform_action": true,
	"invoke_menu": true, "open_app": true, "open_url": true}

// focusFilled gives the field just filled the keyboard, its caret at the end, for keys the
// program sends to the window without naming a field.
func (p *program) focusFilled(f *axField, args map[string]any) error {
	app, _ := args["app"].(string)
	window, _ := args["window"].(string)
	t, err := seeTarget(app, window, false)
	if err != nil {
		return err
	}
	if t.key() != f.t.key() {
		if window != "" || t.app.PID != f.t.app.PID {
			return nil
		}
		return errors.New("the window of the filled field changed")
	}
	if err := p.mayRead(t.app); err != nil {
		return err
	}
	now, err := fieldNow(t, f.n) // its name may have been its placeholder
	if err != nil || now.Role != f.n.Role || secret(now) != secret(f.n) {
		return errors.New("the field just filled is gone or changed")
	}
	p.keyField = f
	if now.Focused {
		return nil
	}
	what := "go back to " + named(*f.n)
	to := func(extra map[string]any) map[string]any {
		extra["app"], extra["window"] = app, window
		if v, ok := args["foreground"]; ok {
			extra["foreground"] = v
		}
		return extra
	}
	if _, err := p.part("click", to(map[string]any{"element": f.n.ID}), what); err != nil {
		return err
	}
	p.settled()
	if where, err := f.focus(); err != nil {
		return fmt.Errorf("nothing was pressed or typed: %w", err)
	} else if where == untold && secret(now) {
		return errors.New("nothing was pressed or typed: the app does not say that the password field just filled has the keyboard focus")
	}
	_, err = p.part("press_key", to(map[string]any{"key": sk + "+End"}), what)
	return err
}

// call makes one tool call. what describes an action for the report; "" for a call that
// changes nothing.
func (p *program) call(tool string, args map[string]any, what string) (called, error) {
	c, err := p.part(tool, args, what)
	if err == nil && what != "" {
		p.done = append(p.done, doneStep{line: p.line, what: what, seen: c.Changed == nil || *c.Changed})
	}
	return c, err
}

func (p *program) callQuiet(tool string, args map[string]any, what string) (called, error) {
	prev := p.quiet
	p.quiet = true
	defer func() { p.quiet = prev }()
	return p.call(tool, args, what)
}

func (p *program) partQuiet(tool string, args map[string]any, what string) (called, error) {
	prev := p.quiet
	p.quiet = true
	defer func() { p.quiet = prev }()
	return p.part(tool, args, what)
}

// part is call for a part of the action what, which is reported only when it fails.
func (p *program) part(tool string, args map[string]any, what string) (called, error) {
	// Here, and not where a request is taken in: its process may name any tool in any of them.
	if err := programTool(tool); err != nil {
		return called{}, err
	}
	if f := p.filled; f != nil && movesFocus[tool] {
		p.filled = nil
		if tool == "press_key" || tool == "type_text" && args["element"] == nil && args["target"] == nil {
			defer func() { p.keyField = nil }()
			if err := p.focusFilled(f, args); err != nil {
				return called{}, err
			}
		}
	}
	onPage := strings.HasPrefix(tool, "browser_") || strings.HasPrefix(tool, "web_")
	if onPage {
		if id, ok := args["tab_id"].(int); ok {
			p.web.tab = id
		}
	} else {
		p.web.tab = 0
	}
	if tool != "look" && !onPage && args["element"] == nil { // it does not look for anything first
		p.settled()
	}
	if tool != "look" && !onPage {
		p.proven, p.filledIn, p.relied = false, false, nil
		defer func() { p.readNow = nil }()
	}
	p.seen, p.found, p.acted = nil, nil, false
	raw, err := json.Marshal(args)
	if err != nil {
		return called{}, err
	}
	r := p.e.Call(p.session, p.client, tool, raw)
	if r.Partial != "" {
		r = errorResult("%s. See what came of it before going on", r.Partial)
	}
	if r.IsError {
		text := r.Text
		if !p.inTool {
			text = adaptProgramError(text)
		}
		if what != "" && (p.acted || !beginsToAct[tool]) {
			p.done = append(p.done, doneStep{line: p.line, what: what, seen: true, cut: clip(strings.TrimSpace(text), 200)})
		}
		return called{}, errors.New(text)
	}
	if want, _ := args["screenshot"].(bool); want {
		for _, img := range r.Images {
			if len(p.shots) < programShots {
				p.shots = append(p.shots, img)
			}
		}
	}
	c := called{Text: Gist(r.Text, true), Changed: r.changed, Opened: slices.Clone(r.opened), full: r.Text}
	return c, nil
}

// report is the answer to the agent: what the program returned and printed, or where and
// why it stopped and what it had done by then, then what changed in its window since the
// agent last saw it.
func (p *program) report(e *Engine, o script.Outcome) Result {
	var b strings.Builder
	failed := o.Error != ""
	log := ""
	if !failed {
		log = fmt.Sprintf("Done: %d steps, %.1f s.", p.steps, time.Since(p.started).Seconds())
		b.WriteString(log + "\n")
		p.listUnseen(&b)
	} else {
		where := ""
		if o.Line > 0 {
			where = fmt.Sprintf(" at line %d", o.Line)
		} else if p.line > 0 {
			where = fmt.Sprintf(" after line %d", p.line)
		}
		log = fmt.Sprintf("The program stopped%s (step %d)", where, p.steps)
		b.WriteString(log + ": " + o.Error + "\n")
		if len(p.done) > 0 {
			b.WriteString("Already done, so running these again may send a message or add a row twice; the rest can go on from here:\n")
			p.list(&b)
		} else {
			b.WriteString("It had changed nothing yet.\n")
		}
	}
	if o.Value != "" {
		b.WriteString("Returned: " + o.Value + "\n")
	}
	if o.Printed != "" {
		b.WriteString("Printed:\n" + strings.TrimRight(o.Printed, "\n") + "\n")
	}
	if o.Unkept != "" {
		b.WriteString("For the next program " + o.Unkept + ".\n")
	}
	if line := p.tabsLine(); line != "" {
		b.WriteString(line + "\n")
	}
	for _, l := range p.notes {
		b.WriteString(l + "\n")
	}
	limit := programState
	if failed {
		limit = programFailState
	}
	b.WriteString(script.Clip(p.window(e, failed), limit))
	if p.web.dialog == nil && e.unshow(shownBy(p.session, true), 0) && failed { // a dialog shows only in its tab
		b.WriteString("\nThe browser's window shows the tab again that it showed before the program; browser_show turns it back for the rest.")
	}
	return Result{Text: b.String(), Images: p.shots, IsError: failed, log: log}
}

// list names what the program did, the same thing in a row once, with how often.
func (p *program) list(b *strings.Builder) {
	if more := len(p.done) - programListed; more > 0 {
		fmt.Fprintf(b, "  … %d steps before these\n", more)
		p.done = p.done[more:]
	}
	for i := 0; i < len(p.done); {
		j := i + 1
		for j < len(p.done) && p.done[j] == p.done[i] {
			j++
		}
		fmt.Fprintf(b, "  line %d: %s", p.done[i].line, p.done[i].what)
		if j-i > 1 {
			fmt.Fprintf(b, " ×%d", j-i)
		}
		if p.done[i].cut != "" {
			b.WriteString(" — failed, perhaps done in part: " + p.done[i].cut)
		}
		if !p.done[i].seen {
			b.WriteString(" (no visible change)")
		}
		b.WriteString("\n")
		i = j
	}
}

// listUnseen names the steps that went through without a visible effect: the program may
// not have looked.
func (p *program) listUnseen(b *strings.Builder) {
	var unseen []string
	for _, d := range p.done {
		if !d.seen {
			unseen = append(unseen, fmt.Sprintf("line %d %s", d.line, d.what))
		}
	}
	if more := len(unseen) - 5; more > 0 {
		unseen = append(unseen[:5], fmt.Sprintf("%d more", more))
	}
	if len(unseen) > 0 {
		b.WriteString("No visible change after: " + strings.Join(unseen, "; ") + ". If it did not take: another element or [x, y], the keyboard, or foreground: true.\n")
	}
}

// window is what changed in the window the program last worked in since the agent saw it,
// or all its elements. A window that closed meanwhile gives way to the app's front one.
func (p *program) window(e *Engine, failed bool) string {
	if p.web.tab != 0 && e.ctx.Err() == nil && (e.ctl == nil || e.ctl.Ready() == nil) {
		ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
		defer cancel()
		return p.pageAfter(e.For(ctx, true), failed)
	}
	if p.last == nil || e.ctx.Err() != nil || e.ctl != nil && e.ctl.Ready() != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	defer cancel()
	free, err := e.For(ctx, true).lockApp(appKey(p.last.app), p.session)
	if err != nil {
		return ""
	}
	defer free()
	pid := strconv.Itoa(p.last.app.PID)
	p.settled()
	t, err := seeTarget(pid, strconv.Itoa(int(p.last.win.ID)), false)
	if err != nil {
		if t, err = seeTarget(pid, "", false); err != nil {
			return fmt.Sprintf("%s shows no window now.\n", p.last.app.Name)
		}
	}
	note := ""
	if h := e.hintOnce(p.session, t.app); h != "" {
		note = "Tip: " + h
	}
	opt := stateOpts{action: true, shot: shotNever, session: p.session, after: p}
	if platform.Quiet(t.app.PID) && len(p.shots) == 0 { // its picture is all there is to see
		opt.shot = shotAlways
	}
	look := e.For(ctx, true)
	if err := look.shownKept(p.session, appKey(t.app)); err != nil {
		return "What the window shows is not passed on: " + err.Error() + "\n"
	}
	r := e.state(t, note, opt)
	if err := look.shownKept(p.session, appKey(t.app)); err != nil { // it has just loaded
		return "What the window shows is not passed on: " + err.Error() + "\n"
	}
	p.shots = append(p.shots, r.Images...)
	return r.Text
}

// inProgram reports whether the engine is executing a run_script helper method (not an
// explicit tool(name, args) pass-through), so error hints name run_script methods instead
// of standalone MCP tools.
func (e *Engine) inProgram() bool { return e != nil && e.prog != nil && !e.prog.inTool }

// adaptProgramError rewrites standalone tool hints produced by lower-level helpers (which
// do not hold *Engine) into their run_script equivalents.
func adaptProgramError(msg string) string {
	// resolveApp's "not running" hint recommends open_app/run_script for standalone calls;
	// inside run_script, open("Name") starts the app directly.
	if i := strings.Index(msg, ". open_app("); i >= 0 {
		if end := strings.Index(msg[i+len(". open_app("):], ")"); end >= 0 {
			spec := msg[i+len(". open_app(") : i+len(". open_app(")+end]
			return msg[:i] + "; open(" + spec + ") starts it in the background"
		}
	}
	repl := strings.NewReplacer(
		"; open_app starts it. get_app_state takes a window's title too.", "; open(name) starts it.",
		"; open_app or a menu command can show one)", "; open(name) or menu(...) can show one)",
		"; use list_windows", "; windows() lists them",
		"; fill in its parts one by one with set_value on each", "; fill in its parts one by one with fill on each",
		"gets them from press_key", "gets them from press",
		"; browser_tabs lists the tabs there are now", "; tabs() lists the tabs there are now",
		"; browser_tabs lists the tabs", "; tabs() lists the tabs",
		"pass foreground=true", "pass {foreground: true}",
		"with foreground=true", "with {foreground: true}",
		"use foreground=true", "use {foreground: true}",
		"or foreground=true", "or {foreground: true}",
	)
	return repl.Replace(msg)
}

// sleep waits, unless the program has to end.
func (p *program) sleep(d time.Duration) {
	for end := time.Now().Add(d); p.over() == ""; {
		left := time.Until(end)
		if left <= 0 {
			return
		}
		time.Sleep(min(left, 100*time.Millisecond))
	}
}
