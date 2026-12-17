# captchasolver

Claude looks at the CAPTCHA in your own (CDP) Chrome tab and solves it with the mouse and
keyboard: checkboxes, image grids, click-the-object, sliders, rotate, text images.

    captchasolver --tab jobs.lever.co --success 'application (was )?submitted|thank'
    captchasolver --tab zohorecruit --detect --shots /tmp/x     # what it sees, no Claude

Tools Claude gets (in process, nothing else): look, hover, click, drag, type, key, wait, zoom
(a magnified crop with a grid labelled in main-picture coordinates, for slider distances).
Drags follow a hand-like track: nearly straight, a gentle start, slowing down, a small
overshoot and correction, 1.3-2 s in all (slider CAPTCHAs score the track). There is no Enter
key and no typing outside the CAPTCHA: submitting the form is the fill script's job.

Detection covers the widgets in the FuckCaptcha catalog (github.com/vsmutok/FuckCaptcha):
hCaptcha, reCAPTCHA v2/Enterprise, Turnstile, Arkose, DataDome, GeeTest, Tencent, Yandex,
MTCaptcha, Prosopo, CaptchaFox, VK, Lemin, Capy, Aliyun, Yidun, Shumei, VAPTCHA, AWS WAF,
Friendly Captcha, ALTCHA, Cap, text images (Zoho, BotDetect, Amazon, math "3 + 4" pictures; the answer field may be text,
number, tel, search or a textarea, judged by the browser's `type`, and must sit in the
CAPTCHA's own box or be named captcha; the region is at most 650x300 px and the form's other
controls in it are refused). Iframes in closed
shadow roots (Turnstile, Prosopo) are found through CDP. Invisible reCAPTCHA/hCaptcha badges
are not a CAPTCHA: those show a challenge only after the form's submit. A ClickFix "fake CAPTCHA"
(asks you to press Win+R / paste into a terminal) is refused: `UNSAFE`, exit 3.
Not possible: audio-only challenges, invisible scoring with nothing to see (Kasada, Akamai,
HUMAN, reCAPTCHA v3: those depend on the browser, not on solving).

Tested 2026-12-16 against 20 public demo pages (TESTS.md has the table): all pass after the
fixes, 13 confirmed by the demo's server. reCAPTCHA v2, Enterprise, invisible, hCaptcha,
Turnstile, text images, MTCaptcha, Yandex, GeeTest v4, Tencent (slider and click-in-order)
pass on the first round; GeeTest v3 is often refused by GeeTest even with the piece in place.