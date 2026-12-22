package browser

// The commands the extension runs (integrations/chrome/background.js), each with what
// it takes and returns. The JSON names are the extension's.

// OriginChanged is the error code of a command the extension refused because the tab
// is no longer on the site the daemon checked.
const OriginChanged = "origin_changed"

// Changed is the error code of an action the extension refused because its element is not
// what it was when the daemon judged the action (At.Expect).
const Changed = "changed"

// Tab is a tab as the extension describes it.
type Tab struct {
	ID     int    `json:"tabId"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Origin string `json:"origin"` // the site; "" for a page that is not http or https
}

// TabNow is a tab with what a command in it needs to know.
type TabNow struct {
	Tab
	Frames   []string `json:"frames"`   // the other sites embedded in its page
	Active   bool     `json:"active"`   // its window shows it
	Loading  bool     `json:"loading"`  // its page is not complete yet, and may run no command
	Shown    int      `json:"shown"`    // the tab its window shows
	WindowID int      `json:"windowId"` // the browser's own number for the window
	Window   Rect     `json:"window"`
}

// ListedTab is a tab in the list of every tab.
type ListedTab struct {
	Tab
	Focused  bool   `json:"focused"`  // the tab the user is looking at
	Browser  string `json:"-"`        // what its browser is called, "" while there is only one
	Who      string `json:"-"`        // the profile it is in (Linked)
	Idle     int    `json:"idle"`     // seconds since the user last used it, -1 when they never did
	Group    string `json:"group"`    // the title of the tab group it is in, if any
	OwnGroup bool   `json:"ownGroup"` // that group is the session's own
}

// Group describes a session's tab group to the extension (groups.js).
type Group struct {
	Session string `json:"session"`
	Title   string `json:"title"`
	Color   string `json:"color"`
	ID      *int   `json:"id"` // the group in that browser as last reported, filled in when sent
}

// Opened is a tab Open made, or one a click opened, and the session's group once the tab
// is in it.
type Opened struct {
	Tab
	GroupID    *int   `json:"groupId"`
	GroupError string `json:"groupError"` // why the tab is in no group
}

// At is where a command acts: a tab, while it is on the site the daemon just approved.
// ExpectOrigin is "" for a tab on no site, which only Navigate takes.
type At struct {
	TabID        int    `json:"tabId,omitempty"`
	ExpectOrigin string `json:"expectOrigin,omitempty"`
	// Frames are the sites embedded in the page whose documents may be read along with it.
	Frames []string `json:"frames,omitempty"`
	// Kept are those the user keeps agents out of.
	Kept []string `json:"kept,omitempty"`
	// DocumentID is the embedded document to act in, whose site is approved too; "" for the
	// tab's page.
	DocumentID string `json:"documentId,omitempty"`
	// Expect is what the element to act on was when the daemon judged the action: should it be
	// something else by then, nothing is done (Changed).
	Expect *Subject `json:"expect,omitempty"`
	// ExpectTo is the expected drag destination element when dragging to an element.
	ExpectTo *Subject `json:"expectTo,omitempty"`
	// Sites are the sites that have to be approved still when the command goes out.
	Sites []string `json:"-"`
	// FrameURLs are the full URLs from the tab down to DocumentID, for payment-page checks.
	FrameURLs []string `json:"-"`
	group     *Group
}

// Subject is an element as far as it matters to whether the user is asked and what they are
// asked about (subject in collect.js): its name and kind, the address of its document and
// where it leads, and for a field the button that sends its form and where to. About is what it
// is part of, as the row a "Delete" stands in; expected only of what the user was asked about,
// as much on a page changes by itself.
type Subject struct {
	Name     string  `json:"name"`
	URL      string  `json:"url"`
	Kind     string  `json:"kind"`
	To       string  `json:"to"`
	About    *string `json:"about,omitempty"`
	Submit   string  `json:"submit"`
	SubmitTo string  `json:"submitTo"`
	DropID   int     `json:"dropId,omitempty"` // per-document identity of the drop element resolved by spotsOf
}

// FrameSlot is how many numbers the elements of one document of a tab have: those of the
// page itself are below it, those of the documents embedded in it above. A number names one
// element as long as the tab is open, also once the page is gone (numbers.js).
const FrameSlot = 1000000

// Frame is an embedded document: its site, and the sites it is embedded in, from the tab's
// down to its own ("" for one that is not http or https).
type Frame struct {
	DocumentID string   `json:"documentId"`
	URL        string   `json:"url"`
	Origin     string   `json:"origin"`
	Chain      []string `json:"chain"`
	URLs       []string `json:"urls"`
}

// Page is a tab's page as text (snapshotPage in page.js).
type Page struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Mode is "changes" when Text holds only the lines that are new or different since
	// the session's last read, Gone counting those that went away; "full" otherwise.
	Mode           string `json:"mode"`
	Gone           int    `json:"gone"`
	Truncated      bool   `json:"truncated"` // the page goes on past Text
	Above          int    `json:"above"`     // lines above the viewport left out
	Below          int    `json:"below"`     // lines below it left out, of a long page not read whole
	BelowElements  int    `json:"belowElements"`
	ScrollY        int    `json:"scrollY"`
	PageHeight     int    `json:"pageHeight"`
	ViewportHeight int    `json:"viewportHeight"`
}

// Point is where on the screen a command acts, in points, with the frame of the window
// it shows in. Visible is false while the tab is not the one its window shows.
type Point struct {
	Visible bool    `json:"visible"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Window  Rect    `json:"window"`
}

