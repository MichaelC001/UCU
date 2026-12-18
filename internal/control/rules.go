package control

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"ucu/internal/identity"
	"ucu/internal/platform"
)

// Rules: a password dialog answered without asking, by what the user chose once. The
// rules and the one password they fill live in the keychain.

// Rule answers a password dialog without asking: the same program, the same question.
type Rule struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

func (r Rule) key() string { return r.Path + "\n" + r.Text }

// vaultName names a keychain item; a daemon with a directory of its own (tests) has its own.
func vaultName(item string) string {
	return identity.KeychainItem(item, os.Getenv("UCU_HOME"))
}

// Test hooks for keychain operations; defaults use platform.Keychain*.
var (
	keychainGet    = platform.KeychainGet
	keychainSet    = platform.KeychainSet
	keychainDelete = platform.KeychainDelete
)

// loadRules reads the rules and the password they fill. c.mu is held.
func (c *Controller) loadRules() error {
	if c.rulesLoaded {
		return nil
	}
	text, found, err := keychainGet(vaultName("rules"))
	if err != nil {
		return err // this build may not read them yet; dialogs are asked about meanwhile
	}
	c.rulesLoaded = true
	c.rules = nil
	if found {
		if err := json.Unmarshal([]byte(text), &c.rules); err != nil {
			log.Printf("reading rules: %v", err)
		}
		if len(c.rules) == 0 { // an empty list is not kept; only UCU may delete its items
			_ = keychainDelete(vaultName("rules"))
		}
	}
	return nil
}

// setRules stores the rules, and holds them only once stored, so the window lists what the
// keychain has. With none left the password goes too: nothing stays in the keychain.
// c.mu is held.
func (c *Controller) setRules(rules []Rule) error {
	if len(rules) == 0 {
		err := errors.Join(keychainDelete(vaultName("rules")), keychainDelete(vaultName("password")))
		if err == nil {
			c.rules = nil
		}
		return err
	}
	b, _ := json.Marshal(rules)
	if err := keychainSet(vaultName("rules"), string(b)); err != nil {
		return err
	}
	c.rules = rules
	return nil
}

// addRule remembers a dialog after the system accepted its password. Every rule fills the
// one password, which this one replaces: it is the one the system takes now. If reading
// existing rules fails, saving stops so existing rules are never overwritten. If saving the
// rules list fails after writing the password, the previous password is restored (or the new
// one deleted if none existed). c.mu is held.
func (c *Controller) addRule(r Rule, password string) error {
	if err := c.loadRules(); err != nil {
		log.Printf("reading existing rules before save: %v", err)
		return err
	}
	prevPass, hadPrev, err := keychainGet(vaultName("password"))
	if err != nil {
		log.Printf("reading previous password: %v", err)
		return err
	}
	if err := keychainSet(vaultName("password"), password); err != nil {
		log.Printf("saving the password: %v", err)
		return err
	}
	rules := append(slices.DeleteFunc(slices.Clone(c.rules), func(x Rule) bool { return x.key() == r.key() }), r)
	if err := c.setRules(rules); err != nil {
		log.Printf("saving rules: %v", err)
		var rollbackErr error
		if hadPrev {
			rollbackErr = keychainSet(vaultName("password"), prevPass)
		} else {
			rollbackErr = keychainDelete(vaultName("password"))
		}
		if rollbackErr != nil {
			log.Printf("restoring password after rule save failed: %v", rollbackErr)
			return errors.Join(err, rollbackErr)
		}
		return err
	}
	go c.push()
	return nil
}

// removeRule forgets a rule, and with the last one the password. c.mu is held.
func (c *Controller) removeRule(key string) {
	c.loadRules()
	if err := c.setRules(slices.DeleteFunc(slices.Clone(c.rules), func(x Rule) bool { return x.key() == key })); err != nil {
		log.Printf("removing a rule: %v", err)
	}
}

