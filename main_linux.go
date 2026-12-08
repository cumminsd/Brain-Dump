//go:build linux

package main

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	gdkShiftMask   uint32 = 1 << 0
	gdkControlMask uint32 = 1 << 2
	gdkAltMask     uint32 = 1 << 3
	gdkSuperMask   uint32 = 1 << 26

	gdkKeyTab        uint32 = 0xff09
	gdkKeyISOLeftTab uint32 = 0xfe20

	gtkPhaseCapture int32 = 1
)

func parseCtrlTabDirection(keyval, state uint32) (int, bool) {
	if (state&gdkControlMask) == 0 || (state&(gdkAltMask|gdkSuperMask)) != 0 {
		return 0, false
	}
	if keyval != gdkKeyTab && keyval != gdkKeyISOLeftTab {
		return 0, false
	}
	if keyval == gdkKeyISOLeftTab || (state&gdkShiftMask) != 0 {
		return -1, true
	}
	return 1, true
}

var (
	gtkCtrlTabOnce    sync.Once
	gtkCtrlTabReady   bool
	gtkCtrlTabSeq     atomic.Uintptr
	gtkCtrlTabWindows sync.Map // uintptr -> *application.WebviewWindow

	gtkEventControllerKeyNew            func() uintptr
	gtkEventControllerSetPropagationPh  func(uintptr, int32)
	gtkWidgetAddController              func(uintptr, uintptr)
	gSignalConnectData                  func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
	gtkCtrlTabCallbackPtr               uintptr
)

func initGTKCtrlTabSymbols() bool {
	gtkCtrlTabOnce.Do(func() {
		libGtk, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			libGtk, err = purego.Dlopen("libgtk-4.so", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return
			}
		}
		libGobj, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			libGobj, err = purego.Dlopen("libgobject-2.0.so", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return
			}
		}

		purego.RegisterLibFunc(&gtkEventControllerKeyNew, libGtk, "gtk_event_controller_key_new")
		purego.RegisterLibFunc(&gtkEventControllerSetPropagationPh, libGtk, "gtk_event_controller_set_propagation_phase")
		purego.RegisterLibFunc(&gtkWidgetAddController, libGtk, "gtk_widget_add_controller")
		purego.RegisterLibFunc(&gSignalConnectData, libGobj, "g_signal_connect_data")

		gtkCtrlTabCallbackPtr = purego.NewCallback(func(controller uintptr, keyval, keycode uint32, state uint32, data uintptr) uintptr {
			dir, ok := parseCtrlTabDirection(keyval, state)
			if !ok {
				return 0
			}
			val, found := gtkCtrlTabWindows.Load(data)
			if !found {
				return 0
			}
			win, ok := val.(*application.WebviewWindow)
			if !ok || win == nil {
				return 0
			}
			go win.ExecJS(fmt.Sprintf("window.__braindumpCycleTab?.(%d);", dir))
			return 1
		})
		gtkCtrlTabReady = true
	})
	return gtkCtrlTabReady
}

func installCtrlTabInterceptor(win *application.WebviewWindow) {
	if win == nil || !initGTKCtrlTabSymbols() {
		return
	}

	var attachOnce sync.Once
	tryAttach := func() {
		nativeWin := win.NativeWindow()
		if nativeWin == nil {
			return
		}
		attachOnce.Do(func() {
			token := gtkCtrlTabSeq.Add(1)
			gtkCtrlTabWindows.Store(token, win)

			ctrl := gtkEventControllerKeyNew()
			if ctrl == 0 {
				return
			}
			gtkEventControllerSetPropagationPh(ctrl, gtkPhaseCapture)
			gSignalConnectData(ctrl, "key-pressed", gtkCtrlTabCallbackPtr, token, 0, 0)
			gtkWidgetAddController(uintptr(nativeWin), ctrl)
		})
	}

	tryAttach()
	win.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
		tryAttach()
	})
	win.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		tryAttach()
	})
	win.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		gtkCtrlTabWindows.Range(func(k, v any) bool {
			if v == win {
				gtkCtrlTabWindows.Delete(k)
			}
			return true
		})
	})
}
