package platform

// The banners of agents' requests (panel.m): app approval, confirmation before a risky
// action or on a payment page, handing a step to the user. They sit where Windows shows its
// notifications, at the bottom right of the pointer's display, stacked upward, oldest
// nearest the taskbar. They never take the keyboard; one click answers.

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	bannerWidth = 356
	bannerPad   = 12
	bannerGap   = 10 // between banners, and from the work area's bottom
	bannerEdge  = 14 // from the work area's right
	bannerIcon  = 38
	bannerBadge = 18
)

var (
	bannerBox     = s.Of(s.Width(bannerWidth), s.Padding(bannerPad), s.Gap(11))
	bannerTitle   = s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	bannerWhen    = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	bannerMessage = s.Of(s.FontSize(12.5), s.Opacity(0.82))
	bannerRow     = s.Of(s.Direction(s.Horizontal), s.Gap(6), s.Width(s.Fill))
	bannerButton  = s.Of(s.Grow(1), s.Shrink(1), s.Basis(0), s.MinWidth(0), s.Height(30), s.Radius(15))
	bannerMore    = s.Of(s.Width(30), s.Height(30), s.Padding(0), s.MinWidth(0), s.Radius(15), s.NoShrink(true))
	bannerTrack   = s.Of(s.Height(3), s.Radius(1.5), s.MarginX(4), s.Background(s.Palette.Border), s.Overflow(s.Clip))
	bannerFill    = s.Of(s.Height(3), s.Radius(1.5), s.Background(s.Palette.TextMuted))
)

type banner struct {
	spec    PromptSpec
	win     *mygo.Window
	root    ui.Element
	display mygo.Display // where it shows: the pointer's display as it opened
	height  int
	at      mygo.Rectangle
	shown   bool
	done    chan int // one answer
	ended   bool
	more    *ui.Signal[bool]
	elapsed *ui.Signal[float64] // seconds into the countdown
	stop    chan struct{}       // ends the window's current move
}

// The open banners, oldest first, and the tokens of those dismissed before they showed.
// Main thread only.
var (
	banners        []*banner
	dismissedEarly = map[string]bool{}
)

// Prompt shows a banner and waits for a button; it returns the button's index, or -1 when
// timeout seconds pass first or it is dismissed. With a countdown, the default button is
// chosen when it ends.
func Prompt(spec PromptSpec, timeout float64) int {
	if !uiUp() {
		return -1
	}
	done := make(chan int, 1)
	var b *banner
	mygo.RunOnMain(func() {
		if spec.Token != "" && dismissedEarly[spec.Token] {
			delete(dismissedEarly, spec.Token)
			return
		}
		b = openBanner(spec, done)
	})
	if b == nil {
		return -1
	}
	select {
	case c := <-done:
		return c
	case <-time.After(time.Duration(timeout * float64(time.Second))):
		mygo.RunOnMain(func() { b.finish(-1) })
		return <-done
	}
}

// DismissPrompt closes one open prompt as unanswered (the phone answered first). One
// dismissed before it showed does not show. It returns at once, as on macOS: the approvals
// call it holding their lock, which the window's own handlers wait for on the main thread.
func DismissPrompt(token string) {
	if !uiUp() {
		return
	}
	mygo.App.WhenReady(func() {
		open := false
		for _, b := range append([]*banner(nil), banners...) {
			if b.spec.Token == token {
				open = true
				b.finish(-1)
			}
		}
		if !open {
			dismissedEarly[token] = true
		}
	})
}

// BannerRoom is the height banners have on the lowest display, above the taskbar.
func BannerRoom() float64 {
	screens, _ := Screens()
	room := 0.0
	for _, s := range screens {
		if h := s.H/s.Scale - 48 - bannerGap; room == 0 || h < room {
			room = h
		}
	}
	return room
}

func uiUp() bool {
	gui.mu.Lock()
	defer gui.mu.Unlock()
	return gui.ready
}

