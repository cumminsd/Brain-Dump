//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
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

	gtkEventControllerKeyNew           func() uintptr
	gtkEventControllerSetPropagationPh func(uintptr, int32)
	gtkWidgetAddController             func(uintptr, uintptr)
	gSignalConnectData                 func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
	gtkCtrlTabCallbackPtr              uintptr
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

var (
	webkitPrintOnce  sync.Once
	webkitPrintReady bool
	webkitPrintSeq   atomic.Uintptr
	webkitPrintJobs  sync.Map // uintptr -> chan error

	gtkWidgetGetFirstChild          func(uintptr) uintptr
	gtkWidgetGetNextSibling         func(uintptr) uintptr
	gTypeCheckInstanceIsA           func(uintptr, uintptr) bool
	gObjectUnref                    func(uintptr)
	gtkPrintSettingsNew             func() uintptr
	gtkPrintSettingsSet             func(uintptr, string, string)
	webkitWebViewGetType            func() uintptr
	webkitPrintOperationNew         func(uintptr) uintptr
	webkitPrintOperationSetSettings func(uintptr, uintptr)
	webkitPrintOperationPrint       func(uintptr)
	webkitPrintFinishedPtr          uintptr
	webkitPrintFailedPtr            uintptr
)

func initWebKitPrintSymbols() bool {
	webkitPrintOnce.Do(func() {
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
		libWebKit, err := purego.Dlopen("libwebkitgtk-6.0.so.4", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			libWebKit, err = purego.Dlopen("libwebkitgtk-6.0.so", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return
			}
		}
		if gSignalConnectData == nil {
			purego.RegisterLibFunc(&gSignalConnectData, libGobj, "g_signal_connect_data")
		}

		purego.RegisterLibFunc(&gtkWidgetGetFirstChild, libGtk, "gtk_widget_get_first_child")
		purego.RegisterLibFunc(&gtkWidgetGetNextSibling, libGtk, "gtk_widget_get_next_sibling")
		purego.RegisterLibFunc(&gtkPrintSettingsNew, libGtk, "gtk_print_settings_new")
		purego.RegisterLibFunc(&gtkPrintSettingsSet, libGtk, "gtk_print_settings_set")
		purego.RegisterLibFunc(&gTypeCheckInstanceIsA, libGobj, "g_type_check_instance_is_a")
		purego.RegisterLibFunc(&gObjectUnref, libGobj, "g_object_unref")
		purego.RegisterLibFunc(&webkitWebViewGetType, libWebKit, "webkit_web_view_get_type")
		purego.RegisterLibFunc(&webkitPrintOperationNew, libWebKit, "webkit_print_operation_new")
		purego.RegisterLibFunc(&webkitPrintOperationSetSettings, libWebKit, "webkit_print_operation_set_print_settings")
		purego.RegisterLibFunc(&webkitPrintOperationPrint, libWebKit, "webkit_print_operation_print")

		webkitPrintFinishedPtr = purego.NewCallback(func(op uintptr, data uintptr) uintptr {
			if val, ok := webkitPrintJobs.LoadAndDelete(data); ok {
				if ch, ok := val.(chan error); ok {
					select {
					case ch <- nil:
					default:
					}
				}
			}
			return 0
		})
		webkitPrintFailedPtr = purego.NewCallback(func(op uintptr, gerr uintptr, data uintptr) uintptr {
			if val, ok := webkitPrintJobs.LoadAndDelete(data); ok {
				if ch, ok := val.(chan error); ok {
					select {
					case ch <- errors.New("WebKit PDF print operation failed"):
					default:
					}
				}
			}
			return 0
		})
		webkitPrintReady = true
	})
	return webkitPrintReady
}

func findWebKitWebView(widget uintptr, webViewType uintptr) uintptr {
	if widget == 0 {
		return 0
	}
	if gTypeCheckInstanceIsA(widget, webViewType) {
		return widget
	}
	for child := gtkWidgetGetFirstChild(widget); child != 0; child = gtkWidgetGetNextSibling(child) {
		if found := findWebKitWebView(child, webViewType); found != 0 {
			return found
		}
	}
	return 0
}

func printWebviewToPDF(ctx context.Context, win *application.WebviewWindow, outputPath string) error {
	if win == nil {
		return errors.New("webview window is nil")
	}
	if !initWebKitPrintSymbols() {
		return errors.New("WebKitGTK PDF print symbols unavailable")
	}
	absPath, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("resolve output path: %w", err)
	}
	fileURI := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absPath)}).String()

	done := make(chan error, 1)
	token := webkitPrintSeq.Add(1)
	webkitPrintJobs.Store(token, done)

	var opPtr uintptr
	var settingsPtr uintptr
	var startErr error

	application.InvokeSync(func() {
		nativeWin := win.NativeWindow()
		if nativeWin == nil {
			startErr = errors.New("native GTK window unavailable")
			return
		}
		wvType := webkitWebViewGetType()
		webView := findWebKitWebView(uintptr(nativeWin), wvType)
		if webView == 0 {
			startErr = errors.New("WebKitWebView widget not found in window")
			return
		}
		settingsPtr = gtkPrintSettingsNew()
		if settingsPtr == 0 {
			startErr = errors.New("failed to allocate GtkPrintSettings")
			return
		}
		gtkPrintSettingsSet(settingsPtr, "printer", "Print to File")
		gtkPrintSettingsSet(settingsPtr, "output-file-format", "pdf")
		gtkPrintSettingsSet(settingsPtr, "output-uri", fileURI)

		opPtr = webkitPrintOperationNew(webView)
		if opPtr == 0 {
			gObjectUnref(settingsPtr)
			settingsPtr = 0
			startErr = errors.New("failed to create WebKitPrintOperation")
			return
		}
		webkitPrintOperationSetSettings(opPtr, settingsPtr)
		gSignalConnectData(opPtr, "finished", webkitPrintFinishedPtr, token, 0, 0)
		gSignalConnectData(opPtr, "failed", webkitPrintFailedPtr, token, 0, 0)
		webkitPrintOperationPrint(opPtr)
	})

	if startErr != nil {
		webkitPrintJobs.Delete(token)
		return startErr
	}

	defer func() {
		application.InvokeSync(func() {
			if opPtr != 0 {
				gObjectUnref(opPtr)
			}
			if settingsPtr != 0 {
				gObjectUnref(settingsPtr)
			}
		})
	}()

	select {
	case printErr := <-done:
		return printErr
	case <-ctx.Done():
		webkitPrintJobs.Delete(token)
		return ctx.Err()
	}
}