func (c *Controller) ruleFor(s *sysSeen) *Rule {
	c.loadRules()
	want := Rule{s.path, dialogText(s.dialog)}
	for i := range c.rules {
		if c.rules[i].key() == want.key() {
			return &c.rules[i]
		}
	}
	return nil
}

// ruleRows is the list for the UCU window, never null. c.mu is held.
func (c *Controller) ruleRows() []ruleRow {
	c.loadRules()
	out := []ruleRow{}
	for _, r := range c.rules {
		out = append(out, ruleRow{filepath.Base(r.Path), r.key()})
	}
	return out
}

// dropRules deletes the stored password and every rule after the system rejected the
// password. In-memory rules are always cleared even if deleting from the keychain fails,
// so an invalidated password is never auto-filled again. c.mu is held.
func (c *Controller) dropRules() error {
	err := c.setRules(nil)
	c.rules = nil
	c.rulesLoaded = true
	return err
}

// autoFill answers a dialog by its rule. A password the system refused is dropped with
// every rule, since they all fill it, and the user is asked: filling it again could lock
// the account. A fill that could not be carried out (the user was at the keyboard, the
// dialog would not come forward) leaves the rules as they are, and the user is asked this
// once.
func (c *Controller) autoFill(s *sysSeen) {
	c.mu.Lock()
	d := s.dialog
	wid := d.Window
	c.mu.Unlock()
	password, found, err := keychainGet(vaultName("password"))
	c.mu.Lock()
	clearFilling := func() {
		if a := c.autoDialogs[wid]; a != nil && a.pid == d.PID {
			a.filling = false
		}
	}
	if err != nil || !found {
		clearFilling()
		if cur := c.dialogs[wid]; cur != nil && !cur.gone && cur.dialog.PID == d.PID && cur.req == nil {
			c.openSystem(cur, false)
		}
		c.mu.Unlock()
		return
	}
	d = s.dialog
	press, origin, rulePath, rule := submitButton(d), s.origin, s.path, filepath.Base(s.path)
	c.mu.Unlock()
	outcome, sent := c.fillDialog(d, press, password, rulePath, origin.PID, false)
	var now platform.SysDialog
	stillThere := true
	if outcome == fillRejected || outcome == fillUnknown {
		now, stillThere = c.currentDialog(d) // reads it again, so not under c.mu
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	clearFilling()
	a := c.autoDialogs[wid]
	cur := c.dialogs[wid]
	if cur != nil && cur.dialog.PID != d.PID {
		cur = nil
	}
	if !sent {
		if cur != nil && !cur.gone && cur.req == nil {
			c.openSystem(cur, false)
		}
		return
	}
	switch outcome {
	case fillAccepted:
		nowAt := time.Now()
		if a != nil && a.pid == d.PID {
			a.claimed = nowAt
		}
		if cur != nil {
			cur.claimed = nowAt
		}
		c.publish(func(*Subscription) Event {
			return Event{Type: "request.auto", Title: dialogTitle(d), From: &origin, Rule: rule, At: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)}
		})
	case fillRejected:
		if err := c.dropRules(); err != nil {
			log.Printf("dropping the rules: %v", err)
		}
		if a != nil && a.pid == d.PID {
			a.rejected = true
		}
		go c.push()
		if stillThere && cur != nil && !cur.gone {
			cur.dialog = now
			if cur.req == nil {
				c.openSystem(cur, true)
			} else if !cur.req.ended {
				c.refreshCard(cur.req, true)
			}
		}
	case fillCancelled:
		// The user cancelled the dialog on the Mac: keep existing rules and do not refill.
	case fillUnknown:
		// Outcome unconfirmed (e.g. read timeout or hosted dialog): keep existing rules,
		// do not claim request.auto, and if the dialog is still there offer it to the user.
		if stillThere && cur != nil && !cur.gone {
			cur.dialog = now
			if cur.req == nil {
				c.openSystem(cur, false)
			}
		}
	}
}
