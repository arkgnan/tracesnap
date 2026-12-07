package desktop

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tracesnap/internal/protocol"
)

type activeBrowser struct {
	cmd        *exec.Cmd
	profileDir string
	target     protocol.TargetInfo
}

type Launcher struct {
	mu      sync.Mutex
	running *activeBrowser
}

func NewLauncher() *Launcher {
	return &Launcher{}
}

func allocateFreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func normalizeLaunchURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "https://example.com", nil
	}
	if strings.HasPrefix(u, "-") {
		return "", fmt.Errorf("target URL tidak valid: %s", u)
	}
	if u == "about:blank" {
		return u, nil
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "http://" + u
	}
	return u, nil
}

func killAndReap(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	go func() {
		_ = cmd.Wait()
	}()
}

func (l *Launcher) Launch(browser BrowserInfo, startURL string) (protocol.TargetInfo, error) {
	l.Stop()

	normalizedURL, urlErr := normalizeLaunchURL(startURL)
	if urlErr != nil {
		return protocol.TargetInfo{}, urlErr
	}
	startURL = normalizedURL

	port, err := allocateFreePort()
	if err != nil {
		return protocol.TargetInfo{}, fmt.Errorf("gagal mengalokasikan port debug: %w", err)
	}

	profileDir, err := os.MkdirTemp("", "tracesnap-browser-*")
	if err != nil {
		return protocol.TargetInfo{}, fmt.Errorf("gagal membuat direktori profil sementara: %w", err)
	}

	var cmd *exec.Cmd
	var target protocol.TargetInfo

	switch browser.Engine {
	case "chromium":
		args := []string{
			fmt.Sprintf("--remote-debugging-port=%d", port),
			fmt.Sprintf("--user-data-dir=%s", profileDir),
			"--no-first-run",
			"--no-default-browser-check",
			"--disable-extensions",
			"--disable-sync",
			"--disable-background-networking",
			"--disable-backgrounding-occluded-windows",
			"--disable-renderer-backgrounding",
			"--disable-background-timer-throttling",
			"--disable-features=CalculateNativeWinOcclusion",
			startURL,
		}
		cmd = exec.Command(browser.Path, args...)
		if err := cmd.Start(); err != nil {
			_ = os.RemoveAll(profileDir)
			return protocol.TargetInfo{}, fmt.Errorf("gagal menjalankan %s: %w", browser.Name, err)
		}

		wsURL, tabID, title, err := waitForChromiumTarget(port, 6*time.Second)
		if err != nil {
			killAndReap(cmd)
			_ = os.RemoveAll(profileDir)
			return protocol.TargetInfo{}, err
		}

		target = protocol.TargetInfo{
			ID:           tabID,
			Title:        title,
			URL:          startURL,
			Browser:      browser.Name,
			Engine:       "chromium",
			IsBeta:       false,
			WebSocketURL: wsURL,
		}

	case "gecko":
		isZen := strings.Contains(strings.ToLower(browser.ID), "zen") ||
			strings.Contains(strings.ToLower(browser.Name), "zen")

		// Konfigurasi user.js untuk mengizinkan remote debugging tanpa prompt pada Firefox / Zen
		// sekaligus melewati dialog Terms of Use (Firefox 136+) & Welcome Wizard (Firefox/Zen)
		// agar tab pertama langsung terbuat saat -start-debugger-server dibuka.
		userJS := `user_pref("devtools.debugger.remote-enabled", true);
user_pref("devtools.chrome.enabled", true);
user_pref("devtools.debugger.prompt-connection", false);
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("trailhead.firstrun.didSeeAboutWelcome", true);
user_pref("browser.startup.homepage_override.mstone", "ignore");
user_pref("datareporting.policy.firstRunURL", "");
user_pref("datareporting.policy.dataSubmissionPolicyBypassNotification", true);
user_pref("termsofuse.bypassNotification", true);
user_pref("termsofuse.acceptedVersion", 999);
user_pref("termsofuse.acceptedDate", "1740000000000");
user_pref("zen.welcome-screen.seen", true);
user_pref("zen.glance.enabled", false);
user_pref("zen.tabs.open-external-links-in-glance", false);
`
		if isZen {
			quotedURL, _ := json.Marshal(startURL)
			userJS += fmt.Sprintf(
				"user_pref(\"browser.startup.page\", 1);\nuser_pref(\"browser.startup.homepage\", %s);\nuser_pref(\"zen.workspaces.continue-where-left-off\", false);\n",
				string(quotedURL),
			)
		}
		_ = os.WriteFile(filepath.Join(profileDir, "user.js"), []byte(userJS), 0644)

		args := []string{
			"-no-remote",
			"-profile", profileDir,
			"-start-debugger-server", fmt.Sprintf("%d", port),
		}
		// Pada Zen Browser, passing URL via argumen CLI memicu jendela terpisah "Little Zen";
		// homepage di user.js sudah membuka startURL di satu window utama saja.
		if !isZen {
			args = append(args, startURL)
		}
		cmd = exec.Command(browser.Path, args...)
		if err := cmd.Start(); err != nil {
			_ = os.RemoveAll(profileDir)
			return protocol.TargetInfo{}, fmt.Errorf("gagal menjalankan %s: %w", browser.Name, err)
		}

		tcpAddr := fmt.Sprintf("127.0.0.1:%d", port)
		if err := waitForTCPReady(tcpAddr, 6*time.Second); err != nil {
			killAndReap(cmd)
			_ = os.RemoveAll(profileDir)
			return protocol.TargetInfo{}, err
		}

		target = protocol.TargetInfo{
			ID:      fmt.Sprintf("gecko-%d", port),
			Title:   browser.Name + " Session",
			URL:     startURL,
			Browser: browser.Name,
			Engine:  "gecko",
			IsBeta:  true,
			TCPAddr: tcpAddr,
		}

	default:
		_ = os.RemoveAll(profileDir)
		return protocol.TargetInfo{}, fmt.Errorf("engine browser tidak didukung: %s", browser.Engine)
	}

	l.mu.Lock()
	l.running = &activeBrowser{
		cmd:        cmd,
		profileDir: profileDir,
		target:     target,
	}
	l.mu.Unlock()

	go func(c *exec.Cmd, dir string) {
		_ = c.Wait()
		_ = os.RemoveAll(dir)
	}(cmd, profileDir)

	return target, nil
}