// Rect is the frame of a window in screen points.
type Rect struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Title string  `json:"title"` // of the tab a browser window shows
}

// sessionArgs name a session and its group as last reported.
type sessionArgs struct {
	Session string `json:"session"`
	GroupID *int   `json:"groupId"`
}

// elementArgs name an element of the page by its number; 0 is the page itself.
type elementArgs struct {
	Element int `json:"element"`
}

// Tab describes one tab as it is now.
func (c Calls) Tab(id int) (TabNow, error) {
	var t TabNow
	l, err := c.do("tab", At{TabID: id}, nil, &t)
	if err == nil {
		c.hub.give(l, &t.ID)
		c.hub.give(l, &t.Shown)
	}
	return t, err
}

// Frame is the embedded document an element is in.
func (c Calls) Frame(at At, element int) (Frame, error) {
	var f Frame
	_, err := c.do("frame", at, elementArgs{element}, &f)
	return f, err
}

// Went is where a tab is once it was sent to an address.
type Went struct {
	URL     string `json:"url"`
	Went    bool   `json:"went"`    // it came to show another page, or another place in its page
	Failed  string `json:"failed"`  // why the browser did not open the address, as net::ERR_ABORTED for a download
	Loading bool   `json:"loading"` // it has not finished
}

// Answer is what any command that a dialog held up answers.
type Answer struct {
	Typed
	Went
}

// Navigate sends a tab to url and waits for the page to load.
func (c Calls) Navigate(at At, url string) (Went, error) {
	var r Went
	_, err := c.do("navigate", at, struct {
		URL string `json:"url"`
	}{url}, &r)
	return r, err
}

// Ready is why an action may not be done at at now, or nil: asked right before input goes to
// the page another way than by a command, which asks by itself.
func (c Calls) Ready(at At) error {
	if c.ctx.Err() != nil {
		return &Error{Code: "stopped", Message: "the call was cancelled"}
	}
	if c.ready == nil {
		return nil
	}
	return c.ready(at)
}

// Settle waits for a page load under way in a tab.
func (c Calls) Settle(at At) error {
	_, err := c.do("settle", at, nil, nil)
	return err
}

// Close closes a tab.
func (c Calls) Close(at At) error {
	_, err := c.do("close", at, nil, nil)
	return err
}

// Reading is how a snapshot is given to a session: at most MaxChars of it; with
// ChangesOnly, when little changed, only what did since the session's last read; with Peek
// those changes or no text at all.
type Reading struct {
	Session     string `json:"session"`
	MaxChars    int    `json:"maxChars"`
	Whole       bool   `json:"whole,omitempty"` // a long page whole, its passages uncut
	ChangesOnly bool   `json:"changesOnly"`
	Peek        bool   `json:"peek,omitempty"`
}

