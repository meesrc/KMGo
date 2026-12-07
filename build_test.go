package main

import (
	"os"
	"strings"
	"testing"
)

// "wails3 task common:update:build-assets" rewrites the manifest from the
// Wails template, which asks for no elevation. The program needs it (see
// "Windows 注意事项" in README.md), so the level has to be put back.
func TestManifestRequiresAdministrator(t *testing.T) {
	b, err := os.ReadFile("build/windows/wails.exe.manifest")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `level="requireAdministrator"`) {
		t.Fatal(`build/windows/wails.exe.manifest must request level="requireAdministrator"`)
	}
}