func openBanner(spec PromptSpec, done chan int) *banner {
	b := &banner{spec: spec, done: done, more: ui.NewSignal(false), elapsed: ui.NewSignal(0.0),
		display: mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())}
	title := spec.Title
	if title == "" {
		title = "UCU"
	}
	b.win = mygo.NewWindow(mygo.WindowOptions{
		Title: title, Width: bannerWidth, Height: 120, Hidden: true,
		Frameless: true, Transparent: true, Vibrancy: mygo.VibrancyAcrylic, CornerRadius: 22,
		AlwaysOnTop: true, SkipTaskbar: true, DisableFocus: true, DisableResize: true,
		DisableMinimize: true, DisableMaximize: true, DisableFullScreen: true,
		Content: ui.View(b.view),
	})
	banners = append(banners, b)
	return b
}

func (b *banner) view() {
	c := ui.Current()
	c.Root().Style(s.Background(s.Transparent))
	sp := b.spec
	b.root = ui.Column().Style(bannerBox).Children(func() {
		ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(10), s.Align(s.Start), s.Width(s.Fill))).Children(func() {
			promptIcon(sp)
			ui.Column().Style(s.Of(s.Gap(2), s.Grow(1), s.Shrink(1), s.MinWidth(0))).Children(func() {
				ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Baseline), s.Width(s.Fill))).Children(func() {
					ui.Text(sp.Title).Style(bannerTitle)
					ui.Text(b.when).Style(bannerWhen)
				})
				if sp.Message != "" {
					ui.Text(sp.Message).Style(bannerMessage)
				}
			})
		})
		ui.Row().Style(bannerRow).Children(func() {
			for _, i := range sp.Row {
				b.button(i)
			}
			if len(sp.More) > 0 {
				ui.Show(func() bool { return !b.more.Get() }, func() {
					ui.Button("").Label(tr("More Options")).Style(bannerMore).OnClick(b.showMore).Children(func() {
						symbol("ellipsis", 16, s.Palette.Text)
					})
				})
			}
		})
		if len(sp.More) > 0 {
			ui.Show(b.more, func() {
				ui.Row().Style(bannerRow).Children(func() {
					for _, i := range sp.More {
						b.button(i)
					}
				})
			})
		}
		if sp.Countdown > 0 {
			ui.Box().Style(bannerTrack).Children(func() {
				ui.Box().Style(s.Of(bannerFill, s.Dynamic(func() s.Attr {
					return s.Width(s.Percent(float32(100 * math.Min(1, b.elapsed.Get()/sp.Countdown))))
				})))
			})
		}
	})
	if sp.Countdown > 0 {
		ui.OnFrame(func(f ui.Frame) bool {
			b.elapsed.Update(func(e float64) float64 { return e + f.Delta.Seconds() })
			if b.elapsed.Peek() >= sp.Countdown {
				b.finish(sp.Default)
				return false
			}
			return true
		})
	}
	c.Post(b.appear)
}

// when is "now", or the seconds left of the countdown.
func (b *banner) when() string {
	if b.spec.Countdown <= 0 {
		return tr("now")
	}
	left := int(math.Ceil(b.spec.Countdown - b.elapsed.Get()))
	return tr("in %d s", fmt.Sprint(max(left, 0)))
}

func (b *banner) button(i int) {
	if i < 0 || i >= len(b.spec.Buttons) {
		return
	}
	st := bannerButton
	for _, d := range b.spec.Danger {
		if d == i {
			st = s.Of(st, s.TextColor(s.Palette.Danger))
		}
	}
	ui.Button(b.spec.Buttons[i]).Style(st).OnClick(func() { b.finish(i) })
}

func (b *banner) showMore() {
	b.more.Set(true)
	ui.Current().Post(func() { b.fit(true) })
}

// fit sizes the banner to its content and restacks the banners.
func (b *banner) fit(animate bool) {
	_, h := b.root.MeasureWithin(bannerWidth, 1e30)
	b.height = int(math.Ceil(float64(h)))
	restackBanners(animate)
}

