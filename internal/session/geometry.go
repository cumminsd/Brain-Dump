package session

// ClampDrawerWidth enforces the 240–400px bounds on the Left Tool Panel drawer.
func ClampDrawerWidth(width int) int {
	if width <= 0 {
		return DefaultDrawerWidth
	}
	if width < MinDrawerWidth {
		return MinDrawerWidth
	}
	if width > MaxDrawerWidth {
		return MaxDrawerWidth
	}
	return width
}

// ClampWindowGeometry ensures a saved window has valid dimensions and at least 64px of
// visible titlebar area on a connected display, safely clamping off-screen windows from
// unplugged external monitors onto the nearest/primary connected display.
func ClampWindowGeometry(win WindowGeometry, displays []DisplayBounds) WindowGeometry {
	out := win
	if out.Width <= 0 {
		out.Width = DefaultWindowWidth
	} else if out.Width < MinWindowWidth {
		out.Width = MinWindowWidth
	}
	if out.Height <= 0 {
		out.Height = DefaultWindowHeight
	} else if out.Height < MinWindowHeight {
		out.Height = MinWindowHeight
	}

	valid := make([]DisplayBounds, 0, len(displays))
	for _, d := range displays {
		if d.Width > 0 && d.Height > 0 {
			valid = append(valid, d)
		}
	}
	if len(valid) == 0 {
		return out
	}

	// Check preferred MonitorID first if still connected and visible.
	if out.MonitorID != "" {
		for _, d := range valid {
			if d.ID == out.MonitorID && isWindowSafelyVisibleOnDisplay(out, d) {
				return out
			}
		}
	}

	// Otherwise check whether the window is safely visible on any connected display.
	for _, d := range valid {
		if isWindowSafelyVisibleOnDisplay(out, d) {
			out.MonitorID = d.ID
			return out
		}
	}

	// Window is off-screen, has <64px visible titlebar area, or exceeds connected monitor size.
	target := selectTargetDisplay(out, valid)

	minW := minInt(MinWindowWidth, target.Width)
	minH := minInt(MinWindowHeight, target.Height)
	out.Width = clampInt(out.Width, minW, target.Width)
	out.Height = clampInt(out.Height, minH, target.Height)
	out.X = clampInt(out.X, target.X, target.X+target.Width-out.Width)
	out.Y = clampInt(out.Y, target.Y, target.Y+target.Height-out.Height)
	out.MonitorID = target.ID
	return out
}

func isWindowSafelyVisibleOnDisplay(win WindowGeometry, d DisplayBounds) bool {
	if win.Width > d.Width || win.Height > d.Height {
		return false
	}
	reqX := minInt(MinVisibleTitlebarPx, d.Width)
	reqY := minInt(MinVisibleTitlebarPx, d.Height)

	overlapX := minInt(win.X+win.Width, d.X+d.Width) - maxInt(win.X, d.X)
	if overlapX < reqX {
		return false
	}
	if win.Y < d.Y {
		return false
	}
	if (d.Y + d.Height - win.Y) < reqY {
		return false
	}
	return true
}

func selectTargetDisplay(win WindowGeometry, displays []DisplayBounds) DisplayBounds {
	best := displays[0]
	bestDist := rectDistanceSquared(win, best)

	for _, candidate := range displays[1:] {
		dist := rectDistanceSquared(win, candidate)
		if dist < bestDist || (dist == bestDist && candidate.IsPrimary && !best.IsPrimary) {
			best = candidate
			bestDist = dist
		}
	}
	return best
}

func rectDistanceSquared(win WindowGeometry, d DisplayBounds) int64 {
	dx := maxInt(0, maxInt(d.X-(win.X+win.Width), win.X-(d.X+d.Width)))
	dy := maxInt(0, maxInt(d.Y-(win.Y+win.Height), win.Y-(d.Y+d.Height)))
	return int64(dx)*int64(dx) + int64(dy)*int64(dy)
}

func clampInt(v, low, high int) int {
	if high < low {
		return low
	}
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
