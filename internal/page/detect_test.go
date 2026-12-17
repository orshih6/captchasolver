package page

import (
	"context"
	"testing"
	"time"

	"github.com/orshih6/captchasolver/internal/cdp"
	"github.com/orshih6/captchasolver/internal/chrometest"
)

// These tests run detectJS itself on small fixture pages in a headless Chrome
// of their own (never the user's CDP Chrome).

func chrome(t *testing.T) (context.Context, *cdp.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	return ctx, chrometest.Start(t, ctx)
}

func detectPage(t *testing.T, ctx context.Context, c *cdp.Conn, head, body string) State {
	t.Helper()
	chrometest.Load(t, ctx, c, head, body)
	var s State
	if err := c.Eval(ctx, detectJS, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func boxOf(t *testing.T, ctx context.Context, c *cdp.Conn, sel string) Box {
	t.Helper()
	var b Box
	if err := c.Eval(ctx, `(() => { const e = document.querySelector(`+jsString(sel)+`); if (!e) return null; const r = e.getBoundingClientRect(); return {x: r.x, y: r.y, w: r.width, h: r.height}; })()`, &b); err != nil {
		t.Fatal(err)
	}
	if b.W == 0 {
		t.Fatalf("no %s on the page", sel)
	}
	return b
}

func jsString(s string) string {
	b := []byte{'\''}
	for _, r := range s {
		if r == '\'' || r == '\\' {
			b = append(b, '\\')
		}
		b = append(b, string(r)...)
	}
	return string(append(b, '\''))
}

func region(s State, kind string) *Region {
	for i := range s.Regions {
		if s.Regions[i].Kind == kind {
			return &s.Regions[i]
		}
	}
	return nil
}

// clickable says whether a click in the middle of b passes Shot.ToPage.
func clickable(r Region, b Box) bool {
	s := Shot{Region: r, Scale: 1, W: int(r.W) + 1, H: int(r.H) + 1}
	_, _, err := s.ToPage(b.X+b.W/2-r.X, b.Y+b.H/2-r.Y)
	return err == nil
}

const pic = `<canvas class=captcha-img width=150 height=50></canvas>`

func TestDetectTextImageInputs(t *testing.T) {
	ctx, c := chrome(t)
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"number answer (math CAPTCHA)", `<div class=captcha>` + pic + `<input type=number name=answer></div>`, true},
		{"tel answer", `<div class=captcha>` + pic + `<input type=tel name=code></div>`, true},
		{"text answer", `<div class=captcha>` + pic + `<input type=text name=code></div>`, true},
		{"untyped answer", `<div class=captcha>` + pic + `<input name=code></div>`, true},
		{"empty type attribute", `<div class=captcha>` + pic + `<input type="" name=code></div>`, true},
		{"unknown type attribute", `<div class=captcha>` + pic + `<input type=textbox name=code></div>`, true},
		{"textarea answer", `<div class=captcha>` + pic + `<textarea name=code></textarea></div>`, true},
		{"number field named captcha, outside the box", `<div>` + pic + `</div><p>Answer:</p><input type=number id=captchaAnswer>`, true},
		{"empty-type field named captcha, outside the box", `<div>` + pic + `</div><input type="" id=captchaCode>`, true},
		{"email field named captcha, outside the box", `<div>` + pic + `</div><input type=email id=captchaCode>`, true},
		// Zoho Recruit: a full-width answer field above a small picture in a wide captcha box.
		{"full-width answer field (Zoho)", `<div class=crc-captcha style="width:754px"><input type=text style="width:754px" placeholder="Type below image text"><div class=crc-captcha-container>` + pic + `</div></div>`, true},
		{"only a hidden field", `<div class=captcha>` + pic + `<input type=hidden name=captcha></div>`, false},
		{"only a checkbox", `<div class=captcha>` + pic + `<input type=checkbox name=agree></div>`, false},
		{"a logo", `<div class=captcha><canvas class=captcha-logo width=150 height=50></canvas><input type=text></div>`, false},
		// The applicant's own field next to the picture is not its answer field.
		{"a form field next to the picture, no captcha box", `<div class=row>` + pic + `<input name=fullname></div>`, false},
	} {
		s := detectPage(t, ctx, c, "", tc.body)
		got := region(s, "image-text")
		if (got != nil) != tc.want {
			t.Errorf("%s: image-text region %v, want %v (regions %+v)", tc.name, got != nil, tc.want, s.Regions)
			continue
		}
		if got == nil {
			continue
		}
		// The region holds the picture and the field Claude types into, and both are clickable.
		for _, sel := range []string{"canvas", "input:not([type=hidden]), textarea"} {
			b := boxOf(t, ctx, c, sel)
			if b.W > 600 {
				b.W = 200 // a full-width field: only its part next to the picture is in the region
			}
			if !clickable(*got, b) {
				t.Errorf("%s: %s %+v not clickable in region %+v", tc.name, sel, b, *got)
			}
		}
	}
}

