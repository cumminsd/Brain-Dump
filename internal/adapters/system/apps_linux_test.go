//go:build linux

package system

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverDesktopAppsInDirs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	binDir := t.TempDir()

	impressBin := filepath.Join(binDir, "simpress")
	if err := os.WriteFile(impressBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	okularBin := filepath.Join(binDir, "okular")
	if err := os.WriteFile(okularBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	_ = os.WriteFile(filepath.Join(dir, "impress.desktop"), []byte(`[Desktop Entry]
Name=LibreOffice Impress
Exec=`+impressBin+` %U
NoDisplay=false
`), 0o600)

	_ = os.WriteFile(filepath.Join(dir, "okular.desktop"), []byte(`[Desktop Entry]
Name=Okular
Exec=okular %U
`), 0o600)

	_ = os.WriteFile(filepath.Join(dir, "hidden.desktop"), []byte(`[Desktop Entry]
Name=Hidden Helper
Exec=`+impressBin+`
NoDisplay=true
`), 0o600)

	apps := discoverDesktopAppsInDirs([]string{dir}, func(name string) (string, error) {
		if name == "okular" {
			return okularBin, nil
		}
		return "", errors.New("not found")
	})

	if len(apps) != 2 {
		t.Fatalf("expected 2 discovered apps, got %+v", apps)
	}
	if apps[0].Name != "LibreOffice Impress" || apps[0].Path != impressBin {
		t.Fatalf("unexpected first app: %+v", apps[0])
	}
	if apps[1].Name != "Okular" || apps[1].Path != okularBin {
		t.Fatalf("unexpected second app: %+v", apps[1])
	}
}