func (l *Launcher) Stop() {
	l.mu.Lock()
	cur := l.running
	l.running = nil
	l.mu.Unlock()

	if cur != nil {
		if cur.cmd != nil && cur.cmd.Process != nil {
			_ = cur.cmd.Process.Kill()
		}
		if cur.profileDir != "" {
			_ = os.RemoveAll(cur.profileDir)
		}
	}
}

func waitForChromiumTarget(port int, timeout time.Duration) (wsURL, id, title string, err error) {
	deadline := time.Now().Add(timeout)
	httpClient := &http.Client{Timeout: 500 * time.Millisecond}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json", port)

	for time.Now().Before(deadline) {
		resp, reqErr := httpClient.Get(endpoint)
		if reqErr == nil {
			var targets []struct {
				ID                   string `json:"id"`
				Type                 string `json:"type"`
				Title                string `json:"title"`
				WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
			}
			if json.NewDecoder(resp.Body).Decode(&targets) == nil {
				_ = resp.Body.Close()
				for _, t := range targets {
					if t.Type == "page" && t.WebSocketDebuggerURL != "" {
						return t.WebSocketDebuggerURL, t.ID, t.Title, nil
					}
				}
			} else {
				_ = resp.Body.Close()
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	return "", "", "", fmt.Errorf("timeout menunggu port debugging Chromium (%d)", port)
}

func waitForTCPReady(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("timeout menunggu port debugging Firefox/Zen (%s)", addr)
}
