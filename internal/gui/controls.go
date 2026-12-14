package gui

import (
	"image"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
)

func (view *dashboard) serviceCard(surface canvas, bounds image.Rectangle) action {
	surface.round(bounds, cardRadius, surface.card)
	card, offset := surface.area(bounds)
	defer offset.Pop()

	left := card.Dp(20)
	right := bounds.Dx() - left
	status := view.service
	indicator := card.secondary

	if status.action == pause && status.detail == "" {
		indicator = card.success.ink
	} else if status.action == resume || status.action == pause {
		indicator = card.warning.ink
	}

	card.circle(image.Pt(left+card.Dp(4.5), card.Dp(33)), 9, indicator)
	command := none
	titleRight := right

	if status.action != none {
		width := card.Dp(84.66)

		if status.action == resume {
			width = card.Dp(96)
		}

		titleRight = right - width - card.Dp(6)

		button := image.Rect(right-width, card.Dp(18), right, card.Dp(49.33))
		if view.serviceButton(card, button) {
			command = status.action
		}
	}

	title := image.Rect(left+card.Dp(19), 0, titleRight, card.Dp(67.33))
	card.label(title, status.title, cardTitleSize, font.SemiBold, card.primary, text.Start, 1)

	if status.detail != "" || view.memory.limit == 0 {
		detail := status.detail
		if detail == "" {
			detail = "Memory usage unavailable"
		}

		card.label(image.Rect(left, card.Dp(60), right, card.Dp(96)), detail, bodySize, font.Normal, card.secondary, text.Start, 2)

		return command
	}

	line := image.Rect(left, card.Dp(60), right, card.Dp(83))
	card.label(line, view.percentage, bodySize, font.Normal, card.primary, text.End, 1)
	line.Max.X -= card.Dp(48)
	card.label(line, view.committed, bodySize, font.Normal, card.secondary, text.Start, 1)
	bar := image.Rect(left, card.Dp(89.33), right, card.Dp(94.66))
	card.round(bar, 3, card.control)
	bar.Max.X = left + bar.Dx()*view.memory.percent/100

	if !bar.Empty() {
		card.round(bar, 3, accent)
	}

	return command
}

func (view *dashboard) serviceButton(surface canvas, bounds image.Rectangle) bool {
	labels := [...]string{pause: "Pause", resume: "Resume", install: "Install", start: "Start"}
	label := labels[view.service.action]

	if view.service.waiting {
		surface.Context = surface.Disabled()
	}

	return surface.button(&view.primary, bounds, label, func(button canvas) {
		fill := button.control
		ink := button.primary

		if !button.Enabled() {
			ink = button.secondary
		} else if view.primary.Hovered() && !view.primary.Pressed() {
			fill = button.hover
		}

		button.round(image.Rectangle{Max: bounds.Size()}, buttonRadius, fill)
		button.icon(view.serviceIcons[view.service.action], image.Pt(button.Dp(20), bounds.Dy()/2), 16, ink)
		textArea := image.Rect(button.Dp(33), 0, bounds.Dx(), bounds.Dy())
		button.label(textArea, label, bodySize, font.Normal, ink, text.Start, 1)
	})
}

func (view *dashboard) notificationCard(surface canvas, bounds image.Rectangle) bool {
	surface.round(bounds, cardRadius, surface.card)

	card, offset := surface.area(bounds)
	defer offset.Pop()

	left := card.Dp(20)
	right := bounds.Dx() - left
	card.icon(view.bell, image.Pt(left+card.Dp(10), card.Dp(34)), 20, card.primary)

	title := image.Rect(left+card.Dp(28), 0, right-card.Dp(44), card.Dp(67.33))
	card.label(title, "Notifications", cardTitleSize, font.SemiBold, card.primary, text.Start, 1)

	description := image.Rect(left, card.Dp(61), right, card.Dp(96))
	card.label(description, "Alert me when memory grows rapidly or goom ends a process.", bodySize, font.Normal, card.secondary, text.Start, 2)

	target := image.Rect(right-card.Dp(42), card.Dp(18), right+card.Dp(6), card.Dp(50))

	return card.button(&view.toggle, target, "Notifications", func(button canvas) {
		semantic.Switch.Add(button.Ops)
		semantic.SelectedOp(!view.muted).Add(button.Ops)
		track := button.track
		thumb := accent
		center := image.Pt(button.Dp(32), button.Dp(16))

		if view.muted {
			track = button.control
			thumb = button.secondary
			center.X = button.Dp(16)
		}

		button.round(image.Rect(button.Dp(6), button.Dp(8), button.Dp(42), button.Dp(24)), 8, track)

		if view.toggle.Hovered() {
			button.circle(center, 22, button.secondary)
		}

		button.circle(center, 20, thumb)
	})
}

func (surface canvas) link(click *widget.Clickable, bounds image.Rectangle, label string, icon *widget.Icon) bool {
	width := surface.Dp(116)

	if icon != nil {
		width = surface.Dp(activityLinkWidth)
	}

	bounds.Min.X = bounds.Max.X - width

	return surface.button(click, bounds, label, func(button canvas) {
		ink := button.secondary
		area := image.Rectangle{Max: bounds.Size()}
		highlight := click.Hovered() || click.Pressed()

		if icon != nil {
			ink = accent
			button.icon(icon, image.Pt(width-button.Dp(8), bounds.Dy()/2), 15, ink)
			area.Max.X -= button.Dp(21)
		} else if highlight {
			ink = button.primary
		}

		caption := button.label(area, label, bodySize, font.Normal, ink, text.End, 1)

		if icon != nil && highlight {
			line := image.Rect(caption.Min.X, caption.Max.Y, caption.Max.X, caption.Max.Y+button.Dp(1))
			paint.FillShape(button.Ops, accent, clip.Rect(line).Op())
		}
	})
}

func (surface canvas) button(click *widget.Clickable, bounds image.Rectangle, label string, draw func(canvas)) bool {
	button, offset := surface.area(bounds)
	defer offset.Pop()

	clicked := click.Clicked(button.Context)

	click.Layout(button.Context, func(context layout.Context) layout.Dimensions {
		semantic.Button.Add(context.Ops)
		semantic.LabelOp(label).Add(context.Ops)

		if context.Enabled() {
			pointer.CursorPointer.Add(context.Ops)
		}

		draw(button)

		if context.Focused(click) {
			frame := clip.UniformRRect(image.Rectangle{Max: bounds.Size()}.Inset(1), context.Dp(buttonRadius)-1)
			paint.FillShape(context.Ops, accent, clip.Stroke{Path: frame.Path(context.Ops), Width: 1.5}.Op())
		}

		return layout.Dimensions{Size: bounds.Size()}
	})

	return clicked && button.Enabled()
}