// FoundPage is the result of searching a tab's page lines by text and/or role.
type FoundPage struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	Text       string `json:"text"`
	Matches    int    `json:"matches"`
	Shown      int    `json:"shown"`
	TotalLines int    `json:"totalLines"`
}

// Find searches a tab's page (including embedded pages) by text and/or role.
func (c Calls) Find(at At, text, role string, limit int) (FoundPage, error) {
	var r FoundPage
	_, err := c.do("find", at, struct {
		Text  string `json:"text,omitempty"`
		Role  string `json:"role,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}{text, role, limit}, &r)
	return r, err
}

// Snapshot reads a tab's page as text.
func (c Calls) Snapshot(at At, how Reading) (Page, error) {
	var p Page
	_, err := c.do("snapshot", at, how, &p)
	return p, err
}

// Item is something on a page (collect.js): a passage of text, or an element. X, Y, W and H
// are in CSS pixels of the tab's viewport.
type Item struct {
	ID       int     `json:"id"`
	Text     *string `json:"text"` // of a passage, "## " before a heading
	Role     string  `json:"role"`
	Name     string  `json:"name"`
	Value    *string `json:"value"`
	On       *bool   `json:"on"` // of a check box, radio button or switch
	Choice   bool    `json:"choice"`
	Rich     bool    `json:"rich"`
	Disabled bool    `json:"disabled"`
	Selected bool    `json:"selected"`
	Focused  bool    `json:"focused"`
	Row      int     `json:"row"` // the table row or list item it is in
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
}

// Whole tells how much of a page a reading has: Unread counts the embedded pages that were
// just not to be read, as while they load (not those the user or the browser keeps agents out
// of), Loading is whether the page itself was still loading.
type Whole struct {
	Unread  int  `json:"unread"`
	Loading bool `json:"loading"`
}

// Elements reads what is on a tab's page as data.
func (c Calls) Elements(at At) ([]Item, Whole, error) {
	var r struct {
		Whole
		Items []Item `json:"items"`
	}
	_, err := c.do("elements", at, nil, &r)
	return r.Items, r.Whole, err
}

// Changes is what a page did since the last action in it: whether its text or elements
// changed, and in milliseconds how long ago the action and the last change were.
type Changes struct {
	Changed bool    `json:"changed"`
	Since   float64 `json:"since"`  // since the action
	Last    float64 `json:"last"`   // since the last change
	After   float64 `json:"after"`  // from the action to the last change
	Hidden  bool    `json:"hidden"` // the tab does not show: its timers go off up to a second late
}

func (c Calls) Changes(at At) (Changes, error) {
	var r Changes
	_, err := c.do("changes", at, nil, &r)
	return r, err
}

// Unusable is which of the elements nobody could use now: disabled, not shown, or under
// something else where the viewport shows them.
// Modal names the modal dialog open over the page, if one is.
func (c Calls) Unusable(at At, elements []int) (Unusable, error) {
	var r Unusable
	_, err := c.do("unusable", at, map[string]any{"elements": elements}, &r)
	return r, err
}

type Unusable struct {
	Unusable []int  `json:"unusable"`
	Modal    string `json:"modal"`
}

// Quiet is how still a page is.
type Quiet struct {
	Ready  bool    `json:"ready"`
	Hidden bool    `json:"hidden"`
	Quiet  float64 `json:"quiet"` // ms since something in it changed or a request of it ended
}

func (c Calls) Quiet(at At) (Quiet, error) {
	var r Quiet
	_, err := c.do("quiet", at, nil, &r)
	return r, err
}

// Hover has the pointer come over an element, as the page's script hears of it.
func (c Calls) Hover(at At, element int) error {
	_, err := c.do("hover", at, elementArgs{element}, nil)
	return err
}

// Probe is answered by the page at once unless something holds its script up.
func (c Calls) Probe(at At) error {
	_, err := c.do("probe", at, nil, nil)
	return err
}

// KeptInView is whether the page shows an embedded page of a site the user keeps agents out
// of (At.Kept).
func (c Calls) KeptInView(at At) (bool, error) {
	var r struct {
		InView bool `json:"inView"`
	}
	_, err := c.do("keptInView", at, nil, &r)
	return r.InView, err
}

// Row is a row of a table or an item of a list.
type Row struct {
	ID       int      `json:"id"`
	Cells    []string `json:"cells"`
	Selected bool     `json:"selected"`
	Header   bool     `json:"header"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
}

// Rows reads the rows of the page's tables and lists, or of one of them.
func (c Calls) Rows(at At, element int) ([]Row, Whole, error) {
	var r struct {
		Whole
		Rows []Row `json:"rows"`
	}
	_, err := c.do("rows", at, elementArgs{element}, &r)
	return r.Rows, r.Whole, err
}

// Subject is what an element is now.
func (c Calls) Subject(at At, element int) (Subject, error) {
	var r Subject
	_, err := c.do("name", at, elementArgs{element}, &r)
	return r, err
}

// Point is where an element is on the screen, scrolled into view.
func (c Calls) Point(at At, element int) (Point, error) {
	var p Point
	_, err := c.do("point", at, elementArgs{element}, &p)
	return p, err
}

// Acted is what an action in a page did besides: the tabs the page opened meanwhile, kept
// behind the tab their window shows, in the session's group, and the dialogs it opened that
// Chrome did not show but answered by itself.
type Acted struct {
	Opened  []Opened `json:"opened"`
	Dialogs []Unseen `json:"dialogs"`
	// Later is in how many milliseconds the last of the timers the page set meanwhile is due:
	// what it does with what was typed may begin only then.
	Later float64 `json:"later"`
	// DialogPending is true when a native <dialog> closed while the tab was hidden and
	// Chrome has not yet fired its trusted close event.
	DialogPending bool `json:"dialogPending"`
	// DialogHandledInline is true when the page already mutated content outside the closed
	// dialog during the action itself (not waiting for the close event).
	DialogHandledInline bool `json:"dialogHandledInline"`
}

// Unseen is a dialog Chrome did not show: an alert, confirm or prompt. Text is the page's.
type Unseen struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Click clicks an element and waits for a page load it starts. A link or form that opens
// a new tab has it opened in the background. An element that something lies over, or that is
// hidden or disabled, is not clicked unless forced. settle is how long a page load may take
// to begin, in milliseconds, 0 for the usual time.
func (c Calls) Click(at At, element int, force bool, settle int, group Group) (Acted, error) {
	var r Acted
	at.group = &group
	l, err := c.do("click", at, struct {
		elementArgs
		Force  bool `json:"force,omitempty"`
		Settle int  `json:"settle,omitempty"`
	}{elementArgs{element}, force, settle}, &r)
	c.gave(l, group, &r)
	return r, err
}

// Typed is what a field held a moment after it was written to (typeIntoElement in page.js).
// Of a password field only Same is told. Same is the page's word on whether the field holds
// what was written, if in its own way of writing it: nothing here compares them again.
type Typed struct {
	Acted
	Kind      string `json:"kind"`
	Same      bool   `json:"same"`
	Was       string `json:"was"`
	Holds     string `json:"holds"`
	Submitted bool   `json:"submitted"`
	// Replaced is a field the page put another in place of: what that one holds is not known.
	Replaced bool `json:"replaced"`
	// Unsent is why the form was not sent though the field holds what was written.
	Unsent string `json:"unsent"`
}

// Type replaces the text of a field, or picks a popup's option by its text; submit
// presses Return after.
func (c Calls) Type(at At, element int, text string, submit bool, settle int, group Group) (Typed, error) {
	var r Typed
	at.group = &group
	l, err := c.do("type", at, struct {
		elementArgs
		Text   string `json:"text"`
		Submit bool   `json:"submit"`
		Settle int    `json:"settle,omitempty"`
	}{elementArgs{element}, text, submit, settle}, &r)
	c.gave(l, group, &r.Acted)
	return r, err
}

// Scrolled tells whether a scroll moved anything, whether it was a region of the page that
// scrolls by itself, and which way there is more.
type Scrolled struct {
	Region     bool `json:"region"`
	Moved      bool `json:"moved"`
	Mutated    bool `json:"mutated"`
	Incomplete bool `json:"incomplete"`
	Up         bool `json:"up"`
	Down       bool `json:"down"`
	Left       bool `json:"left"`
	Right      bool `json:"right"`
	Hidden     bool `json:"hidden"` // the tab is not showing
}

// WaitPaint waits for Chrome to paint frames in a visible tab so deferred native dialog
// close events are delivered before the tab is unstaged.
func (c Calls) WaitPaint(at At) (bool, error) {
	var r struct {
		Painted bool `json:"painted"`
	}
	_, err := c.do("waitPaint", at, nil, &r)
	return r.Painted, err
}

// Scroll scrolls by screens, "up", "down", "left" or "right": the page, or the region an
// element is or is in. settle, unless 0, is how many milliseconds what comes into view gets to
// load while there is more to scroll to.
func (c Calls) Scroll(at At, element int, direction string, pages float64, settle int) (Scrolled, error) {
	var r Scrolled
	_, err := c.do("scroll", at, struct {
		elementArgs
		Direction string  `json:"direction"`
		Pages     float64 `json:"pages"`
		Settle    int     `json:"settle,omitempty"`
	}{elementArgs{element}, direction, pages, settle}, &r)
	return r, err
}

// PagePoint is a point of a page's viewport in CSS pixels; At is seconds after a press.
type PagePoint struct {
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	At float64 `json:"at"`
}

// Spots is where a press goes in a page (spotsOf in page.js) and, when Visible, how the
// page maps onto the screen: Origin plus the point scaled by the enclosing frames and Zoom.
type Spots struct {
	From    PagePoint  `json:"from"`
	To      PagePoint  `json:"to"`
	ToMid   *PagePoint `json:"toMid,omitempty"` // unclamped center of to_element when dragging to an element
	Drop    *Subject   `json:"drop,omitempty"`  // element currently under To
	Width   float64    `json:"width"`
	Height  float64    `json:"height"`
	Inner   bool       `json:"inner"` // a control inside the element takes a press anywhere in it
	Visible bool       `json:"visible"`
	Zoom    float64    `json:"zoom"`
	Origin  PagePoint  `json:"origin"`
	Scale   PagePoint  `json:"scale"`
	Window  Rect       `json:"window"`
}

// Spots finds where a press from element from goes: element to's middle or, with to 0,
// from's moved by dx, dy CSS pixels. From is scrolled into view. With reach, only when a
// click would reach from (Click), and at a place in it where one does; real is for a press of
// the window, which goes to whatever is there.
func (c Calls) Spots(at At, from, to int, dx, dy float64, reach, real bool) (Spots, error) {
	var s Spots
	_, err := c.do("spots", at, struct {
		elementArgs
		To    int     `json:"to"`
		DX    float64 `json:"dx"`
		DY    float64 `json:"dy"`
		Reach bool    `json:"reach,omitempty"`
		Real  bool    `json:"real,omitempty"`
	}{elementArgs{from}, to, dx, dy, reach, real}, &s)
	return s, err
}

// DropCheck inspects the current drop target at (x, y) without scrolling or re-checking the
// dragged source element, for pre-release verification in window and foreground modes.
func (c Calls) DropCheck(at At, from, to int, x, y float64, toMid *PagePoint, expectDropID int) (Spots, error) {
	type check struct {
		X            float64    `json:"x"`
		Y            float64    `json:"y"`
		ToMid        *PagePoint `json:"toMid,omitempty"`
		ExpectDropID int        `json:"expectDropId,omitempty"`
	}
	var s Spots
	_, err := c.do("spots", at, struct {
		elementArgs
		To        int   `json:"to,omitempty"`
		DropCheck check `json:"dropCheck"`
	}{elementArgs{from}, to, check{X: x, Y: y, ToMid: toMid, ExpectDropID: expectDropID}}, &s)
	return s, err
}

// Pressed is what a press in a page did: a drag and drop when what was pressed is
// draggable, Dropped when a drop target took it, Changed whether the page did anything then.
type Pressed struct {
	Acted
	DragAndDrop bool `json:"dragAndDrop"`
	Dropped     bool `json:"dropped"`
	Changed     bool `json:"changed"`
}

// DragEnd is the element and/or drop target a path was laid to.
type DragEnd struct {
	To     int      `json:"to,omitempty"`
	X      float64  `json:"x,omitempty"`
	Y      float64  `json:"y,omitempty"`
	Expect *Subject `json:"expect,omitempty"`
	Drop   *Subject `json:"drop,omitempty"`
}

// Press presses an element along a path of page points with events made in the page, and
// lets go up seconds after the press. With reach, only an element a click would reach (Click);
// with end, only while that is where it was.
func (c Calls) Press(at At, element int, path []PagePoint, up float64, reach bool, end *DragEnd, group Group) (Pressed, error) {
	var r Pressed
	at.group = &group
	l, err := c.do("press", at, struct {
		elementArgs
		Path  []PagePoint `json:"path"`
		Up    float64     `json:"up"`
		Reach bool        `json:"reach,omitempty"`
		End   *DragEnd    `json:"end,omitempty"`
	}{elementArgs{element}, path, up, reach, end}, &r)
	c.gave(l, group, &r.Acted)
	return r, err
}

// Show makes the tab the one its window shows, and returns the tab the window showed, 0 when
// it was this one.
func (c Calls) Show(at At) (before int, err error) {
	var r struct {
		ShownBefore *int `json:"shownBefore"`
	}
	l, err := c.do("show", at, nil, &r)
	if err != nil || r.ShownBefore == nil {
		return 0, err
	}
	c.hub.give(l, r.ShownBefore)
	return *r.ShownBefore, nil
}

// ShowBack has the window that shows one of tabs, which Show turned it to, show the tab
// before it again. A window the user has turned to another tab since is left alone.
func (c Calls) ShowBack(tabs []int, before int) error {
	l, _, err := c.hub.find(c.ctx, before)
	if err != nil || before == 0 {
		return err
	}
	_, err = c.do("showBack", At{TabID: before}, struct {
		Shown []int `json:"shown"`
	}{c.hub.idsIn(l, tabs)}, nil)
	return err
}

// gave has the tabs an action opened numbered as they are given out.
func (c Calls) gave(l *link, group Group, a *Acted) {
	for i := range a.Opened {
		c.hub.giveOpened(l, group.Session, &a.Opened[i])
	}
}

// Staged is the window of its own a tab of the session shows in (Stage).
type Staged struct {
	WindowID int  `json:"windowId"`
	Fresh    bool `json:"fresh"` // the window was just made
	Window   Rect `json:"window"`
}

// Stage shows the session's tab in a window of its own, behind the user's: for a picture of
// the page, or keys from outside it: one in its group, or one it opened (a group may not have
// been made). The tab leaves the session's group until Unstage.
func (c Calls) Stage(at At, group Group, opened bool, drawn []Rect) (Staged, error) {
	var r Staged
	at.group = &group
	_, err := c.do("stage", at, struct {
		Opened bool   `json:"opened"`
		Drawn  []Rect `json:"drawn,omitempty"` // where a window made now draws; none: anywhere
	}{opened, drawn}, &r)
	return r, err
}

// Unstage has a tab Stage showed go back to the window it was in, into the session's group.
func (c Calls) Unstage(tab int, group Group) error {
	_, err := c.do("unstage", At{TabID: tab, group: &group}, nil, nil)
	return err
}

// Shot is a picture of a page as its window shows it, in the page's own pixels.
type Shot struct {
	Image  []byte `json:"image"` // PNG
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Capture takes a picture of the page a tab shows, while its window shows that tab.
func (c Calls) Capture(at At) (Shot, error) {
	var r Shot
	_, err := c.do("capture", at, nil, &r)
	return r, err
}

// Focus gives an element of the page the keyboard, for keys from outside it.
func (c Calls) Focus(at At, element int) error {
	_, err := c.do("focus", at, elementArgs{element}, nil)
	return err
}