// The text-image region is the CAPTCHA, not the form around it: every
// control in it other than the answer field and the CAPTCHA's own refresh is
// refused, and it never grows past a widget's size.
func TestDetectTextImageRegionBounds(t *testing.T) {
	ctx, c := chrome(t)
	body := `<form style="width:700px">
	  <div class=captcha-box style="display:inline-flex;flex-wrap:wrap;width:520px;gap:6px;align-items:center">` + pic + `
	    <button id=refresh>&#x21bb;</button>
	    <input type=image id=reload src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" alt="Get a new code" width=20 height=20>
	    <a id=audio href="#a" title="Listen to the code">audio</a>
	    <input type=text name=captcha_answer id=answer size=8>
	    <button id=delete type=button>Delete</button>
	    <a id=withdraw href="#w">Withdraw application</a>
	    <span role=button id=fake tabindex=0>Next</span>
	    <label><input type=checkbox id=consent> I agree</label>
	    <input type=submit id=validate value=Validate>
	  </div>
	  <input id=fullname name=fullname style="width:300px">
	</form>`
	s := detectPage(t, ctx, c, "", body)
	r := region(s, "image-text")
	if r == nil {
		t.Fatalf("no image-text region: %+v", s.Regions)
	}
	if r.W > 650+16 || r.H > 300+16 {
		t.Errorf("region %+v is bigger than a widget", *r)
	}
	for sel, want := range map[string]bool{
		"canvas": true, "#answer": true, "#refresh": true, "#reload": true,
		"#audio": false, "#delete": false, "#withdraw": false, "#fake": false, "#consent": false, "#validate": false, "#fullname": false,
	} {
		if got := clickable(*r, boxOf(t, ctx, c, sel)); got != want {
			t.Errorf("%s clickable %v, want %v (region %+v, avoid %+v)", sel, got, want, *r, r.Avoid)
		}
	}

	// A typeless button outside the CAPTCHA's box is the form's submit.
	s = detectPage(t, ctx, c, "", `<form><div class=captcha>`+pic+`<input name=code></div><button id=go style="position:relative;top:-30px;left:200px">Go</button></form>`)
	if r = region(s, "image-text"); r == nil {
		t.Fatalf("no image-text region: %+v", s.Regions)
	}
	if b := boxOf(t, ctx, c, "#go"); r.contains(b.X+b.W/2, b.Y+b.H/2) && clickable(*r, b) {
		t.Errorf("the form's own button is clickable: region %+v avoid %+v", *r, r.Avoid)
	}

	// A field named captcha 550 px away does not stretch the region over the form.
	s = detectPage(t, ctx, c, "", `<div style="display:flex;justify-content:space-between;width:720px"><div>`+pic+`</div><input id=captchaCode></div>`)
	if r = region(s, "image-text"); r != nil {
		t.Errorf("region %+v spans the page", *r)
	}

	// Several pictures named captcha share one answer field: only the nearest is the CAPTCHA.
	s = detectPage(t, ctx, c, "", `<div>`+pic+`</div><input id=captchaCode><div style="margin-top:20px"><canvas class=captcha-sample width=150 height=40></canvas></div>`)
	n := 0
	for _, g := range s.Regions {
		if g.Kind == "image-text" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d image-text regions for one answer field: %+v", n, s.Regions)
	}
}

