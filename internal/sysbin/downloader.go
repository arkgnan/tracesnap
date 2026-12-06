package sysbin

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type DownloadProgress struct {
	Tool    string `json:"tool"`    // "adb", "scrcpy", "ffmpeg"
	Stage   string `json:"stage"`   // "downloading", "extracting", "done", "error"
	Percent int    `json:"percent"` // 0..100
	Message string `json:"message"`
}

type archiveFormat string

const (
	formatZip   archiveFormat = "zip"
	formatTarGz archiveFormat = "tar.gz"
	formatTarXz archiveFormat = "tar.xz"
)

type downloadSpec struct {
	tool      string
	url       string
	format    archiveFormat
	targetSub string
}

var downloadMu sync.Mutex

// EnsureBinaries memeriksa ketersediaan adb, scrcpy, dan ffmpeg; jika belum ada di sistem,
// otomatis mengunduh paket resmi ke binRoot.
func EnsureBinaries(ctx context.Context, binRoot string, onProgress func(DownloadProgress)) (EnvironmentStatus, error) {
	downloadMu.Lock()
	defer downloadMu.Unlock()

	if binRoot == "" {
		binRoot = ManagedBinDir("")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	status := CheckEnvironmentIn(binRoot)
	var missing []string
	if !status.ADB.Available {
		missing = append(missing, "adb")
	}
	if !status.Scrcpy.Available {
		missing = append(missing, "scrcpy")
	}
	if !status.FFmpeg.Available {
		missing = append(missing, "ffmpeg")
	}
	if len(missing) == 0 {
		return status, nil
	}

	if err := os.MkdirAll(binRoot, 0o755); err != nil {
		return status, fmt.Errorf("failed to create bin directory: %w", err)
	}

	var errs []string
	for _, tool := range missing {
		if ctx.Err() != nil {
			break
		}
		// Cek ulang barangkali paket sebelumnya (misal scrcpy Windows) sudah menyertakan adb
		if ResolveIn(tool, binRoot).Available {
			emitProgress(onProgress, DownloadProgress{
				Tool:    tool,
				Stage:   "done",
				Percent: 100,
				Message: fmt.Sprintf("%s ready", tool),
			})
			continue
		}

		spec, err := resolveToolSpec(ctx, tool, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", tool, err))
			emitProgress(onProgress, DownloadProgress{
				Tool:    tool,
				Stage:   "error",
				Percent: 0,
				Message: err.Error(),
			})
			continue
		}

		if err := downloadAndInstallTool(ctx, binRoot, spec, onProgress); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", tool, err))
			emitProgress(onProgress, DownloadProgress{
				Tool:    tool,
				Stage:   "error",
				Percent: 0,
				Message: err.Error(),
			})
			continue
		}

		if !ResolveIn(tool, binRoot).Available {
			msg := fmt.Sprintf("extracted archive for %s did not contain executable", tool)
			errs = append(errs, msg)
			emitProgress(onProgress, DownloadProgress{
				Tool:    tool,
				Stage:   "error",
				Percent: 0,
				Message: msg,
			})
			continue
		}

		emitProgress(onProgress, DownloadProgress{
			Tool:    tool,
			Stage:   "done",
			Percent: 100,
			Message: fmt.Sprintf("%s installed", tool),
		})
	}

	finalStatus := CheckEnvironmentIn(binRoot)
	if len(errs) > 0 {
		return finalStatus, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return finalStatus, nil
}

func emitProgress(cb func(DownloadProgress), p DownloadProgress) {
	if cb != nil {
		cb(p)
	}
}

func resolveToolSpec(ctx context.Context, tool, goos, goarch string) (downloadSpec, error) {
	switch tool {
	case "adb":
		switch goos {
		case "linux":
			return downloadSpec{
				tool:   "adb",
				url:    "https://dl.google.com/android/repository/platform-tools-latest-linux.zip",
				format: formatZip,
			}, nil
		case "windows":
			return downloadSpec{
				tool:   "adb",
				url:    "https://dl.google.com/android/repository/platform-tools-latest-windows.zip",
				format: formatZip,
			}, nil
		case "darwin":
			return downloadSpec{
				tool:   "adb",
				url:    "https://dl.google.com/android/repository/platform-tools-latest-darwin.zip",
				format: formatZip,
			}, nil
		}

	case "scrcpy":
		url, format, err := resolveScrcpyRelease(ctx, goos, goarch)
		if err != nil {
			return downloadSpec{}, err
		}
		return downloadSpec{
			tool:      "scrcpy",
			url:       url,
			format:    format,
			targetSub: "scrcpy",
		}, nil

	case "ffmpeg":
		switch goos {
		case "windows":
			return downloadSpec{
				tool:      "ffmpeg",
				url:       "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-lgpl.zip",
				format:    formatZip,
				targetSub: "ffmpeg",
			}, nil
		case "linux":
			asset := "ffmpeg-master-latest-linux64-lgpl.tar.xz"
			if goarch == "arm64" {
				asset = "ffmpeg-master-latest-linuxarm64-lgpl.tar.xz"
			}
			return downloadSpec{
				tool:      "ffmpeg",
				url:       "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/" + asset,
				format:    formatTarXz,
				targetSub: "ffmpeg",
			}, nil
		case "darwin":
			return downloadSpec{
				tool:      "ffmpeg",
				url:       "https://evermeet.cx/ffmpeg/getrelease/zip",
				format:    formatZip,
				targetSub: "ffmpeg",
			}, nil
		}
	}

	return downloadSpec{}, fmt.Errorf("automatic download for %s is not supported on %s/%s", tool, goos, goarch)
}

func resolveScrcpyRelease(ctx context.Context, goos, goarch string) (string, archiveFormat, error) {
	var prefix string
	var ext string
	var format archiveFormat

	switch goos {
	case "linux":
		if goarch != "amd64" {
			return "", "", fmt.Errorf("scrcpy auto-download supports linux/amd64 (install scrcpy via package manager on %s)", goarch)
		}
		prefix = "scrcpy-linux-x86_64-"
		ext = ".tar.gz"
		format = formatTarGz
	case "windows":
		prefix = "scrcpy-win64-"
		ext = ".zip"
		format = formatZip
	case "darwin":
		if goarch == "arm64" {
			prefix = "scrcpy-macos-aarch64-"
		} else {
			prefix = "scrcpy-macos-x86_64-"
		}
		ext = ".tar.gz"
		format = formatTarGz
	default:
		return "", "", fmt.Errorf("unsupported OS %s for scrcpy", goos)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://api.github.com/repos/Genymobile/scrcpy/releases/latest", nil)
	if err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "TraceSnap-Desktop/0.1")
		if resp, doErr := http.DefaultClient.Do(req); doErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					Assets []struct {
						Name               string `json:"name"`
						BrowserDownloadURL string `json:"browser_download_url"`
					} `json:"assets"`
				}
				if json.NewDecoder(resp.Body).Decode(&rel) == nil {
					for _, a := range rel.Assets {
						if strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, ext) && a.BrowserDownloadURL != "" {
							return a.BrowserDownloadURL, format, nil
						}
					}
				}
			}
		}
	}

	// Fallback ke rilis stabil v3.1 jika GitHub API terkena rate-limit jaringan
	const fallbackVer = "v3.1"
	fallbackAsset := prefix + fallbackVer + ext
	return "https://github.com/Genymobile/scrcpy/releases/download/" + fallbackVer + "/" + fallbackAsset, format, nil
}

