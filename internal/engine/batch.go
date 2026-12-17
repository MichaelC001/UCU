package engine

import (
	"encoding/json"
	"fmt"
	"strings"
)

// batch runs several tool calls in one round trip: each step goes through the same
// approvals, confirmations and per-app turns as a single call. It stops at the first
// failing step. Only the last step's screenshot is returned.

type batchStep struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

type batchArgs struct {
	Steps []batchStep `json:"steps"`
}

const maxBatchSteps = 20

func (e *Engine) batch(session string, a batchArgs) (result Result) {
	defer func() {
		for _, s := range a.Steps {
			if key := toolsByName[s.Tool].writes; key == "text" || key == "value" {
				result.log = writeSummary("batch", result)
				break
			}
		}
	}()
	if len(a.Steps) == 0 {
		return errorResult("steps is empty")
	}
	if len(a.Steps) > maxBatchSteps {
		return errorResult("at most %d steps per batch", maxBatchSteps)
	}
	for i, s := range a.Steps {
		if s.Tool == "batch" || s.Tool == "ask_user" || s.Tool == scriptTool {
			return errorResult("step %d: %s cannot run inside a batch; no steps ran", i+1, s.Tool)
		}
	}
	client := e.clientOf(session)
	var b strings.Builder
	var last Result
	// Of the steps before the last the agent gets a line each: what they changed counts as
	// unseen, so that the last state lists all the batch did.
	seen := e.seenBy(session)
	for i, s := range a.Steps {
		args := s.Args
		if i < len(a.Steps)-1 {
			args = withoutScreenshot(args) // intermediate states are summarized, not shown
		} else {
			e.setSeen(session, seen)
		}
		last = e.Call(session, client, s.Tool, args)
		if i < len(a.Steps)-1 {
			fmt.Fprintf(&b, "%d. %s: %s\n", i+1, s.Tool, Gist(last.Text, true))
		}
		if last.Partial != "" && i < len(a.Steps)-1 {
			e.setSeen(session, seen)
			fmt.Fprintf(&b, "Stopped at step %d of %d, which is not known to be done: %s. The steps after it may count on it.\n", i+1, len(a.Steps), strings.TrimSuffix(last.Partial, "."))
			return Result{Text: b.String(), IsError: true}
		}
		if last.IsError {
			e.setSeen(session, seen)
			if i == len(a.Steps)-1 {
				fmt.Fprintf(&b, "%d. %s failed: %s\n", i+1, s.Tool, strings.TrimSpace(last.Text))
			}
			fmt.Fprintf(&b, "Stopped at step %d of %d.\n", i+1, len(a.Steps))
			return Result{Text: b.String(), IsError: true}
		}
	}
	fmt.Fprintf(&b, "%d. %s:\n%s", len(a.Steps), a.Steps[len(a.Steps)-1].Tool, last.Text)
	return Result{Text: b.String(), Images: last.Images}
}

// withoutScreenshot sets screenshot:false on a step unless it asked for one.
func withoutScreenshot(raw json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		m = map[string]any{}
	}
	if _, set := m["screenshot"]; !set {
		m["screenshot"] = false
	}
	b, _ := json.Marshal(m)
	return b
}