func TestDetectPassedAndTokens(t *testing.T) {
	ctx, c := chrome(t)
	capWidget := `<script>customElements.define('cap-widget', class extends HTMLElement { connectedCallback() { this.attachShadow({mode: 'open'}).innerHTML = '<div data-state=' + this.getAttribute('state') + '>Cap</div>'; } });</script>`
	long := "03AFcWeA5abcdefghijklmnopqrstuvwxyz0123456789"
	for _, tc := range []struct {
		name, head, body string
		passed           []string
		solved           bool
	}{
		{"geetest v4 passed", "", `<div class="geetest_captcha geetest_lock_success">ok</div>`, []string{"geetest"}, true},
		{"geetest v4 not passed", "", `<div class="geetest_captcha">x</div>`, nil, false},
		{"shumei slide passed", "", `<div class=shumei_captcha><div class=slide_success>ok</div></div>`, []string{"shumei"}, true},
		{"shumei select passed", "", `<div class=shumei_captcha><div class=select_success>ok</div></div>`, []string{"shumei"}, true},
		{"yidun passed", "", `<div class="yidun yidun--success">ok</div>`, []string{"yidun"}, true},
		{"yidun not passed", "", `<div class="yidun yidun--error">x</div>`, nil, false},
		{"cap done", capWidget, `<cap-widget state=done></cap-widget>`, []string{"cap"}, true},
		{"cap still working", capWidget, `<cap-widget state=verifying></cap-widget>`, nil, false},
		{"recaptcha token", "", `<textarea name=g-recaptcha-response>` + long + `</textarea>`, nil, true},
		{"short token", "", `<textarea name=g-recaptcha-response>abc</textarea>`, nil, false},
		{"friendly placeholder", "", `<input name=frc-captcha-response value=".UNSTARTED.............................">`, nil, false},
		{"friendly solution", "", `<input name=frc-captcha-response value="` + long + `">`, nil, true},
	} {
		s := detectPage(t, ctx, c, tc.head, tc.body)
		if s.Solved() != tc.solved || len(s.Passed) != len(tc.passed) || (len(tc.passed) > 0 && s.Passed[0] != tc.passed[0]) {
			t.Errorf("%s: passed %v solved %v, want %v %v (tokens %+v)", tc.name, s.Passed, s.Solved(), tc.passed, tc.solved, s.Tokens)
		}
	}
}

// A ClickFix page that also sets a "passed" marker shows both, so the caller
// can (and must) check the lure first.
func TestDetectLureWithPassedMarker(t *testing.T) {
	ctx, c := chrome(t)
	s := detectPage(t, ctx, c, "", `<div class="geetest_captcha geetest_lock_success">Verified</div><p>To finish, press Windows + R, then Ctrl + V and Enter.</p>`)
	if s.Lure == "" || !s.Solved() {
		t.Fatalf("lure %q solved %v, want both", s.Lure, s.Solved())
	}
	s = detectPage(t, ctx, c, "", `<p>Open the Terminal and paste the command below.</p>`)
	if s.Lure == "" {
		t.Error("terminal lure not seen")
	}
	s = detectPage(t, ctx, c, "", `<p>Press Ctrl+C to copy your reference number.</p>`)
	if s.Lure != "" {
		t.Errorf("ordinary text taken for a lure: %q", s.Lure)
	}
}

