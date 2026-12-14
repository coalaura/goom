package desktop

import "golang.org/x/sys/windows"

//go:generate zig rc /:output-format coff /:target X64 /I ../../assets ../../assets/goom.rc ../../goom_windows_amd64.syso
//go:generate zig rc /:output-format coff /:target ARM64 /I ../../assets ../../assets/goom.rc ../../goom_windows_arm64.syso

var (
	user32     = windows.NewLazySystemDLL("user32.dll")
	loadImage  = user32.NewProc("LoadImageW")
	getMetrics = user32.NewProc("GetSystemMetrics")
)

func TrayIcon(instance, resource uintptr) (uintptr, error) {
	size, _, _ := getMetrics.Call(49) // SM_CXSMICON

	icon, _, err := loadImage.Call(instance, resource, 1, size, size, 0x8000) // IMAGE_ICON, LR_SHARED
	if icon == 0 {
		return 0, err
	}

	return icon, nil
}
