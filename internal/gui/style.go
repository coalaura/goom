package gui

import (
	_ "embed"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

const (
	activityLinkWidth = 98
	cardRadius        = 10
	buttonRadius      = 6
	cardTitleSize     = 15.5
	bodySize          = 13.33
)

type palette struct {
	background, card, control, hover, rule color.NRGBA
	primary, secondary, track              color.NRGBA
	success, warning, info                 badge
}

type badge struct {
	ink, fill color.NRGBA
}

type canvas struct {
	layout.Context
	*palette
	shaper *text.Shaper
}

var (
	//go:embed inter-400.ttf
	regular []byte
	//go:embed inter-600.ttf
	semibold []byte
	//go:embed inter-700.ttf
	bold []byte

	accent = rgb(0x00add8)

	darkPalette = palette{
		background: rgb(0x141618),
		card:       rgb(0x202326),
		control:    rgb(0x34383d),
		hover:      rgb(0x42474d),
		rule:       rgb(0x323539),
		primary:    rgb(0xf4f5f6),
		secondary:  rgb(0xadb4bc),
		track:      rgb(0x15566a),
		success:    badge{rgb(0x62d7a4), rgb(0x2c5242)},
		warning:    badge{rgb(0xffba57), rgb(0x5c4831)},
		info:       badge{rgb(0xadb4bc), rgb(0x43464a)},
	}

	lightPalette = palette{
		background: rgb(0xf5f6f7),
		card:       rgb(0xffffff),
		control:    rgb(0xebeef1),
		hover:      rgb(0xdfe4e8),
		rule:       rgb(0xe4e7e9),
		primary:    rgb(0x151c24),
		secondary:  rgb(0x596572),
		track:      rgb(0x99deef),
		success:    badge{rgb(0x087558), rgb(0xf3f5f4)},
		warning:    badge{rgb(0xb55200), rgb(0xf8f4f3)},
		info:       badge{rgb(0x596572), rgb(0xf4f5f5)},
	}
)

func (surface canvas) area(bounds image.Rectangle) (canvas, op.TransformStack) {
	surface.Constraints = layout.Exact(bounds.Size())

	return surface, op.Offset(bounds.Min).Push(surface.Ops)
}

func (surface canvas) round(bounds image.Rectangle, radius unit.Dp, fill color.NRGBA) {
	curve := min(surface.Dp(radius), bounds.Dx()/2, bounds.Dy()/2)
	paint.FillShape(surface.Ops, fill, clip.UniformRRect(bounds, curve).Op(surface.Ops))
}

func (surface canvas) circle(center image.Point, diameter unit.Dp, fill color.NRGBA) {
	size := surface.Dp(diameter)
	start := center.Sub(image.Pt(size/2, size/2))
	paint.FillShape(surface.Ops, fill, clip.Ellipse(image.Rectangle{Min: start, Max: start.Add(image.Pt(size, size))}).Op(surface.Ops))
}

func (surface canvas) icon(symbol *widget.Icon, center image.Point, size unit.Dp, ink color.NRGBA) {
	width := surface.Dp(size)
	defer op.Offset(center.Sub(image.Pt(width/2, width/2))).Push(surface.Ops).Pop()
	surface.Constraints = layout.Exact(image.Pt(width, width))
	symbol.Layout(surface.Context, ink)
}

// Text is centered vertically in its bounds, independently of the glyphs
// present in a particular label. The right edge is also the truncation limit.
func (surface canvas) label(bounds image.Rectangle, value string, size unit.Sp, weight font.Weight, ink color.NRGBA, align text.Alignment, lines int) image.Rectangle {
	if value == "" || bounds.Empty() {
		return image.Rectangle{}
	}

	surface.Constraints = layout.Constraints{Max: bounds.Size()}
	style := widget.Label{MaxLines: lines, Alignment: align, LineHeight: 16, LineHeightScale: 1}
	material := op.Record(surface.Ops)
	paint.ColorOp{Color: ink}.Add(surface.Ops)
	colorOp := material.Stop()
	recording := op.Record(surface.Ops)
	dims := style.Layout(surface.Context, surface.shaper, font.Font{Typeface: "Inter", Weight: weight}, size, value, colorOp)
	draw := recording.Stop()
	pos := bounds.Min.Add(image.Pt(0, (bounds.Dy()-dims.Size.Y)/2))

	switch align {
	case text.End:
		pos.X = bounds.Max.X - dims.Size.X
	case text.Middle:
		pos.X += (bounds.Dx() - dims.Size.X) / 2
	}

	defer op.Offset(pos).Push(surface.Ops).Pop()
	draw.Add(surface.Ops)

	return image.Rectangle{Min: pos, Max: pos.Add(dims.Size)}
}

func newShaper() (*text.Shaper, error) {
	files := [][]byte{regular, semibold, bold}
	faces := make([]font.FontFace, 0, len(files))

	for _, data := range files {
		face, err := opentype.Parse(data)
		if err != nil {
			return nil, err
		}

		faces = append(faces, font.FontFace{Font: face.Font(), Face: face})
	}

	return text.NewShaper(text.WithCollection(faces)), nil
}

func rgb(value uint32) color.NRGBA {
	return color.NRGBA{R: byte(value >> 16), G: byte(value >> 8), B: byte(value), A: 255}
}
