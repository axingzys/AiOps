package asset

import (
	"context"
	"fmt"
	"math"
)

const (
	DesktopModeHighQuality  = "high_quality"
	DesktopModeLowBandwidth = "low_bandwidth"
)

type DesktopConnectRequest struct {
	Width           int                         `json:"width" binding:"gte=0,lte=16384"`
	Height          int                         `json:"height" binding:"gte=0,lte=16384"`
	ConnectionMode  string                      `json:"connectionMode" binding:"omitempty,oneof=high_quality low_bandwidth"`
	FixedResolution bool                        `json:"fixedResolution"`
	Authorize       func(context.Context) error `json:"-"`
}

type desktopDisplayProfile struct {
	mode                          string
	performanceFlags              uint32
	frameRate, videoBitsPerSecond int
}

// MS-RDPBCGR TS_EXTENDED_INFO_PACKET performanceFlags. These are negotiated
// per connection and do not modify the Windows user's saved desktop settings.
const (
	desktopDisableWallpaper      uint32 = 0x0001
	desktopDisableFullWindowDrag uint32 = 0x0002
	desktopDisableMenuAnimations uint32 = 0x0004
	desktopDisableTheming        uint32 = 0x0008
	desktopDisableCursorShadow   uint32 = 0x0020
	desktopEnableFontSmoothing   uint32 = 0x0080
	desktopEnableComposition     uint32 = 0x0100
)

func desktopProfile(mode string) (desktopDisplayProfile, error) {
	switch mode {
	case "", DesktopModeHighQuality:
		return desktopDisplayProfile{mode: DesktopModeHighQuality, performanceFlags: desktopEnableFontSmoothing | desktopEnableComposition, frameRate: 8, videoBitsPerSecond: 2_000_000}, nil
	case DesktopModeLowBandwidth:
		return desktopDisplayProfile{mode: DesktopModeLowBandwidth, performanceFlags: desktopDisableWallpaper | desktopDisableFullWindowDrag | desktopDisableMenuAnimations | desktopDisableTheming | desktopDisableCursorShadow | desktopEnableFontSmoothing, frameRate: 4, videoBitsPerSecond: 800_000}, nil
	default:
		return desktopDisplayProfile{}, fmt.Errorf("无效的桌面连接模式")
	}
}

// Bound the negotiated desktop itself, not only its CSS presentation. Tiny or
// unusually wide viewports retain RDP's minimum usable desktop size and are
// letterboxed by the browser. Both modes use the same resolution limits.
// Keep this in sync with desktopDisplay.ts.
func desktopDimensions(width, height int) (int, int) {
	if width <= 0 {
		width = 1280
	}
	if height <= 0 {
		height = 720
	}
	w, h := float64(max(640, width)), float64(max(480, height))
	scale := math.Min(1, math.Min(2560/w, 1440/h))
	return max(640, int(math.Floor(w*scale/2))*2), max(480, int(math.Floor(h*scale/2))*2)
}
