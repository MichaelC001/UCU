package browser

// The commands the extension runs (integrations/chrome/background.js), each with what
// it takes and returns. The JSON names are the extension's.

// OriginChanged is the error code of a command the extension refused because the tab
// is no longer on the site the daemon checked.
const OriginChanged = "origin_changed"

// Tab is a tab as the extension describes it.
type Tab struct {
	ID     int    `json:"tabId"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Origin string `json:"origin"` // the site; "" for a page that is not http or https
}

// ListedTab is a tab in the list of every tab.
type ListedTab struct {
	Tab
	Focused  bool   `json:"focused"`  // the tab the user is looking at
	Group    string `json:"group"`    // the title of the tab group it is in, if any
	OwnGroup bool   `json:"ownGroup"` // that group is the session's own
}

// Group describes a session's tab group to the extension (groups.js).
type Group struct {
	Session string `json:"session"`
	Title   string `json:"title"`
	Color   string `json:"color"`
	ID      *int   `json:"id"` // the group as last reported; nil when there is none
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
	TabID        int    `json:"tabId"`
	ExpectOrigin string `json:"expectOrigin,omitempty"`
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

// Rect is a frame in screen points.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// sessionArgs name a session and its group as last reported.
type sessionArgs struct {
	Session string `json:"session"`
	GroupID *int   `json:"groupId"`
}

// elementArgs name an element of the page by its number; 0 is the page itself.
type elementArgs struct {
	At
	Element int `json:"element"`
}

// Tabs lists every tab, marking those in the session's group.
func (h *Hub) Tabs(session string, group *int) ([]ListedTab, error) {
	var r struct {
		Tabs []ListedTab `json:"tabs"`
	}
	err := h.call("tabs", sessionArgs{session, group}, &r)
	return r.Tabs, err
}

// Tab describes one tab as it is now.
func (h *Hub) Tab(id int) (Tab, error) {
	var t Tab
	err := h.call("tab", At{TabID: id}, &t)
	return t, err
}

// Open opens url in a background tab of the session's group, once it has loaded.
func (h *Hub) Open(url string, group Group) (Opened, error) {
	var o Opened
	err := h.call("open", struct {
		URL   string `json:"url"`
		Group Group  `json:"group"`
	}{url, group}, &o)
	return o, err
}

// EndSession closes the tabs the session opened (tabs) that are still in its group, which
// goes with them; other tabs in the group stay open, out of it.
func (h *Hub) EndSession(session string, group *int, tabs []int) error {
	return h.call("endSession", struct {
		sessionArgs
		Tabs []int `json:"tabs"`
	}{sessionArgs{session, group}, tabs}, nil)
}

// Navigate sends a tab to url and waits for the page to load.
func (h *Hub) Navigate(at At, url string) error {
	return h.call("navigate", struct {
		At
		URL string `json:"url"`
	}{at, url}, nil)
}

// Close closes a tab.
func (h *Hub) Close(at At) error { return h.call("close", at, nil) }

// Snapshot reads a tab's page, at most maxChars of it; with changesOnly, when little
// changed, only what did since the session's last read.
func (h *Hub) Snapshot(at At, session string, maxChars int, changesOnly bool) (Page, error) {
	var p Page
	err := h.call("snapshot", struct {
		At
		Session     string `json:"session"`
		MaxChars    int    `json:"maxChars"`
		ChangesOnly bool   `json:"changesOnly"`
	}{at, session, maxChars, changesOnly}, &p)
	return p, err
}

// Name is the name of an element as a click on it reads: its label or text.
func (h *Hub) Name(at At, element int) (string, error) {
	var r struct {
		Name string `json:"name"`
	}
	err := h.call("name", elementArgs{at, element}, &r)
	return r.Name, err
}

// Point is where an element is on the screen, scrolled into view.
func (h *Hub) Point(at At, element int) (Point, error) {
	var p Point
	err := h.call("point", elementArgs{at, element}, &p)
	return p, err
}

// acted is what an action in a page answers: the tabs the page opened meanwhile, kept
// behind the tab their window shows, in the session's group.
type acted struct {
	Opened []Opened `json:"opened"`
}

// Click clicks an element and waits for a page load it starts. A link or form that opens
// a new tab has it opened in the background; the tabs the click opened are returned.
func (h *Hub) Click(at At, element int, group Group) ([]Opened, error) {
	var r acted
	err := h.call("click", struct {
		elementArgs
		Group Group `json:"group"`
	}{elementArgs{at, element}, group}, &r)
	return r.Opened, err
}

// Type replaces the text of a field, or picks a popup's option by its text; submit
// presses Return after. The tabs that opened are returned, as by Click.
func (h *Hub) Type(at At, element int, text string, submit bool, group Group) ([]Opened, error) {
	var r acted
	err := h.call("type", struct {
		elementArgs
		Text   string `json:"text"`
		Submit bool   `json:"submit"`
		Group  Group  `json:"group"`
	}{elementArgs{at, element}, text, submit, group}, &r)
	return r.Opened, err
}

// Scroll scrolls the page by screens, "up" or "down".
func (h *Hub) Scroll(at At, direction string, pages float64) error {
	return h.call("scroll", struct {
		At
		Direction string  `json:"direction"`
		Pages     float64 `json:"pages"`
	}{at, direction, pages}, nil)
}

// PagePoint is a point of a page's viewport in CSS pixels; At is seconds after a press.
type PagePoint struct {
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	At float64 `json:"at"`
}

// Spots is where a press goes in a page (spotsOf in page.js) and, when Visible, how the
// page maps onto the screen: a page point (x, y) is at Origin + (x, y) * Zoom, in Window.
type Spots struct {
	From    PagePoint `json:"from"`
	To      PagePoint `json:"to"`
	Width   float64   `json:"width"`
	Height  float64   `json:"height"`
	Visible bool      `json:"visible"`
	Zoom    float64   `json:"zoom"`
	Origin  PagePoint `json:"origin"`
	Window  Rect      `json:"window"`
}

// Spots finds where a press from element from goes: element to's middle or, with to 0,
// from's moved by dx, dy CSS pixels. From is scrolled into view.
func (h *Hub) Spots(at At, from, to int, dx, dy float64) (Spots, error) {
	var s Spots
	err := h.call("spots", struct {
		elementArgs
		To int     `json:"to"`
		DX float64 `json:"dx"`
		DY float64 `json:"dy"`
	}{elementArgs{at, from}, to, dx, dy}, &s)
	return s, err
}

// Pressed is what a press in a page did: a drag and drop when what was pressed is
// draggable, Dropped when a drop target took it.
type Pressed struct {
	DragAndDrop bool     `json:"dragAndDrop"`
	Dropped     bool     `json:"dropped"`
	Opened      []Opened `json:"opened"`
}

// Press presses an element along a path of page points with events made in the page, and
// lets go up seconds after the press.
func (h *Hub) Press(at At, element int, path []PagePoint, up float64, group Group) (Pressed, error) {
	var r Pressed
	err := h.call("press", struct {
		elementArgs
		Path  []PagePoint `json:"path"`
		Up    float64     `json:"up"`
		Group Group       `json:"group"`
	}{elementArgs{at, element}, path, up, group}, &r)
	return r, err
}

// Show makes the tab the one its window shows; ShowBack, given what Show returned, shows
// the tab the window showed before.
func (h *Hub) Show(at At) (shownBefore *int, err error) {
	var r struct {
		ShownBefore *int `json:"shownBefore"`
	}
	err = h.call("show", at, &r)
	return r.ShownBefore, err
}

func (h *Hub) ShowBack(tabID int, shownBefore *int) error {
	if shownBefore == nil {
		return nil
	}
	return h.call("showBack", struct {
		TabID       int  `json:"tabId"`
		ShownBefore *int `json:"shownBefore"`
	}{tabID, shownBefore}, nil)
}
