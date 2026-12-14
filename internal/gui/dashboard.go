package gui

import (
	"image"
	"math"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

const (
	none action = iota
	pause
	resume
	start
	install
	uninstall
	notifications
	logs
)

type action uint8

type serviceState struct {
	title, detail      string
	action             action
	uninstall, waiting bool
}

type state struct {
	service               serviceState
	memory                commitment
	dark, muted, logError bool
}

type commitment struct {
	used, limit int64
	percent     int
}

type dashboard struct {
	state
	version, committed, percentage       string
	shaper                               *text.Shaper
	bell, check, warning, info, external *widget.Icon
	arrowUp                              *widget.Icon
	serviceIcons                         [5]*widget.Icon
	primary, toggle, open, remove        widget.Clickable
	backToTop                            widget.Clickable
	list                                 layout.List
	rows                                 []activityRow
}

func (view *dashboard) apply(current state, lines []activityRow) {
	if view.memory != current.memory {
		view.committed = gib(current.memory.used) + " of " + gib(current.memory.limit) + " GiB committed"
		view.percentage = strconv.Itoa(current.memory.percent) + "%"
	}

	view.state = current

	if len(lines) == 0 {
		return
	}

	// Anchor the visible record when reading older events, but follow new
	// activity automatically at the top of the list.
	if view.scrolled() {
		view.list.Position.First += len(lines)
	}

	view.rows = view.rows[:min(historyLimit, len(view.rows)+len(lines))]
	copy(view.rows[len(lines):], view.rows)
	copy(view.rows, lines)
}

func (view *dashboard) scrolled() bool {
	position := view.list.Position
	return position.First > 0 || position.Offset > 0
}

func (view *dashboard) layout(context layout.Context) action {
	colors := &lightPalette

	if view.dark {
		colors = &darkPalette
	}

	surface := canvas{context, colors, view.shaper}
	size := context.Constraints.Max

	paint.Fill(context.Ops, colors.background)

	compact := size.X < context.Dp(752)
	margin := context.Dp(28)

	if compact {
		margin = context.Dp(16)
	}

	right := size.X - margin
	heading := image.Rect(margin, 0, right, context.Dp(76.66))
	surface.label(heading, "Overview", 26, font.Bold, colors.primary, text.Start, 1)

	top := context.Dp(72)
	height := context.Dp(112.66)
	gap := context.Dp(12)
	width := (right - margin - gap) / 2

	if compact {
		width = right - margin
	}

	service := image.Rect(margin, top, margin+width, top+height)
	alerts := image.Rect(service.Max.X+gap, top, right, top+height)

	if compact {
		alerts = service.Add(image.Pt(0, height+context.Dp(10)))
	}

	command := view.serviceCard(surface, service)

	if view.notificationCard(surface, alerts) {
		command = notifications
	}

	listTop := alerts.Max.Y + context.Dp(56)
	listBottom := size.Y - context.Dp(56.66)
	section := image.Rect(margin, listTop-context.Dp(38), right, listTop-context.Dp(6))
	surface.label(section, "Recent activity", 16, font.Bold, colors.primary, text.Start, 1)

	if surface.link(&view.open, section, "Open logs", view.external) {
		command = logs
	}

	if listBottom > listTop {
		view.activity(surface, image.Rect(margin, listTop, right, listBottom), compact)

		if !view.logError && view.scrolled() {
			section.Max.X -= context.Dp(activityLinkWidth + 12)

			if surface.link(&view.backToTop, section, "Back to top", view.arrowUp) {
				view.list.ScrollTo(0)
				context.Execute(op.InvalidateCmd{})
			}
		}
	}

	footer := image.Rect(margin, listBottom, right, size.Y-context.Dp(4))
	surface.label(footer, view.version, 12, font.Normal, surface.secondary, text.Start, 1)

	if view.service.uninstall && surface.link(&view.remove, footer, "Uninstall service", nil) {
		command = uninstall
	}

	return command
}

func (view *dashboard) activity(surface canvas, bounds image.Rectangle, compact bool) {
	surface.round(bounds, cardRadius, surface.card)
	defer clip.UniformRRect(bounds, surface.Dp(cardRadius)).Push(surface.Ops).Pop()
	area, offset := surface.area(bounds)
	defer offset.Pop()

	if len(view.rows) == 0 || view.logError {
		message := "No activity yet"

		if view.logError {
			message = "Unable to read goom.log"
		}

		area.label(image.Rectangle{Max: bounds.Size()}, message, bodySize, font.Normal, surface.secondary, text.Middle, 1)

		return
	}

	view.list.Layout(area.Context, len(view.rows), func(context layout.Context, index int) layout.Dimensions {
		row := area
		row.Context = context

		return view.activityItem(row, index, compact)
	})
}

func (view *dashboard) activityItem(surface canvas, index int, compact bool) layout.Dimensions {
	row := &view.rows[index]
	width := surface.Constraints.Max.X
	height := surface.Dp(57.33)

	if row.detail != "" {
		height = surface.Dp(64.66)
	}

	padding := surface.Dp(16)
	stamp := row.stamp

	if compact {
		padding = surface.Dp(10)
		stamp = stamp[strings.LastIndexByte(stamp, ' ')+1:]
	}

	marker := surface.info
	symbol := view.info

	switch {
	case row.warning:
		marker = surface.warning
		symbol = view.warning
	case row.success:
		marker = surface.success
		symbol = view.check
	}

	center := image.Pt(padding+surface.Dp(30)/2, (height-1)/2)
	surface.circle(center, 30, marker.fill)
	surface.icon(symbol, center, 18, marker.ink)
	left := padding + surface.Dp(42)
	right := width - padding
	title := image.Rect(left, 0, right, height)

	if row.detail != "" {
		title.Max.Y -= surface.Dp(20)
		detail := image.Rect(left, surface.Dp(21), right, height)
		surface.label(detail, row.detail, 12, font.Normal, surface.secondary, text.Start, 1)
	}

	if stamp != "" {
		surface.label(title, stamp, 12, font.Normal, surface.secondary, text.End, 1)

		if compact {
			title.Max.X -= surface.Dp(62)
		} else {
			title.Max.X -= surface.Dp(118)
		}
	}

	surface.label(title, row.title, 14, font.Normal, surface.primary, text.Start, 1)

	if index < len(view.rows)-1 {
		line := image.Rect(left, height-1, right, height)
		paint.FillShape(surface.Ops, surface.rule, clip.Rect(line).Op())
	}

	return layout.Dimensions{Size: image.Pt(width, height)}
}

func newDashboard(version string) (*dashboard, error) {
	shaper, err := newShaper()
	if err != nil {
		return nil, err
	}

	view := &dashboard{
		state:   state{service: serviceState{title: "Checking service...", detail: "Waiting for Windows."}},
		version: "goom " + version,
		shaper:  shaper,
		rows:    make([]activityRow, 0, historyLimit),
		list:    layout.List{Axis: layout.Vertical},
	}

	view.bell, _ = widget.NewIcon(icons.SocialNotificationsNone)
	view.external, _ = widget.NewIcon(icons.ActionOpenInNew)
	view.arrowUp, _ = widget.NewIcon(icons.NavigationArrowUpward)
	view.check, _ = widget.NewIcon(icons.NavigationCheck)
	view.warning, _ = widget.NewIcon(icons.AlertErrorOutline)
	view.info, _ = widget.NewIcon(icons.ActionInfoOutline)
	view.serviceIcons[pause], _ = widget.NewIcon(icons.AVPause)
	view.serviceIcons[resume], _ = widget.NewIcon(icons.AVPlayArrow)
	view.serviceIcons[start] = view.serviceIcons[resume]
	view.serviceIcons[install], _ = widget.NewIcon(icons.ContentAdd)

	return view, nil
}

// Store only the precision displayed. Small changes in system commit then
// don't trigger shaper work or GPU frames while the dashboard is idle.
func usage(used, limit uint64) commitment {
	if limit == 0 {
		return commitment{}
	}

	return commitment{
		used:    int64(math.Round(float64(used) * 10 / (1 << 30))),
		limit:   int64(math.Round(float64(limit) * 10 / (1 << 30))),
		percent: min(100, int(math.Round(float64(used)*100/float64(limit)))),
	}
}

func gib(tenths int64) string {
	return strconv.FormatFloat(float64(tenths)/10, 'f', -1, 64)
}