func downloadAndInstallTool(ctx context.Context, binRoot string, spec downloadSpec, onProgress func(DownloadProgress)) error {
	emitProgress(onProgress, DownloadProgress{
		Tool:    spec.tool,
		Stage:   "downloading",
		Percent: 0,
		Message: fmt.Sprintf("Downloading %s...", spec.tool),
	})

	tmpFile, err := os.CreateTemp(binRoot, fmt.Sprintf(".tmp-%s-*", spec.tool))
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "TraceSnap-Desktop/0.1")

	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, spec.url)
	}

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 64*1024)
	lastEmit := time.Time{}

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
				return wErr
			}
			downloaded += int64(n)
			if time.Since(lastEmit) >= 150*time.Millisecond {
				pct := 0
				if total > 0 {
					pct = int(downloaded * 100 / total)
					if pct > 99 {
						pct = 99
					}
				}
				emitProgress(onProgress, DownloadProgress{
					Tool:    spec.tool,
					Stage:   "downloading",
					Percent: pct,
					Message: fmt.Sprintf("Downloading %s (%d%%)...", spec.tool, pct),
				})
				lastEmit = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}

	if err := tmpFile.Close(); err != nil {
		return err
	}

	emitProgress(onProgress, DownloadProgress{
		Tool:    spec.tool,
		Stage:   "extracting",
		Percent: 99,
		Message: fmt.Sprintf("Extracting %s...", spec.tool),
	})

	destDir := binRoot
	if spec.targetSub != "" {
		destDir = filepath.Join(binRoot, spec.targetSub)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}

	switch spec.format {
	case formatZip:
		if err := extractZipSafe(tmpPath, destDir); err != nil {
			return err
		}
	case formatTarGz:
		if err := extractTarGzSafe(tmpPath, destDir); err != nil {
			return err
		}
	case formatTarXz:
		if err := extractTarXzSystem(ctx, tmpPath, destDir); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported archive format: %s", spec.format)
	}

	if runtime.GOOS == "darwin" {
		xattrCmd := exec.Command("xattr", "-dr", "com.apple.quarantine", destDir)
		HideConsoleWindow(xattrCmd)
		_ = xattrCmd.Run()
	}

	return nil
}

func safeJoin(destRoot, relName string) (string, error) {
	cleanRoot := filepath.Clean(destRoot)
	target := filepath.Join(cleanRoot, filepath.FromSlash(relName))
	if target != cleanRoot && !strings.HasPrefix(target, cleanRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe archive path: %s", relName)
	}
	return target, nil
}

func extractZipSafe(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	for _, f := range zr.File {
		outPath, err := safeJoin(destDir, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o755
		}
		if isLikelyExecutableName(f.Name) {
			mode |= 0o111
		}
		outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(outFile, rc)
		_ = outFile.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func extractTarGzSafe(tarGzPath, destDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		outPath, err := safeJoin(destDir, hdr.Name)
		if err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o755
			}
			if isLikelyExecutableName(hdr.Name) {
				mode |= 0o111
			}
			outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(outFile, tr)
			_ = outFile.Close()
			if copyErr != nil {
				return copyErr
			}
		}
	}
	return nil
}

func extractTarXzSystem(ctx context.Context, tarXzPath, destDir string) error {
	tarBin, err := exec.LookPath("tar")
	if err != nil {
		return fmt.Errorf("system 'tar' utility not found to extract .tar.xz archive")
	}
	cmd := exec.CommandContext(ctx, tarBin, "-xJf", tarXzPath, "-C", destDir)
	HideConsoleWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tar extract failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func isLikelyExecutableName(entry string) bool {
	base := strings.ToLower(filepath.Base(entry))
	return base == "adb" || base == "adb.exe" ||
		base == "scrcpy" || base == "scrcpy.exe" ||
		base == "ffmpeg" || base == "ffmpeg.exe" ||
		base == "ffprobe" || base == "ffprobe.exe" ||
		strings.Contains(entry, "/bin/")
}
