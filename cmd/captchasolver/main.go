// captchasolver solves the CAPTCHA on an open tab of a Chrome started with
// --remote-debugging-port, with Claude looking at it and using the mouse.
//
//	captchasolver --tab jobs.lever.co              # solve, print one status line
//	captchasolver --tab zohorecruit --detect       # only show what it finds
//
// Exit status: 0 solved (or typed), 1 failed, 2 no CAPTCHA, 3 error or unsafe (fake CAPTCHA).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/orshih6/captchasolver/internal/cdp"
	"github.com/orshih6/captchasolver/internal/page"
	"github.com/orshih6/captchasolver/internal/solver"
)

func main() {
	port := flag.Int("port", 9333, "Chrome remote debugging port")
	tabMatch := flag.String("tab", "", "the tab: part of its URL or title, or an id prefix (required)")
	model := flag.String("model", "opus", "Claude model")
	maxTurns := flag.Int("max-turns", 60, "most Claude turns")
	timeout := flag.Duration("timeout", 6*time.Minute, "give up after")
	shots := flag.String("shots", "", "folder to keep every picture Claude saw")
	region := flag.String("region", "", "x,y,w,h in viewport CSS pixels: use this area instead of detecting (unknown widgets)")
	detect := flag.Bool("detect", false, "only detect and save one picture (to --shots or the current folder); no Claude")
	success := flag.String("success", "", "after solving, wait for this regexp in the page text (e.g. 'application (was )?submitted|thank')")
	wait := flag.Duration("wait", 20*time.Second, "how long to wait for --success")
	quiet := flag.Bool("q", false, "no progress on stderr")
	flag.Parse()
	if *tabMatch == "" {
		fmt.Fprintln(os.Stderr, "usage: captchasolver --tab <url part> [--detect] [--success regexp]")
		os.Exit(3)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logf := func(format string, a ...any) {
		if !*quiet {
			fmt.Fprintf(os.Stderr, format+"\n", a...)
		}
	}
	fail := func(code int, outcome, msg string) {
		fmt.Printf("%s | %s\n", outcome, msg)
		os.Exit(code)
	}

	t, err := cdp.FindTab(ctx, *port, *tabMatch)
	if err != nil {
		fail(3, "ERROR", err.Error())
	}
	conn, err := cdp.Dial(ctx, t)
	if err != nil {
		fail(3, "ERROR", err.Error())
	}
	defer conn.Close()
	tab := &page.Tab{C: conn, Port: *port}
	if *region != "" {
		r, err := parseRegion(*region)
		if err != nil {
			fail(3, "ERROR", err.Error())
		}
		tab.Custom = &r
	}
	logf("tab: %s", t.URL)

	if *detect {
		tab.Wake(ctx)
		s, err := tab.Detect(ctx)
		if err != nil {
			fail(3, "ERROR", err.Error())
		}
		for _, r := range s.Regions {
			logf("region: %s at %.0f,%.0f %.0fx%.0f, %d form control(s) refused", r.Kind, r.X, r.Y, r.W, r.H, len(r.Avoid))
		}
		if s.Lure != "" {
			fail(3, "UNSAFE", "fake CAPTCHA, the page asks to run a command: "+s.Lure)
		}
		for _, tk := range s.Tokens {
			logf("token: %s len %d", tk.Name, tk.Len)
		}
		if s.Solved() {
			fail(0, "SOLVED", "already solved (token present or widget shows passed)")
		}
		f, ok := s.Focus()
		if !ok {
			fail(2, "NONE", "no visible CAPTCHA")
		}
		if s, err = tab.IntoView(ctx, s, f); err == nil {
			f, _ = s.Focus()
		}
		shot, err := tab.Capture(ctx, f)
		if err != nil {
			fail(3, "ERROR", err.Error())
		}
		dir := *shots
		if dir == "" {
			dir = "."
		}
		_ = os.MkdirAll(dir, 0o755)
		p := dir + "/detect-" + f.Kind + ".png"
		if err := os.WriteFile(p, shot.PNG, 0o644); err != nil {
			fail(3, "ERROR", err.Error())
		}
		fail(0, "FOUND", fmt.Sprintf("%s | %dx%d picture | %s", f.Kind, shot.W, shot.H, p))
	}

	if *shots != "" {
		_ = os.MkdirAll(*shots, 0o755)
	}
	start := time.Now()
	res := solver.Solve(ctx, tab, solver.Config{Model: *model, MaxTurns: *maxTurns, Timeout: *timeout, ShotDir: *shots, Log: logf})
	line := fmt.Sprintf("%s | %s | %d actions | %s | $%.2f | %s", res.Outcome, res.Kind, res.Actions, time.Since(start).Round(time.Second), res.CostUSD, oneLine(res.Note))

	if (res.Outcome == solver.Solved) && *success != "" {
		re, err := regexp.Compile("(?i)" + *success)
		if err != nil {
			fail(3, "ERROR", "bad --success: "+err.Error())
		}
		if text, ok := waitText(ctx, conn, re, *wait); ok {
			line += " | SUBMITTED: " + text
		} else {
			line += " | success text not seen within " + wait.String()
		}
	}
	fmt.Println(line)
	switch res.Outcome {
	case solver.Solved, solver.Typed:
		os.Exit(0)
	case solver.NoneTab:
		os.Exit(2)
	case solver.Error, solver.Unsafe:
		os.Exit(3)
	}
	os.Exit(1)
}

func waitText(ctx context.Context, c *cdp.Conn, re *regexp.Regexp, d time.Duration) (string, bool) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		var body string
		if c.Eval(ctx, "document.body ? document.body.innerText : ''", &body) == nil {
			if m := re.FindString(body); m != "" {
				return m, true
			}
		}
		time.Sleep(time.Second)
	}
	return "", false
}

func parseRegion(s string) (page.Region, error) {
	p := strings.Split(s, ",")
	if len(p) != 4 {
		return page.Region{}, fmt.Errorf("--region wants x,y,w,h")
	}
	var v [4]float64
	for i, x := range p {
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return page.Region{}, fmt.Errorf("--region: %w", err)
		}
		v[i] = f
	}
	return page.Region{Kind: "custom", Prio: 0, X: v[0], Y: v[1], W: v[2], H: v[3]}, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
