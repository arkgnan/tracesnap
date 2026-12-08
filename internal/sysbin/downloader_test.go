package sysbin

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestExtractZipSafeAndResolveIn(t *testing.T) {
	tmpRoot := t.TempDir()
	zipPath := filepath.Join(tmpRoot, "test-adb.zip")

	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(zf)

	binName := "adb"
	if runtime.GOOS == "windows" {
		binName = "adb.exe"
	}
	w, err := zw.Create("platform-tools/" + binName)
	if err != nil {
		t.Fatalf("zw create: %v", err)
	}
	_, _ = w.Write([]byte("#!/bin/sh\necho fake-adb\n"))
	if err := zw.Close(); err != nil {
		t.Fatalf("zw close: %v", err)
	}
	_ = zf.Close()

	binDir := filepath.Join(tmpRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := extractZipSafe(zipPath, binDir); err != nil {
		t.Fatalf("extractZipSafe: %v", err)
	}

	// Isolasi PATH agar tidak mengambil adb sistem saat menguji resolver direktori managed
	t.Setenv("PATH", "")
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")

	res := ResolveIn("adb", binDir)
	if !res.Available {
		t.Fatalf("expected adb to be resolved in %s", binDir)
	}
	expected := filepath.Join(binDir, "platform-tools", binName)
	if res.Path != expected {
		t.Fatalf("expected path %q, got %q", expected, res.Path)
	}
}

func TestSafeJoinRejectsZipSlip(t *testing.T) {
	root := t.TempDir()
	if _, err := safeJoin(root, "../../etc/passwd"); err == nil {
		t.Fatalf("expected zip-slip path traversal to be rejected")
	}
}

func TestResolveToolSpecUsesGPLFFmpeg(t *testing.T) {
	winSpec, err := resolveToolSpec(t.Context(), "ffmpeg", "windows", "amd64")
	if err != nil {
		t.Fatalf("windows ffmpeg spec: %v", err)
	}
	if winSpec.url != "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl.zip" {
		t.Fatalf("unexpected windows ffmpeg url: %s", winSpec.url)
	}

	linSpec, err := resolveToolSpec(t.Context(), "ffmpeg", "linux", "amd64")
	if err != nil {
		t.Fatalf("linux ffmpeg spec: %v", err)
	}
	if linSpec.url != "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-linux64-gpl.tar.xz" {
		t.Fatalf("unexpected linux ffmpeg url: %s", linSpec.url)
	}
}