func TestDetectWidgets(t *testing.T) {
	ctx, c := chrome(t)
	frame := func(src string) string {
		return `<iframe src="` + src + `" style="width:300px;height:80px;border:0"></iframe>`
	}
	// The JavaScript RegExps built from frameSigs agree with Go's.
	for src, want := range map[string]string{
		"https://newassets.hcaptcha.com.invalid/captcha/v1/a/static/hcaptcha.html#frame=challenge": "hcaptcha-challenge",
		"https://hcaptcha.com.invalid/captcha/hcaptcha.html#frame=checkbox":                        "hcaptcha-checkbox",
		"https://www.google.invalid/recaptcha/api2/bframe?k=x":                                     "recaptcha-challenge",
		"https://www.google.invalid/recaptcha/api2/anchor?k=x&size=normal":                         "recaptcha-checkbox",
		"https://www.google.invalid/recaptcha/api2/anchor?k=x&size=invisible":                      "",
		"https://challenges.cloudflare.com.invalid/turnstile/x":                                    "turnstile",
		"https://example.invalid/SomeCaptchaFrame":                                                 "widget",
		"https://example.invalid/chat.html":                                                        "",
	} {
		if f, _ := frameKind(src); f.Kind != want {
			t.Fatalf("Go: %s is %q, want %q", src, f.Kind, want)
		}
		s := detectPage(t, ctx, c, "", frame(src))
		got := ""
		if len(s.Regions) > 0 {
			got = s.Regions[0].Kind
		}
		if got != want || len(s.Regions) > 1 {
			t.Errorf("JS: %s gives %+v, want %q", src, s.Regions, want)
		}
	}

	// #captcha-container is AWS WAF's only with its script on the page.
	ctr := `<div id=captcha-container style="width:320px;height:200px">x</div>`
	if s := detectPage(t, ctx, c, "", ctr); region(s, "awswaf") != nil {
		t.Errorf("a plain #captcha-container taken for AWS WAF: %+v", s.Regions)
	}
	if s := detectPage(t, ctx, c, `<script>window.AwsWafCaptcha = {}</script>`, ctr); region(s, "awswaf") == nil {
		t.Errorf("AWS WAF not seen: %+v", s.Regions)
	}

	// A float slider's region covers the space above it where its picture pops up.
	s := detectPage(t, ctx, c, "", `<div style="height:300px"></div><div class="yidun yidun--float" style="width:320px;height:40px;position:relative">
	  <div class=yidun_panel style="position:absolute;bottom:44px;left:0;width:320px;height:160px"></div>slider</div>`)
	r := region(s, "yidun")
	slider := boxOf(t, ctx, c, ".yidun--float")
	if r == nil || r.Y > slider.Y-150 || r.Y+r.H < slider.Y+slider.H {
		t.Errorf("float slider region %+v does not cover its panel above %+v", r, slider)
	}
}

func TestDetectKeyFocus(t *testing.T) {
	ctx, c := chrome(t)
	chrometest.Load(t, ctx, c, "", `<div class=captcha>`+pic+`<input id=answer></div><input id=fullname style="margin-top:400px">
	  <div class=mtcaptcha style="width:300px;height:60px"><input id=inwidget></div>`)
	for sel, want := range map[string]string{"#answer": "answer", "#fullname": "other", "#inwidget": "captcha", "": "none"} {
		js := `document.activeElement && document.activeElement.blur()`
		if sel != "" {
			js = `document.querySelector(` + jsString(sel) + `).focus()`
		}
		if err := c.Eval(ctx, js, nil); err != nil {
			t.Fatal(err)
		}
		var s State
		if err := c.Eval(ctx, detectJS, &s); err != nil {
			t.Fatal(err)
		}
		if s.KeyFocus != want || s.KeysAllowed() != (want != "other") {
			t.Errorf("focus on %q: %q (keys allowed %v), want %q", sel, s.KeyFocus, s.KeysAllowed(), want)
		}
	}
}

// TestPanelJS: inside hCaptcha's full-page enclave frame (Lever, 2026-12-16)
// the challenge is one inner iframe; an idle enclave shows nothing.
func TestPanelJS(t *testing.T) {
	ctx, c := chrome(t)
	chrometest.Load(t, ctx, c, "", `<div style="position:fixed;inset:0"><div style="position:absolute;left:380px;top:122px;width:522px;height:572px"><iframe style="width:520px;height:570px;border:0"></iframe></div></div>`)
	var b *Box
	if err := c.Eval(ctx, panelJS, &b); err != nil || b == nil {
		t.Fatalf("panel %v err %v", b, err)
	}
	if b.W != 520 || b.H != 570 || b.X < 380 || b.X > 382 {
		t.Fatalf("panel %+v, want the 520x570 inner iframe at ~381,123", *b)
	}
	chrometest.Load(t, ctx, c, "", `<div style="position:fixed;inset:0"></div>`)
	b = nil
	if err := c.Eval(ctx, panelJS, &b); err != nil || b != nil {
		t.Fatalf("idle overlay: panel %+v err %v, want none", b, err)
	}
}
