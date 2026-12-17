package page

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func TestFocusLowestPrio(t *testing.T) {
	s := State{Regions: []Region{{Kind: "hcaptcha-checkbox", Prio: 20}, {Kind: "hcaptcha-challenge", Prio: 1}, {Kind: "widget", Prio: 30}}}
	if f, _ := s.Focus(); f.Kind != "hcaptcha-challenge" {
		t.Fatalf("focus = %s", f.Kind)
	}
	if _, ok := (State{}).Focus(); ok {
		t.Fatal("empty state has a focus")
	}
}

func TestSolved(t *testing.T) {
	if (State{Tokens: []Token{{Name: "frc-captcha-solution", Len: 30, Filled: false}}}).Solved() {
		t.Fatal("unfilled token counted")
	}
	if !(State{Tokens: []Token{{Name: "h-captcha-response", Len: 900, Filled: true}}}).Solved() {
		t.Fatal("filled token not counted")
	}
	if !(State{Passed: []string{"geetest"}}).Solved() {
		t.Fatal("widget shown as passed not counted")
	}
}

func TestToPage(t *testing.T) {
	// 300x100 CSS px at viewport (10, 20), photographed at 3 image px per CSS px.
	s := Shot{Region: Region{X: 10, Y: 20, W: 300, H: 100}, Scale: 3, W: 900, H: 300}
	x, y, err := s.ToPage(450, 150)
	if err != nil || x != 160 || y != 70 {
		t.Fatalf("got %v,%v %v", x, y, err)
	}
	for _, p := range [][2]float64{{-1, 5}, {5, -1}, {901, 5}, {5, 301}} {
		if _, _, err := s.ToPage(p[0], p[1]); err == nil {
			t.Fatalf("point %v outside the picture accepted", p)
		}
	}
}

func TestDragPathStraightAndLandsOnTarget(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2)).Float64
	// 1300 and 2000 ms are the drag tool's default range, 900 a short one Claude may ask for.
	for _, dur := range []time.Duration{900 * time.Millisecond, 1300 * time.Millisecond, 2000 * time.Millisecond} {
		for _, c := range [][4]float64{{100, 300, 290, 300}, {290, 300, 100, 300}, {50, 50, 60, 52}, {0, 0, 0, 0}} {
			checkDrag(t, c, dur, dragPath(c[0], c[1], c[2], c[3], dur, rnd))
		}
	}
}

func checkDrag(t *testing.T, c [4]float64, dur time.Duration, p []dragPoint) {
	t.Helper()
	{
		last := p[len(p)-1]
		if last.X != c[2] || last.Y != c[3] {
			t.Fatalf("%v: ends at %v,%v", c, last.X, last.Y)
		}
		var total time.Duration
		prevX := c[0]
		for i, q := range p {
			total += q.Wait
			// A horizontal slider drag never strays more than 2 px off its line.
			if c[1] == c[3] && math.Abs(q.Y-c[1]) > 2.001 {
				t.Fatalf("%v: point %d is %.1f px off the line", c, i, q.Y-c[1])
			}
			// Before the overshoot it only moves forward.
			if c[1] == c[3] && c[0] < c[2] && i < len(p)-6 && q.X < prevX-0.001 {
				t.Fatalf("%v: goes back at point %d", c, i)
			}
			prevX = q.X
		}
		// The whole drag, pause and moves back included, takes what was asked.
		if d := total - dur; d < -5*time.Millisecond || d > 5*time.Millisecond {
			t.Fatalf("%v: takes %v, asked %v", c, total, dur)
		}
	}
}

func TestFrameKind(t *testing.T) {
	for src, want := range map[string]string{
		"https://newassets.hcaptcha.com/captcha/v1/abc/static/hcaptcha.html#frame=challenge&id=1": "hcaptcha-challenge",
		"https://newassets.hcaptcha.com/captcha/v1/abc/static/hcaptcha.html#frame=checkbox&id=1":  "hcaptcha-checkbox",
		// Lever's hCaptcha (2026-12-16): the challenge is a full-page enclave frame.
		"https://newassets.hcaptcha.com/captcha/v1/114a/static/hcaptcha-enclave.html#frame=enclave&_channel=x&_origin=https%3A%2F%2Fjobs.lever.co": "hcaptcha-challenge",
		"https://www.google.com/recaptcha/enterprise/bframe?hl=en&k=x":                                                                             "recaptcha-challenge",
		"https://www.google.com/recaptcha/api2/anchor?ar=1&k=x&size=normal":                                                                        "recaptcha-checkbox",
		"https://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/av0/rch/x":                                                   "turnstile",
		"https://example.com/SomeCaptchaFrame":                                                                                                     "widget",
		"https://captcha-api.yandex.ru/checkbox.en.96a993fab93c1c1f.html?sitekey=x":                                                                "yandex-checkbox",
		"https://captcha-api.yandex.ru/advanced.en.1234.html?sitekey=x":                                                                            "yandex",
		"https://www.google.com/recaptcha/api2/anchor?ar=1&k=x&size=invisible":                                                                     "",
		"https://captcha-api.yandex.ru/backend.a1a0.html?sitekey=x":                                                                                "",
	} {
		if f, ok := frameKind(src); !ok || f.Kind != want {
			t.Errorf("%s: got %q, want %q", src, f.Kind, want)
		}
	}
	if f, ok := frameKind("https://cdn.respond.io/webchat/widget/chat.html"); ok {
		t.Errorf("chat widget taken for %s", f.Kind)
	}
	// The same table is what the page script uses.
	if !strings.Contains(detectJS, `"kind":"turnstile"`) || strings.Contains(detectJS, "__FRAMES__") {
		t.Fatal("frame signatures not in detectJS")
	}
}

func TestFramesInShadow(t *testing.T) {
	ifr := func(id int, src string) *domNode {
		return &domNode{NodeName: "IFRAME", BackendNodeID: id, Attributes: []string{"src", src}}
	}
	root := &domNode{NodeName: "#document", Children: []*domNode{
		{NodeName: "BODY", Children: []*domNode{
			ifr(1, "https://challenges.cloudflare.com/turnstile/x"), // the page script sees this one
			{NodeName: "DIV", ShadowRoots: []*domNode{{NodeName: "#document-fragment", Children: []*domNode{
				ifr(2, "https://challenges.cloudflare.com/turnstile/y"),
				ifr(3, "https://ads.example.com/frame"),
			}}}},
		}},
	}}
	got := framesInShadow(root, false, nil)
	if len(got) != 1 || got[0].backend != 2 || got[0].sig.Kind != "turnstile" {
		t.Fatalf("got %+v", got)
	}
}

func TestToPageRefusesFormSubmit(t *testing.T) {
	s := Shot{Region: Region{X: 0, Y: 0, W: 300, H: 100, Avoid: []Box{{X: 200, Y: 60, W: 80, H: 30}}}, Scale: 1, W: 300, H: 100}
	if _, _, err := s.ToPage(240, 75); err == nil {
		t.Fatal("click on the form's submit button accepted")
	}
	if _, _, err := s.ToPage(100, 75); err != nil {
		t.Fatalf("click on the input refused: %v", err)
	}
}
