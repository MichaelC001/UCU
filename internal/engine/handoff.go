package engine

import (
	"strings"

	"ucu/internal/platform"
)

type askArgs struct {
	App        string `json:"app"`
	Window     string `json:"window"`
	Message    string `json:"message"`
	Screenshot *bool  `json:"screenshot"`
}

// askUser hands a step to the user (a password, a two-factor code, a payment) and waits
// until they press Done in a panel that never takes their focus. It waits without taking
// the app's turn, so other calls on the app go ahead meanwhile.
func (e *Engine) askUser(session string, a askArgs) Result {
	if strings.TrimSpace(a.Message) == "" {
		return errorResult("message is required: say what the user should do")
	}
	if e.ctl == nil {
		return errorResult("asking the user needs the ucu daemon")
	}
	name, icon := "", "hand.raised"
	if a.App != "" {
		t, err := resolveTarget(a.App, a.Window)
		if err != nil {
			return errorResult("%v", err)
		}
		name, icon = platform.UserName(t.app.Path, t.app.Name), t.app.Path
		e.moveCursor(session, t.win.X+t.win.W/2, t.win.Y+t.win.H/2, t.win.ID)
	}
	done, err := e.ctl.HandOff(e.ctx, session, e.clientOf(session), name, icon, a.Message)
	if err != nil {
		return errorResult("%v", err)
	}
	if !done {
		return errorResult("the user cancelled this step; ask them in the conversation how to continue")
	}
	if a.App == "" {
		return Result{Text: "The user finished."}
	}
	t, err := resolveTarget(a.App, a.Window)
	if err != nil {
		return Result{Text: "The user finished; " + err.Error()}
	}
	free, err := e.lockApp(appKey(t.app), session)
	if err != nil {
		return errorResult("the user finished; %v", err)
	}
	defer free()
	return e.state(t, "The user finished; this is the app now.", appArgs{Screenshot: a.Screenshot}.optsFor(session, false))
}
