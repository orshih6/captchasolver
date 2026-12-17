// Package page finds the CAPTCHA on a tab, photographs it and moves the mouse
// and keyboard like a person would, through CDP Input events (they reach
// cross-origin CAPTCHA iframes too, as real input does).
package page

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/orshih6/captchasolver/internal/cdp"
)

// Region is a CAPTCHA area, in CSS pixels relative to the viewport. Prio
// orders regions: a popped-up challenge (low) before its checkbox (higher).
type Region struct {
	Kind string  `json:"kind"`
	Prio int     `json:"prio"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
	// Avoid are the form's own controls inside a text-image region (links,
	// buttons, other fields: text images sit among them): clicks there are
	// refused. Only the picture, its answer field and its own refresh control
	// stay clickable.
	Avoid []Box `json:"avoid,omitempty"`
	// Src is the iframe's address, for frame regions.
	Src string `json:"src,omitempty"`
}

// Box is a rectangle in viewport CSS pixels.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func (b Box) contains(x, y float64) bool {
	return x >= b.X && y >= b.Y && x <= b.X+b.W && y <= b.Y+b.H
}

func (r Region) contains(x, y float64) bool {
	return Box{r.X, r.Y, r.W, r.H}.contains(x, y)
}

// Token is a CAPTCHA response field in the page.
type Token struct {
	Name string `json:"name"`
	Len  int    `json:"len"`
	// Filled is set by the page script: long enough and not a widget's
	// placeholder (Friendly Captcha keeps ".UNSTARTED" etc. until done).
	Filled bool `json:"filled"`
}

// State is what the detector sees.
type State struct {
	URL     string   `json:"url"`
	Regions []Region `json:"regions"`
	Tokens  []Token  `json:"tokens"`
	VW      float64  `json:"vw"`
	VH      float64  `json:"vh"`
	// InputValue is the text typed into an image CAPTCHA's input, if any.
	InputValue *string `json:"inputValue"`
	// Passed lists widgets the page itself shows as passed, for the kinds
	// that hand their result to a script instead of a form field (GeeTest v4,
	// Shumei, Yidun, Cap's shadow DOM state).
	Passed []string `json:"passed"`
	// Lure is set when the page asks the visitor to paste or run a command
	// ("press Win+R", "open Terminal"): a ClickFix fake CAPTCHA, malware.
	Lure string `json:"lure"`
	// KeyFocus is where the keyboard focus is: "answer" (a text CAPTCHA's own
	// field), "captcha" (a CAPTCHA iframe or widget), "none" (the page
	// body), or "other": any other part of the page, which Claude may not type into.
	KeyFocus string `json:"focus"`
}

// KeysAllowed reports whether keys may be sent: never while the focus is on a
// part of the page that is not the CAPTCHA (another form field, a link).
func (s State) KeysAllowed() bool { return s.KeyFocus != "other" }

// HasToken reports whether the page holds the response field name (filled or not).
func (s State) HasToken(name string) bool {
	for _, t := range s.Tokens {
		if t.Name == name {
			return true
		}
	}
	return false
}

// TokenField is the response field a kind of widget always fills when it is
// passed, or "" for kinds that have none (or hand the result to a script).
func TokenField(kind string) string {
	switch {
	case strings.HasPrefix(kind, "hcaptcha"):
		return "h-captcha-response"
	case strings.HasPrefix(kind, "recaptcha"):
		return "g-recaptcha-response"
	case kind == "turnstile":
		return "cf-turnstile-response"
	}
	return ""
}

// GoneMeansSolved reports whether a challenge of kind that has left the page
// after an action counts as passed. Not for text images (the form's submit
// tells), and not where the page has the kind's token field and it is still
// empty: hCaptcha hides its frame between rounds and after a failed round
// (Lever, 2026-12-16).
func (s State) GoneMeansSolved(kind string) bool {
	if kind == "image-text" {
		return false
	}
	if f := TokenField(kind); f != "" && s.HasToken(f) {
		return false // Solved() would have seen it filled
	}
	return true
}

// Solved reports whether a response token has been filled in, or a widget
// shows itself as passed.
func (s State) Solved() bool {
	if len(s.Passed) > 0 {
		return true
	}
	for _, t := range s.Tokens {
		if t.Filled {
			return true
		}
	}
	return false
}

// Focus is the region to work in: the one with the lowest Prio.
func (s State) Focus() (Region, bool) {
	best, ok := Region{}, false
	for _, r := range s.Regions {
		if !ok || r.Prio < best.Prio {
			best, ok = r, true
		}
	}
	return best, ok
}

// frameSig recognises a CAPTCHA iframe by its src: Re matches and Not (if
// set) does not. The patterns are used both in Go and as JavaScript RegExps,
// so keep to their common syntax.
type frameSig struct {
	Kind string `json:"kind"`
	Prio int    `json:"prio"`
	Re   string `json:"re"`
	Not  string `json:"not,omitempty"`
	CI   bool   `json:"ci,omitempty"` // case-insensitive
}

// frameSigs come from the FuckCaptcha catalog (docs/captchas), first match
// wins. An empty Kind marks a CAPTCHA frame that is not something to solve
// (an invisible widget's badge, a vendor's hidden backend frame), so the
// catch-all "widget" does not take it.
var frameSigs = []frameSig{
	{Re: `/recaptcha/.*anchor.*size=invisible`},
	{Re: `hcaptcha\.com.*frame=checkbox-invisible`},
	{Re: `captcha-api\.yandex\.(ru|com)/backend\.`},
	// hCaptcha's newer build (Lever, 2026-12-16) draws its challenge in a full-page "enclave" frame.
	{Kind: "hcaptcha-challenge", Prio: 1, Re: `hcaptcha\.com.*frame=(challenge|enclave)`},
	{Kind: "hcaptcha-checkbox", Prio: 20, Re: `hcaptcha\.com.*frame=checkbox`},
	{Kind: "recaptcha-challenge", Prio: 1, Re: `/recaptcha/.*bframe`},
	{Kind: "recaptcha-checkbox", Prio: 20, Re: `/recaptcha/.*anchor`},
	{Kind: "turnstile", Prio: 20, Re: `challenges\.cloudflare\.com`},
	{Kind: "arkose", Prio: 5, Re: `arkoselabs\.com|funcaptcha\.com`},
	{Kind: "datadome", Prio: 5, Re: `captcha-delivery\.com|datadome`},
	{Kind: "geetest", Prio: 5, Re: `geetest`},
	{Kind: "tencent", Prio: 5, Re: `captcha\.qcloud\.com|captcha\.qq\.com`},
	{Kind: "yandex-checkbox", Prio: 20, Re: `(captcha-api\.yandex\.(ru|com)|smartcaptcha\.yandexcloud\.net)/checkbox`},
	{Kind: "yandex", Prio: 5, Re: `captcha-api\.yandex\.(ru|com)|smartcaptcha|captcha\.yandexcloud`},
	{Kind: "mtcaptcha", Prio: 20, Re: `mtcaptcha\.com`},
	{Kind: "prosopo", Prio: 10, Re: `prosopo`},
	{Kind: "captchafox", Prio: 10, Re: `captchafox`},
	{Kind: "vk", Prio: 5, Re: `id\.vk\.(com|ru).*not_robot`},
	{Kind: "lemin", Prio: 10, Re: `leminnow`},
	{Kind: "capy", Prio: 10, Re: `capy\.me`},
	{Kind: "widget", Prio: 30, Re: `captcha`, CI: true},
}

var frameRes = func() []struct{ re, not *regexp.Regexp } {
	out := make([]struct{ re, not *regexp.Regexp }, len(frameSigs))
	for i, f := range frameSigs {
		pre := ""
		if f.CI {
			pre = "(?i)"
		}
		out[i].re = regexp.MustCompile(pre + f.Re)
		if f.Not != "" {
			out[i].not = regexp.MustCompile(f.Not)
		}
	}
	return out
}()

// frameKind finds the signature of an iframe src.
func frameKind(src string) (frameSig, bool) {
	for i, r := range frameRes {
		if r.re.MatchString(src) && (r.not == nil || !r.not.MatchString(src)) {
			return frameSigs[i], true
		}
	}
	return frameSig{}, false
}

var detectJS = func() string {
	b, err := json.Marshal(frameSigs)
	if err != nil {
		panic(err)
	}
	return strings.Replace(detectSrc, "__FRAMES__", string(b), 1)
}()

// detectJS walks the document and its same-origin iframes. Signatures come
// from the FuckCaptcha catalog (github.com/vsmutok/FuckCaptcha, docs/captchas).
const detectSrc = `(() => {
  const out = [], tokens = []; let inputValue = null, lure = '';
  // [kind, prio, test on an iframe src], from frameSigs in Go
  const FRAMES = __FRAMES__.map(f => [f.kind, f.prio, src => new RegExp(f.re, f.ci ? 'i' : '').test(src) && !(f.not && new RegExp(f.not).test(src))]);
  // [kind, prio, selector] for widgets drawn in the page itself
  const BOXES = [
    // GeeTest's popup (v3 float/popup, v4 box) before its "click to verify" button.
    ['geetest', 2, '.geetest_fullpage_click_box, .geetest_popup_box, .geetest_panel_box, .geetest_box'],
    ['geetest', 4, '.geetest_holder, .geetest_btn, .geetest_radar_btn, .geetest_btn_click'],
    ['aliyun', 5, '[id^=aliyunCaptcha-window], .aliyun-captcha, [class*=aliyunCaptcha]'],
    ['yidun', 5, '.yidun_popup, .yidun, [class*=yidun_]'],
    ['tencent', 5, '[id^=tcaptcha_transform], [id^=tcaptcha_iframe], .tcaptcha-transform, .tencent-captcha__transform'],
    ['shumei', 5, '.shumei_captcha_wrapper'],
    ['vaptcha', 6, '.vaptcha-container, [class*=vaptcha]'],
    // #captcha-container is a common id (Yandex uses it too): AWS's only when its script is on the page.
    ['awswaf', 6, 'awswaf-captcha, #captcha-container', () => !!(window.AwsWafCaptcha || window.AwsWafIntegration || document.querySelector('script[src*="awswaf"], script[src*="captcha.awswaf"]'))],
    ['lemin', 10, '#lemin-cropped-captcha'],
    ['friendly', 20, '.frc-captcha'],
    ['altcha', 20, 'altcha-widget'],
    ['cap', 20, 'cap-widget'],
    ['mtcaptcha', 20, '.mtcaptcha'],
    ['yandex', 20, '.smart-captcha'],
    ['captchafox', 20, '.captchafox, [id^=cf-widget-]'],
    ['prosopo', 20, '.procaptcha'],
  ];
  // [field name, then a test of its value that means solved]
  const TOKENS = ['h-captcha-response', 'g-recaptcha-response', 'cf-turnstile-response', 'frc-captcha-response', 'frc-captcha-solution',
    'altcha', 'cap-token', 'mtcaptcha-verifiedtoken', 'smart-token', 'geetest_validate', 'NECaptchaValidate', 'CaptchaVerifyParam',
    'cap_token', 'capy_answer', 'procaptcha-response', 'cf-captcha-response'];
  // Where a text CAPTCHA's answer is typed: math CAPTCHAs ("3 + 4") use number or tel fields.
  // By the type property, not the attribute: type="" or an unknown type is a text box too.
  const typable = e => e.tagName === 'TEXTAREA' || (e.tagName === 'INPUT' && ['text', 'number', 'tel', 'search'].includes(e.type));
  const answers = new Set();
  // A text-image region is at most this big (CSS px), so it cannot spread over the form.
  const TEXT_MAX_W = 650, TEXT_MAX_H = 300;
  // What can be clicked or typed into on a form.
  const CONTROLS = 'a[href], button, input:not([type=hidden]), select, textarea, label, summary, [role=button], [role=link], [role=checkbox], [role=radio], [role=switch], [role=tab], [role=menuitem], [onclick], [contenteditable=true], [contenteditable=""]';
  const ctext = e => [label(e), e.getAttribute('aria-label'), e.getAttribute('value'), (e.innerText || '').slice(0, 80)].join(' ');
  const REFRESH = /refresh|reload|regenerate|renew|\u21bb|\u27f3|\u{1f504}/iu, NEWPIC = /(change|another|new|different).{0,30}(captcha|code|image|picture)/i;
  const SUBMITLIKE = /submit|send|apply|validate|verify|check|continue|next|sign|register|log ?in|save|delete|withdraw|remove|cancel|confirm|audio|sound|speak|listen|play/i;
  // The CAPTCHA's own controls stay clickable: a refresh / new-picture control anywhere in
  // the region, a label of the answer field, and a plain button inside the CAPTCHA's box
  // that does not read as a submit. Audio links are not its own here (Claude can't listen).
  const ownControl = (e, box, inp) => {
    if (e.tagName === 'LABEL') return !e.control || e.control === inp;
    const t = ctext(e);
    if (REFRESH.test(t) || NEWPIC.test(t)) return true;
    if (box === e || !box.contains(e) || SUBMITLIKE.test(t)) return false;
    if (e.tagName === 'BUTTON') return e.getAttribute('type') !== 'submit';
    return false;
  };
  const vis = (e, w) => { const r = e.getBoundingClientRect(); const s = w.getComputedStyle(e);
    return r.width > 15 && r.height > 15 && s.visibility !== 'hidden' && s.display !== 'none' && parseFloat(s.opacity || '1') > 0.05; };
  // Laid out and not hidden (an input may be smaller than vis allows).
  const shown = (e, w) => { const r = e.getBoundingClientRect(); const s = w.getComputedStyle(e);
    return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const label = e => [e.id, typeof e.className === 'string' ? e.className : '', e.getAttribute('name'), e.getAttribute('src'), e.getAttribute('alt'), e.getAttribute('title')].join(' ');
  const push = (kind, prio, r, ox, oy, pad) => out.push({kind, prio, x: r.x + ox - pad, y: r.y + oy - pad, w: r.width + 2 * pad, h: r.height + 2 * pad});
  // A "float" slider (Yidun, Shumei) shows its picture in an absolutely placed panel
  // above the slider only while the mouse is over it: cover that space too.
  const floatPanel = (e, r) => {
    const sel = e.classList.contains('yidun--float') ? '.yidun_panel' : e.classList.contains('product-float') && e.classList.contains('shumei_captcha') ? '.shumei_captcha_img_wrapper' : '';
    if (!sel) return r;
    const p = e.querySelector(sel); const pr = p && p.getBoundingClientRect();
    const h = pr && pr.height > 15 ? r.bottom - pr.y : r.height + 185;
    return {x: r.x, y: r.bottom - h, width: r.width, height: h};
  };
  const walk = (doc, w, ox, oy, depth) => {
    for (const f of doc.querySelectorAll('iframe')) {
      const src = f.src || '';
      const sig = FRAMES.find(([, , t]) => t(src));
      if (sig) { if (sig[0] && vis(f, w)) { push(sig[0], sig[1], f.getBoundingClientRect(), ox, oy, 0); out[out.length - 1].src = f.src; } continue; }
      if (depth < 3) { try { const d = f.contentDocument; if (d) { const r = f.getBoundingClientRect(); walk(d, f.contentWindow, ox + r.x + f.clientLeft, oy + r.y + f.clientTop, depth + 1); } } catch (e) {} }
    }
    for (const [kind, prio, sel, guard] of BOXES) {
      if (guard && !guard()) continue;
      // Outermost visible match only, so a popup is one region.
      for (const e of doc.querySelectorAll(sel)) {
        if (!vis(e, w)) continue;
        const r = e.getBoundingClientRect(); if (r.width > 1000 || r.height > 1000) continue;
        if (e.parentElement && e.parentElement.closest(sel) && vis(e.parentElement.closest(sel), w)) continue;
        push(kind, prio, floatPanel(e, r), ox, oy, 4);
      }
    }
    for (const n of TOKENS) for (const t of doc.getElementsByName(n)) {
      const v = t.value || ''; tokens.push({name: n, len: v.length, filled: v.length > 20 && !v.startsWith('.')});
    }
    // Text images. Each answer field goes with the nearest picture only.
    const cands = [];
    for (const img of doc.querySelectorAll('img, canvas')) {
      if (!/captcha|BDC_/i.test(label(img)) || !vis(img, w)) continue;
      // Not a logo or an icon (vendors' own pages are full of "captcha" logos).
      const ir = img.getBoundingClientRect();
      if (/logo|icon|\.svg(\?|$)/i.test(label(img)) || ir.width < 50 || ir.height < 18 || ir.height > 250) continue;
      // The answer field: inside the nearest small ancestor that names captcha...
      let box = img, inp = null;
      const dist = e => { const q = e.getBoundingClientRect(); return Math.hypot((ir.x + ir.right - q.x - q.right) / 2, (ir.y + ir.bottom - q.y - q.bottom) / 2); };
      for (let a = img.parentElement, i = 0; a && i < 6; a = a.parentElement, i++) {
        const r = a.getBoundingClientRect(); if (r.height > 600 || r.width > 1400) break;
        if (!/captcha/i.test(label(a))) continue;
        box = a;
        inp = [...a.querySelectorAll('input, textarea')].filter(e => typable(e) && shown(e, w)).sort((p, q) => dist(p) - dist(q))[0] || null;
        if (inp) break;
      }
      // ...or a field named captcha close to the picture.
      if (!inp) {
        const c = [...doc.querySelectorAll('input, textarea')].find(e => /captcha/i.test((e.getAttribute('name') || '') + ' ' + e.id) && (typable(e) || ['email', 'password'].includes(e.type)) && shown(e, w));
        if (c) { const cr = c.getBoundingClientRect(); if (Math.abs(cr.y - ir.y) < 250 && Math.abs(cr.x - ir.x) < 600) inp = c; }
      }
      // A text CAPTCHA always comes with somewhere to type it.
      if (!inp) continue;
      // The region holds the picture, its own box and the answer field, and no more than a widget's size.
      // A box as wide as the form is left out: the picture and the field are enough.
      const union = rs => ({x: Math.min(...rs.map(q => q.x)), y: Math.min(...rs.map(q => q.y)), right: Math.max(...rs.map(q => q.right)), bottom: Math.max(...rs.map(q => q.bottom))});
      const n = inp.getBoundingClientRect(), small = u => u.right - u.x <= TEXT_MAX_W && u.bottom - u.y <= TEXT_MAX_H;
      let u = union([ir, box.getBoundingClientRect(), n]);
      if (!small(u)) u = union([ir, n]);
      // A full-width answer field (Zoho Recruit: 754 px): keep only its part nearest the picture; a click there still
      // lands in the field, and the region stays a widget's size.
      if (!small(u)) {
        const cx = Math.max(n.x, Math.min(ir.x, n.right - 300)), part = {x: cx, y: n.y, right: Math.min(n.right, cx + 300), bottom: n.bottom};
        u = union([ir, part]);
      }
      if (!small(u)) continue;
      const d = dist(inp);
      const prev = cands.find(c => c.inp === inp);
      if (prev && prev.d <= d) continue;
      if (prev) cands.splice(cands.indexOf(prev), 1);
      cands.push({img, box, inp, d, r: {x: u.x, y: u.y, width: u.right - u.x, height: u.bottom - u.y}});
    }
    for (const {img, box, inp, r} of cands) {
      answers.add(inp);
      inputValue = inp.value;
      push('image-text', 15, r, ox, oy, 8);
      const reg = out[out.length - 1]; reg.avoid = [];
      // Every other control in the region is the form's, not the CAPTCHA's: refused.
      for (const e of doc.querySelectorAll(CONTROLS)) {
        if (e === inp || e === img || e.contains(img) || e.contains(inp) || ownControl(e, box, inp) || !shown(e, w)) continue;
        const er = e.getBoundingClientRect();
        if (er.right + ox < reg.x || er.x + ox > reg.x + reg.w || er.bottom + oy < reg.y || er.y + oy > reg.y + reg.h) continue;
        reg.avoid.push({x: er.x + ox - 2, y: er.y + oy - 2, w: er.width + 4, h: er.height + 4});
      }
    }
  };
  // Where the keyboard focus is: the answer field, a CAPTCHA, nothing, or another part of the page.
  const focusOf = (doc, depth) => {
    const e = doc.activeElement;
    if (!e || e === doc.body || e === doc.documentElement) return 'none';
    if (answers.has(e)) return 'answer';
    if (e.tagName === 'IFRAME') {
      if (FRAMES.find(([, , t]) => t(e.src || ''))) return 'captcha';
      try { const d = e.contentDocument; if (d && depth < 3) return focusOf(d, depth + 1); } catch (x) {}
      return 'other';
    }
    if (BOXES.some(([, , sel]) => e.closest(sel))) return 'captcha';
    return 'other';
  };
  walk(document, window, 0, 0, 0);
  const focus = focusOf(document, 0);
  // Widgets whose result goes to a script: their own "passed" state.
  const passed = [];
  if (document.querySelector('.geetest_captcha.geetest_lock_success')) passed.push('geetest');
  if (document.querySelector('.shumei_captcha .slide_success, .shumei_captcha .select_success, .shumei_captcha .insensitive_success')) passed.push('shumei');
  if (document.querySelector('.yidun.yidun--success')) passed.push('yidun');
  for (const c of document.querySelectorAll('cap-widget')) if (c.shadowRoot && c.shadowRoot.querySelector('[data-state=done]')) passed.push('cap');
  const text = (document.body && document.body.innerText || '').slice(0, 20000);
  const m = text.match(/(win(dows)?\s*(key)?\s*\+\s*r|⊞\s*\+\s*r|ctrl\s*\+\s*v[^\n]{0,80}enter|cmd\s*\+\s*space[^\n]{0,80}terminal|open (the )?(terminal|powershell|run dialog)|paste[^\n]{0,60}(terminal|powershell|run box|command))/i);
  if (m) lure = m[0];
  return {url: location.href, regions: out, tokens, passed, vw: innerWidth, vh: innerHeight, inputValue, lure, focus};
})()`

// Tab drives one tab.
type Tab struct {
	C *cdp.Conn
	// Port is the browser's debugging port, to look inside full-page
	// CAPTCHA frames (0: don't).
	Port int
	// Custom, when set, is the only region (from --region).
	Custom *Region
	mx, my float64 // last mouse position
	moved  bool
}

// Detect reads the CAPTCHA state.
func (t *Tab) Detect(ctx context.Context) (State, error) {
	var s State
	if err := t.C.Eval(ctx, detectJS, &s); err != nil {
		return s, err
	}
	// Some widgets (Cloudflare Turnstile) put their iframe in a closed shadow
	// root, which the page script cannot see; CDP can.
	if rs, err := t.shadowFrames(ctx); err == nil {
		s.Regions = append(s.Regions, rs...)
	}
	t.refineOverlays(ctx, &s)
	if t.Custom != nil {
		s.Regions = []Region{*t.Custom}
	}
	return s, nil
}

// panelJS runs inside a full-page CAPTCHA frame and returns the box of the
// challenge drawn in it (its largest visible inner iframe, else its largest
// visible block that is clearly smaller than the frame), or null when the
// frame shows nothing.
const panelJS = `(() => {
  const W = innerWidth, H = innerHeight, area = r => r.width * r.height;
  const shown = e => { const r = e.getBoundingClientRect(), s = getComputedStyle(e);
    return r.width > 150 && r.height > 150 && s.visibility !== 'hidden' && s.display !== 'none' && parseFloat(s.opacity || '1') > 0.05 && r.right > 0 && r.bottom > 0 && r.x < W && r.y < H; };
  const pick = (els, max) => els.filter(shown).map(e => e.getBoundingClientRect()).filter(r => area(r) < max * W * H).sort((a, b) => area(b) - area(a))[0];
  const r = pick([...document.querySelectorAll('iframe')], 0.9) || pick([...document.querySelectorAll('body *')], 0.8);
  return r ? {x: r.x, y: r.y, w: r.width, h: r.height} : null;
})()`

// refineOverlays narrows CAPTCHA frames that cover most of the page (hCaptcha's
// enclave frame on Lever, 2026-12-16) to the challenge panel inside them, so
// the picture shows it in detail and clicks stay on it. A full-page frame that
// shows nothing is an idle overlay and is dropped.
func (t *Tab) refineOverlays(ctx context.Context, s *State) {
	if t.Port == 0 {
		return
	}
	var targets []cdp.Target
	kept := s.Regions[:0]
	for _, r := range s.Regions {
		if r.Src == "" || s.VW == 0 || r.W*r.H < 0.5*s.VW*s.VH {
			kept = append(kept, r)
			continue
		}
		if targets == nil {
			ts, err := cdp.AllTargets(ctx, t.Port)
			if err != nil {
				kept = append(kept, r)
				continue
			}
			targets = ts
		}
		var ft *cdp.Target
		for i := range targets {
			if targets[i].Type == "iframe" && targets[i].URL == r.Src {
				ft = &targets[i]
				break
			}
		}
		if ft == nil {
			kept = append(kept, r) // same-process frame or not listed: keep as is
			continue
		}
		box, ok := framePanel(ctx, *ft)
		switch {
		case !ok:
			kept = append(kept, r)
		case box == nil:
			// idle full-page overlay: nothing to solve in it
		default:
			r.X, r.Y, r.W, r.H = r.X+box.X-4, r.Y+box.Y-4, box.W+8, box.H+8
			kept = append(kept, r)
		}
	}
	s.Regions = kept
}

// framePanel evaluates panelJS in frame target ft. ok is false when the
// frame could not be read.
func framePanel(ctx context.Context, ft cdp.Target) (box *Box, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := cdp.Dial(ctx, ft)
	if err != nil {
		return nil, false
	}
	defer c.Close()
	var b *Box
	if err := c.Eval(ctx, panelJS, &b); err != nil {
		return nil, false
	}
	return b, true
}

// domNode is the part of DOM.getDocument's tree that shadowFrames reads.
type domNode struct {
	NodeName        string     `json:"nodeName"`
	BackendNodeID   int        `json:"backendNodeId"`
	Attributes      []string   `json:"attributes"`
	Children        []*domNode `json:"children"`
	ShadowRoots     []*domNode `json:"shadowRoots"`
	ContentDocument *domNode   `json:"contentDocument"`
}

func (n *domNode) attr(name string) string {
	for i := 0; i+1 < len(n.Attributes); i += 2 {
		if n.Attributes[i] == name {
			return n.Attributes[i+1]
		}
	}
	return ""
}

type shadowFrame struct {
	sig     frameSig
	backend int
}

// framesInShadow lists the CAPTCHA iframes that sit inside a shadow root
// (the page script finds all the others).
func framesInShadow(n *domNode, inShadow bool, out []shadowFrame) []shadowFrame {
	if n == nil {
		return out
	}
	if inShadow && n.NodeName == "IFRAME" {
		if sig, ok := frameKind(n.attr("src")); ok && sig.Kind != "" {
			out = append(out, shadowFrame{sig, n.BackendNodeID})
		}
	}
	for _, c := range n.Children {
		out = framesInShadow(c, inShadow, out)
	}
	for _, c := range n.ShadowRoots {
		out = framesInShadow(c, true, out)
	}
	return framesInShadow(n.ContentDocument, inShadow, out)
}

const visibleFn = `function() { const r = this.getBoundingClientRect(), s = getComputedStyle(this);
  return r.width > 15 && r.height > 15 && s.visibility !== 'hidden' && s.display !== 'none' && parseFloat(s.opacity || '1') > 0.05; }`

func (t *Tab) shadowFrames(ctx context.Context) ([]Region, error) {
	var doc struct {
		Root *domNode `json:"root"`
	}
	if err := t.C.Call(ctx, "DOM.getDocument", map[string]any{"depth": -1, "pierce": true}, &doc); err != nil {
		return nil, err
	}
	var out []Region
	for _, f := range framesInShadow(doc.Root, false, nil) {
		var obj struct {
			Object struct {
				ID string `json:"objectId"`
			} `json:"object"`
		}
		if t.C.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": f.backend}, &obj) != nil {
			continue
		}
		var vis struct {
			Result struct {
				Value bool `json:"value"`
			} `json:"result"`
		}
		err := t.C.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": obj.Object.ID, "functionDeclaration": visibleFn, "returnByValue": true}, &vis)
		_ = t.C.Call(ctx, "Runtime.releaseObject", map[string]any{"objectId": obj.Object.ID}, nil)
		if err != nil || !vis.Result.Value {
			continue
		}
		var box struct {
			Model struct {
				Border []float64 `json:"border"`
			} `json:"model"`
		}
		if t.C.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": f.backend}, &box) != nil || len(box.Model.Border) != 8 {
			continue
		}
		q := box.Model.Border // viewport CSS px: x1,y1 (top left) .. x3,y3 (bottom right)
		out = append(out, Region{Kind: f.sig.Kind, Prio: f.sig.Prio, X: q[0], Y: q[1], W: q[4] - q[0], H: q[5] - q[1]})
	}
	return out, nil
}

// Watch watches the page for d and returns early, with that state, as soon as
// it shows a fake-CAPTCHA lure or the CAPTCHA solved (a token, or a widget's
// passed state). Some demo pages show a pass for only a moment before
// resetting, so it is checked often, not once at the end. The caller must look
// at Lure before Solved: a lure page may set a "passed" marker too.
func (t *Tab) Watch(ctx context.Context, d time.Duration) (State, bool) {
	end := time.Now().Add(d)
	for {
		var s State
		if t.C.Eval(ctx, detectJS, &s) == nil && (s.Lure != "" || s.Solved()) {
			return s, true
		}
		left := time.Until(end)
		if left <= 0 || ctx.Err() != nil {
			return s, false
		}
		time.Sleep(min(left, 150*time.Millisecond))
	}
}

// Wake makes a background tab render (screenshots of a hidden, unfocused tab
// can come back stale) without raising the window.
func (t *Tab) Wake(ctx context.Context) {
	_ = t.C.Call(ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	_ = t.C.Call(ctx, "Page.setWebLifecycleState", map[string]any{"state": "active"}, nil)
}

// IntoView scrolls the window so r is fully visible, and returns the new
// state.
func (t *Tab) IntoView(ctx context.Context, s State, r Region) (State, error) {
	if r.Y >= 0 && r.Y+r.H <= s.VH && r.X >= 0 && r.X+r.W <= s.VW {
		return s, nil
	}
	dy := r.Y + r.H/2 - s.VH/2
	if err := t.C.Eval(ctx, fmt.Sprintf("window.scrollBy(0, %f)", dy), nil); err != nil {
		return s, err
	}
	time.Sleep(400 * time.Millisecond)
	return t.Detect(ctx)
}

// Shot is a picture of a region.
type Shot struct {
	PNG    []byte
	Region Region
	Scale  float64 // image pixels per CSS pixel
	W, H   int
}

// Capture photographs r, enlarged so small widgets are legible.
func (t *Tab) Capture(ctx context.Context, r Region) (Shot, error) {
	return t.CaptureSize(ctx, r, 900)
}

// CaptureSize photographs r with its long side about long image pixels.
func (t *Tab) CaptureSize(ctx context.Context, r Region, long float64) (Shot, error) {
	// Aim for about 900 px on the long side; Chrome then multiplies by devicePixelRatio.
	var dpr float64 = 1
	_ = t.C.Eval(ctx, "window.devicePixelRatio", &dpr)
	scale := long / math.Max(r.W, r.H) / math.Max(dpr, 1)
	scale = math.Max(1/math.Max(dpr, 1), math.Min(scale, 8))
	var sx, sy float64
	if err := t.C.Eval(ctx, "[window.scrollX, window.scrollY]", &[]*float64{&sx, &sy}); err != nil {
		return Shot{}, err
	}
	var res struct {
		Data string `json:"data"`
	}
	err := t.C.Call(ctx, "Page.captureScreenshot", map[string]any{
		"format": "png", "fromSurface": true,
		"clip": map[string]any{"x": r.X + sx, "y": r.Y + sy, "width": r.W, "height": r.H, "scale": scale},
	}, &res)
	if err != nil {
		return Shot{}, err
	}
	b, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return Shot{}, err
	}
	// The PNG is also multiplied by devicePixelRatio (2 on a retina Mac):
	// take the real size, so coordinates match what Claude sees.
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return Shot{}, err
	}
	return Shot{PNG: b, Region: r, Scale: float64(cfg.Width) / r.W, W: cfg.Width, H: cfg.Height}, nil
}

// ToPage turns image pixel coordinates of shot into viewport CSS pixels and
// refuses points outside the CAPTCHA region.
func (s Shot) ToPage(ix, iy float64) (float64, float64, error) {
	if ix < 0 || iy < 0 || ix > float64(s.W) || iy > float64(s.H) {
		return 0, 0, fmt.Errorf("point (%.0f,%.0f) is outside the %dx%d picture", ix, iy, s.W, s.H)
	}
	x, y := s.Region.X+ix/s.Scale, s.Region.Y+iy/s.Scale
	if !s.Region.contains(x, y) {
		return 0, 0, errors.New("point is outside the CAPTCHA")
	}
	for _, b := range s.Region.Avoid {
		if b.contains(x, y) {
			return 0, 0, errors.New("that is one of the form's own controls, not part of the CAPTCHA: leave it to the form")
		}
	}
	return x, y, nil
}

func (t *Tab) mouse(ctx context.Context, typ string, x, y float64, button string, buttons int) error {
	p := map[string]any{"type": typ, "x": x, "y": y, "pointerType": "mouse"}
	if button != "" {
		p["button"] = button
		p["buttons"] = buttons
		p["clickCount"] = 1
	} else if buttons != 0 {
		p["button"] = "left"
		p["buttons"] = buttons
	}
	return t.C.Call(ctx, "Input.dispatchMouseEvent", p, nil)
}

// moveTo glides the mouse along a curved, slightly uneven path.
func (t *Tab) moveTo(ctx context.Context, x, y float64, buttons int, steps int) error {
	if !t.moved {
		// Enter from a random point near the target, as from elsewhere on the page.
		t.mx, t.my = x+rand.Float64()*300-150, y+120+rand.Float64()*120
		t.moved = true
	}
	x0, y0 := t.mx, t.my
	dist := math.Hypot(x-x0, y-y0)
	if steps == 0 {
		steps = 12 + int(dist/25)
		if steps > 45 {
			steps = 45
		}
	}
	// One control point off the straight line gives a gentle arc.
	cx := (x0+x)/2 + (rand.Float64()-0.5)*dist*0.3
	cy := (y0+y)/2 + (rand.Float64()-0.5)*dist*0.3
	for i := 1; i <= steps; i++ {
		u := float64(i) / float64(steps)
		u = u * u * (3 - 2*u) // ease in and out
		px := (1-u)*(1-u)*x0 + 2*(1-u)*u*cx + u*u*x
		py := (1-u)*(1-u)*y0 + 2*(1-u)*u*cy + u*u*y
		if i < steps {
			px += rand.Float64() - 0.5
			py += rand.Float64() - 0.5
		}
		if err := t.mouse(ctx, "mouseMoved", px, py, "", buttons); err != nil {
			return err
		}
		time.Sleep(time.Duration(6+rand.IntN(14)) * time.Millisecond)
	}
	t.mx, t.my = x, y
	return nil
}

// Hover moves the mouse to (x, y) without pressing.
func (t *Tab) Hover(ctx context.Context, x, y float64) error {
	return t.moveTo(ctx, x, y, 0, 0)
}

// Click moves to (x, y) and clicks.
func (t *Tab) Click(ctx context.Context, x, y float64) error {
	if err := t.moveTo(ctx, x, y, 0, 0); err != nil {
		return err
	}
	time.Sleep(time.Duration(40+rand.IntN(90)) * time.Millisecond)
	if err := t.mouse(ctx, "mousePressed", x, y, "left", 1); err != nil {
		return err
	}
	time.Sleep(time.Duration(60+rand.IntN(70)) * time.Millisecond)
	return t.mouse(ctx, "mouseReleased", x, y, "left", 0)
}

// Drag presses at (x1, y1), moves to (x2, y2) over about dur and releases.
func (t *Tab) Drag(ctx context.Context, x1, y1, x2, y2 float64, dur time.Duration) error {
	if err := t.moveTo(ctx, x1, y1, 0, 0); err != nil {
		return err
	}
	time.Sleep(time.Duration(80+rand.IntN(120)) * time.Millisecond)
	if err := t.mouse(ctx, "mousePressed", x1, y1, "left", 1); err != nil {
		return err
	}
	time.Sleep(time.Duration(90+rand.IntN(120)) * time.Millisecond)
	for _, p := range dragPath(x1, y1, x2, y2, dur, rand.Float64) {
		if err := t.mouse(ctx, "mouseMoved", p.X, p.Y, "", 1); err != nil {
			return err
		}
		time.Sleep(p.Wait)
	}
	t.mx, t.my = x2, y2
	time.Sleep(time.Duration(80+rand.IntN(120)) * time.Millisecond)
	return t.mouse(ctx, "mouseReleased", x2, y2, "left", 0)
}

type dragPoint struct {
	X, Y float64
	Wait time.Duration // pause after this point
}

// dragPath is how a hand drags a slider: nearly straight (the cursor wanders
// at most a couple of pixels off the line, never in an arc), starting
// gently, fastest early on and slowing down, a small overshoot, a pause, then a few small moves back
// onto the target. Slider CAPTCHAs (GeeTest, Tencent, Aliyun) score the
// track, so an arc or a constant speed fails even when the piece fits.
func dragPath(x1, y1, x2, y2 float64, dur time.Duration, rnd func() float64) []dragPoint {
	steps := int(dur / (16 * time.Millisecond))
	if steps < 20 {
		steps = 20
	}
	dist := math.Hypot(x2-x1, y2-y1)
	over := 0.0
	if dist > 30 {
		over = 2 + rnd()*4
	}
	ux, uy := 1.0, 0.0
	if dist > 0 {
		ux, uy = (x2-x1)/dist, (y2-y1)/dist
	}
	// Perpendicular wander, a smooth random walk kept within 2 px.
	px, py := -uy, ux
	off, vel := 0.0, 0.0
	var out []dragPoint
	for i := 1; i <= steps; i++ {
		u := float64(i) / float64(steps)
		// Minimum-jerk speed profile (a hand starts and stops smoothly),
		// skewed so the fastest part comes early and the end is slow.
		v := math.Pow(u, 0.7)
		e := v * v * v * (10 - 15*v + 6*v*v)
		along := e * (dist + over)
		vel = vel*0.7 + (rnd()-0.5)*0.6
		off = math.Max(-2, math.Min(2, off+vel))
		if i == steps {
			off = math.Max(-1, math.Min(1, off))
		}
		out = append(out, dragPoint{
			X:    x1 + ux*along + px*off,
			Y:    y1 + uy*along + py*off,
			Wait: time.Duration(12+rnd()*10) * time.Millisecond,
		})
	}
	if len(out) > 0 {
		out[len(out)-1].Wait = time.Duration(70+rnd()*110) * time.Millisecond
	}
	// Back from the overshoot in a few short, slow moves.
	last := out[len(out)-1]
	n := 3 + int(rnd()*3)
	for i := 1; i <= n; i++ {
		u := float64(i) / float64(n)
		out = append(out, dragPoint{
			X:    last.X + (x2-last.X)*u,
			Y:    last.Y + (y2-last.Y)*u,
			Wait: time.Duration(25+rnd()*30) * time.Millisecond,
		})
	}
	out[len(out)-1].X, out[len(out)-1].Y = x2, y2
	// Fit the uneven waits to dur: the whole drag, pause and moves back
	// included, takes what was asked (at least 4 ms a step).
	var main, tail time.Duration
	for i, p := range out {
		if i < steps-1 {
			main += p.Wait
		} else {
			tail += p.Wait
		}
	}
	if want := dur - tail; main > 0 {
		f := float64(max(want, time.Duration(steps-1)*4*time.Millisecond)) / float64(main)
		for i := 0; i < steps-1; i++ {
			out[i].Wait = time.Duration(float64(out[i].Wait) * f)
		}
	}
	return out
}

// Type types text into the focused element, one key at a time. Control
// characters are refused: "\r" or "\n" would press Enter and submit the form.
func (t *Tab) Type(ctx context.Context, text string) error {
	for _, r := range text {
		if unicode.IsControl(r) {
			return errors.New("only printable characters can be typed (no Enter, Tab or other control keys)")
		}
	}
	for _, r := range text {
		s := string(r)
		if err := t.C.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "text": s, "key": s, "unmodifiedText": s}, nil); err != nil {
			return err
		}
		if err := t.C.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": s}, nil); err != nil {
			return err
		}
		time.Sleep(time.Duration(70+rand.IntN(110)) * time.Millisecond)
	}
	return nil
}

var keys = map[string]struct {
	code string
	vk   int
}{
	"Backspace": {"Backspace", 8}, "Tab": {"Tab", 9}, "Delete": {"Delete", 46},
}

// Key presses a named key (Backspace, Tab, Delete) n times. There is no
// Enter: in a form field it submits the form, which is the fill script's job.
func (t *Tab) Key(ctx context.Context, name string, n int) error {
	k, ok := keys[name]
	if !ok {
		return fmt.Errorf("unknown key %q (Backspace, Tab, Delete; Enter is not allowed: it would submit the form)", name)
	}
	for i := 0; i < max(n, 1); i++ {
		p := map[string]any{"type": "rawKeyDown", "key": name, "code": k.code, "windowsVirtualKeyCode": k.vk}
		if err := t.C.Call(ctx, "Input.dispatchKeyEvent", p, nil); err != nil {
			return err
		}
		if err := t.C.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": name, "code": k.code, "windowsVirtualKeyCode": k.vk}, nil); err != nil {
			return err
		}
		time.Sleep(time.Duration(50+rand.IntN(60)) * time.Millisecond)
	}
	return nil
}
