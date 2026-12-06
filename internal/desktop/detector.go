// Auto-Detector Browser Desktop
// Scan Chromium based browser installation locations (Chrome, Edge, Brave, Opera, Chromium) and Firefox
package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type BrowserInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"engine"` // "chromium" atau "gecko"
	Path   string `json:"path"`
	IsBeta bool   `json:"isBeta"`
}

type browserCandidate struct {
	id         string
	name       string
	engine     string
	isBeta     bool
	linuxBins  []string
	macPaths   []string
	winRelPath []string
}

var candidates = []browserCandidate{
	{
		id: "chrome", name: "Google Chrome", engine: "chromium", isBeta: false,
		linuxBins:  []string{"google-chrome-stable", "google-chrome"},
		macPaths:   []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
		winRelPath: []string{`Google\Chrome\Application\chrome.exe`},
	},
	{
		id: "chromium", name: "Chromium", engine: "chromium", isBeta: false,
		linuxBins:  []string{"chromium", "chromium-browser"},
		macPaths:   []string{"/Applications/Chromium.app/Contents/MacOS/Chromium"},
		winRelPath: []string{`Chromium\Application\chrome.exe`},
	},
	{
		id: "edge", name: "Microsoft Edge", engine: "chromium", isBeta: false,
		linuxBins:  []string{"microsoft-edge-stable", "microsoft-edge"},
		macPaths:   []string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
		winRelPath: []string{`Microsoft\Edge\Application\msedge.exe`},
	},
	{
		id: "brave", name: "Brave Browser", engine: "chromium", isBeta: false,
		linuxBins:  []string{"brave-browser", "brave"},
		macPaths:   []string{"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"},
		winRelPath: []string{`BraveSoftware\Brave-Browser\Application\brave.exe`},
	},
	{
		id: "opera", name: "Opera", engine: "chromium", isBeta: false,
		linuxBins:  []string{"opera"},
		macPaths:   []string{"/Applications/Opera.app/Contents/MacOS/Opera"},
		winRelPath: []string{`Programs\Opera\opera.exe`},
	},
	{
		id: "vivaldi", name: "Vivaldi", engine: "chromium", isBeta: false,
		linuxBins:  []string{"vivaldi-stable", "vivaldi"},
		macPaths:   []string{"/Applications/Vivaldi.app/Contents/MacOS/Vivaldi"},
		winRelPath: []string{`Vivaldi\Application\vivaldi.exe`},
	},
	{
		id: "firefox", name: "Firefox", engine: "gecko", isBeta: true,
		linuxBins:  []string{"firefox", "firefox-developer-edition"},
		macPaths:   []string{"/Applications/Firefox.app/Contents/MacOS/firefox"},
		winRelPath: []string{`Mozilla Firefox\firefox.exe`},
	},
	{
		id: "zen", name: "Zen Browser", engine: "gecko", isBeta: true,
		linuxBins:  []string{"zen-browser", "zen"},
		macPaths:   []string{"/Applications/Zen.app/Contents/MacOS/zen", "/Applications/Zen Browser.app/Contents/MacOS/zen"},
		winRelPath: []string{`Zen Browser\zen.exe`},
	},
}

func DetectInstalledBrowsers() []BrowserInfo {
	var detected []BrowserInfo

	for _, c := range candidates {
		path := findBrowserPath(c)
		if path != "" {
			detected = append(detected, BrowserInfo{
				ID:     c.id,
				Name:   c.name,
				Engine: c.engine,
				Path:   path,
				IsBeta: c.isBeta,
			})
		}
	}

	return detected
}

func findBrowserPath(c browserCandidate) string {
	switch runtime.GOOS {
	case "linux":
		for _, bin := range c.linuxBins {
			if p, err := exec.LookPath(bin); err == nil {
				return p
			}
		}
	case "darwin":
		for _, p := range c.macPaths {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	case "windows":
		roots := []string{
			os.Getenv("ProgramFiles"),
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("LocalAppData"),
		}
		for _, root := range roots {
			if root == "" {
				continue
			}
			for _, rel := range c.winRelPath {
				p := filepath.Join(root, rel)
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}
