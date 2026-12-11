//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func installCtrlTabInterceptor(_ *application.WebviewWindow) {}

func printWebviewToPDF(_ context.Context, _ *application.WebviewWindow, _ string) error {
	return errors.New("direct PDF export is currently supported on Linux only")
}