// appear places the banner, then slides it in from the right, as a notification does.
func (b *banner) appear() {
	if b.ended {
		return
	}
	b.fit(true)
	to := b.at
	from := to
	from.X += 24
	b.win.SetBounds(from)
	b.win.ShowInactive()
	b.shown = true
	b.move(from, to, 240*time.Millisecond)
}

func (b *banner) finish(choice int) {
	if b.ended {
		return
	}
	b.ended = true
	if b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
	for i, o := range banners {
		if o == b {
			banners = append(banners[:i], banners[i+1:]...)
			break
		}
	}
	b.win.Close()
	restackBanners(true)
	b.done <- choice
}

// restackBanners places the banners up from the bottom right of each display's work area.
func restackBanners(animate bool) {
	bottoms := map[int64]int{}
	for _, b := range banners {
		area := b.display.WorkArea
		bottom, ok := bottoms[b.display.ID]
		if !ok {
			bottom = area.Y + area.Height - bannerGap
		}
		h := max(b.height, 1)
		r := mygo.Rectangle{X: area.X + area.Width - bannerWidth - bannerEdge, Y: bottom - h, Width: bannerWidth, Height: h}
		bottoms[b.display.ID] = r.Y - bannerGap
		if r == b.at {
			continue
		}
		from := b.at
		b.at = r
		if animate && b.shown {
			b.move(from, r, 200*time.Millisecond)
		} else {
			b.win.SetBounds(r)
		}
	}
}

// move takes the window from one place to another, easing out. Main thread.
func (b *banner) move(from, to mygo.Rectangle, d time.Duration) {
	if b.stop != nil {
		close(b.stop)
	}
	stop := make(chan struct{})
	b.stop = stop
	go func() {
		start := time.Now()
		tick := time.NewTicker(time.Second / 60)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			u := math.Min(1, float64(time.Since(start))/float64(d))
			e := 1 - math.Pow(1-u, 3)
			lerp := func(a, b int) int { return a + int(math.Round(float64(b-a)*e)) }
			r := mygo.Rectangle{X: lerp(from.X, to.X), Y: lerp(from.Y, to.Y), Width: to.Width, Height: to.Height}
			mygo.RunOnMain(func() {
				select {
				case <-stop:
				default:
					b.win.SetBounds(r)
				}
			})
			if u >= 1 {
				return
			}
		}
	}()
}

// promptIcon is the banner's icon: an app's, or a symbol, with a small second icon on its
// corner.
func promptIcon(sp PromptSpec) {
	box := s.Of(s.Width(bannerIcon), s.Height(bannerIcon), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	ui.Box().Style(box).Children(func() {
		tint := s.Palette.TextMuted
		if sp.Tint == "yellow" {
			tint = s.Palette.Warning
		}
		if bmp := iconOf(sp.Icon); bmp != nil {
			ui.Image(bmp).Style(s.Width(bannerIcon), s.Height(bannerIcon))
		} else if isPath(sp.Icon) { // a program without an icon of its own
			symbol("app", 31, tint).Style(s.Width(bannerIcon), s.Height(bannerIcon))
		} else {
			symbol(sp.Icon, 31, tint).Style(s.Width(bannerIcon), s.Height(bannerIcon))
		}
		var badge *ui.Bitmap
		if sp.Badge == "ucu" {
			badge = ucuIcon()
		} else {
			badge = iconOf(sp.Badge)
		}
		if badge != nil {
			ui.Image(badge).Style(s.Position(s.Absolute), s.Right(-4), s.Bottom(-3), s.Width(bannerBadge), s.Height(bannerBadge))
		}
	})
}

// iconOf is the icon of an executable's path, nil for a symbol's name or a program
// without one.
func iconOf(icon string) *ui.Bitmap {
	if icon == "" || !isPath(icon) {
		return nil
	}
	return appIcon(icon)
}
