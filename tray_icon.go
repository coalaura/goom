package main

import "unsafe"

const (
	iconMonitoring = iota
	iconPaused
	iconWarning
	iconCount
)

// RT_ICON contains a BITMAPINFOHEADER, bottom-up BGRA pixels and an AND mask.
type iconResource struct {
	header [10]uint32
	pixels [16][16]uint32
	mask   [16]uint32
}

var (
	createIcon  = user32.NewProc("CreateIconFromResourceEx")
	destroyIcon = user32.NewProc("DestroyIcon")
)

func (ui *tray) statusIcon() uintptr {
	switch ui.status &^ (statusDry | statusService) {
	case statusWatching:
		return ui.icons[iconMonitoring]
	case statusPressure, statusInvalid:
		return ui.icons[iconWarning]
	default:
		return ui.icons[iconPaused]
	}
}

func makeTrayIcon(kind int) (uintptr, error) {
	// A rounded tile with a G, pause bars or an exclamation mark at tray size.
	color := uint32(0xff47dfbd)
	glyph := [10]uint16{0x0ff0, 0x1ff8, 0x3800, 0x3000, 0x31fc, 0x31fc, 0x300c, 0x381c, 0x1ffc, 0x0ff8}

	switch kind {
	case iconPaused:
		color = 0xffcbd5e1

		for row := range glyph {
			glyph[row] = 0x0e70
		}
	case iconWarning:
		color = 0xffffb54a
		glyph = [10]uint16{0x03c0, 0x03c0, 0x03c0, 0x03c0, 0x03c0, 0x03c0, 0, 0, 0x03c0, 0x03c0}
	}

	var image iconResource

	image.header = [10]uint32{40, 16, 32, 1 | 32<<16, 0, 16 * 16 * 4}
	inset := [8]int{3, 1, 1}

	for row := range image.pixels {
		margin := inset[min(row, 15-row)]

		for column := margin; column < 16-margin; column++ {
			pixel := color

			if row >= 3 && row < 13 && glyph[row-3]&(0x8000>>column) != 0 {
				pixel = 0xff102334
			}

			image.pixels[15-row][column] = pixel
		}
	}

	icon, _, err := createIcon.Call(uintptr(unsafe.Pointer(&image)), unsafe.Sizeof(image), 1, 0x00030000, 16, 16, 0)
	if icon == 0 {
		return 0, err
	}

	return icon, nil
}
