// Package chrometest starts a throwaway headless Chrome for tests (never the
// user's CDP Chrome) and loads small fixture pages in it.
package chrometest

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orshih6/captchasolver/internal/cdp"
)

// Start launches a headless Chrome of its own and returns a connection to its
// tab. The test is skipped with -short, when no Chrome is installed, or when
// Chrome does not come up in time (a busy machine is not a code failure).
func Start(t *testing.T, ctx context.Context) *cdp.Conn {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Chrome")
	}
	bin := os.Getenv("CHROME")
	if bin == "" {
		for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "chromium", "chromium-browser"} {
			if lp, err := exec.LookPath(p); err == nil {
				bin = lp
				break
			}
		}
	}
	if bin == "" {
		t.Skip("no Chrome (set CHROME)")
	}
	// Not t.TempDir: Chrome's helper processes may still write there for a
	// moment after it is killed, which fails TempDir's own cleanup.
	dir, err := os.MkdirTemp("", "captchasolver-chrome-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+dir,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu", "--window-size=1200,900", "about:blank")
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		t.Skipf("start Chrome: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		for i := 0; i < 20 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	})
	port := 0
	for end := time.Now().Add(30 * time.Second); port == 0 && time.Now().Before(end); {
		if b, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			if line, _, _ := strings.Cut(string(b), "\n"); line != "" {
				port, _ = strconv.Atoi(strings.TrimSpace(line))
			}
		}
		if port == 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if port == 0 {
		t.Skip("headless Chrome did not open its debugging port within 30 s")
	}
	var tab cdp.Target
	for end := time.Now().Add(10 * time.Second); tab.WS == "" && time.Now().Before(end); {
		if ts, err := cdp.Targets(ctx, port); err == nil && len(ts) > 0 {
			tab = ts[0]
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if tab.WS == "" {
		t.Skip("no tab in headless Chrome")
	}
	c, err := cdp.Dial(ctx, tab)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Load shows body (the inside of <body>) in the tab and waits until it is
// laid out. Scripts in it run before Load returns.
func Load(t *testing.T, ctx context.Context, c *cdp.Conn, head, body string) {
	t.Helper()
	html := "<!doctype html><html><head><style>body{margin:8px;font:14px sans-serif}</style>" + head + "</head><body data-t=ok>" + body + "</body></html>"
	if err := c.Call(ctx, "Page.navigate", map[string]string{"url": "data:text/html;charset=utf-8," + url.PathEscape(html)}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		var ready string
		if c.Eval(ctx, `document.readyState === 'complete' && document.body && document.body.dataset.t || ''`, &ready) == nil && ready == "ok" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("fixture page did not load")
}
