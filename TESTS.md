# Live tests against public CAPTCHA demo pages

Run on 2026-12-16 in the CDP Chrome (port 9333, macOS, devicePixelRatio 2) with
`bin/captchasolver --tab <id> --shots <dir>` and the default model (opus). Each demo was opened
in a new tab and closed afterwards. "Server verified" means the demo's own verify step accepted
the result: a siteverify answer, a form POST, or the vendor's page saying it passed. None of
the pages is a real site and nothing personal was typed. 29 solver runs, about $2.30 in total.

Outcome is the tool's status line. A text image is `TYPED`, because only the form's submit can
tell whether the answer was right. "Before" rows are runs that failed before a fix in this
branch; the row under them is the run after the fix.

## Results, ordered by how likely the kind is on a job application form

| Kind | Demo URL | Detected as | Outcome | Actions | Time | Cost | Server verified | Notes / why it failed |
|---|---|---|---|---|---|---|---|---|
| reCAPTCHA v2 (regression) | https://www.google.com/recaptcha/api2/demo | recaptcha-checkbox | SOLVED | 1 | 9 s | $0.02 | yes: "Verification Success... Hooray!" | checkbox only |
| hCaptcha (regression) | https://accounts.hcaptcha.com/demo | hcaptcha-checkbox → hcaptcha-challenge | SOLVED | 3 | 26 s | $0.04 | yes: siteverify `success: true` | drag-the-pipe puzzle, one round |
| reCAPTCHA v2 Enterprise | https://2captcha.com/demo/recaptcha-v2-enterprise | recaptcha-checkbox | SOLVED | 1 | 14 s | $0.02 | yes: `success: true, valid: true`, score 0.3 | checkbox passed without an image round |
| reCAPTCHA v2 invisible | https://2captcha.com/demo/recaptcha-v2-invisible | NONE before the submit (correct) | no solve needed | 0 | – | $0.00 | yes: `success: true` after the form's Check | **before:** the corner badge (`anchor … size=invisible`) was taken for a `widget` CAPTCHA, so Claude would have clicked the badge. **Fix:** ignore signatures |
| Cloudflare Turnstile | https://2captcha.com/demo/cloudflare-turnstile | turnstile | SOLVED | 1 | 10 s | $0.02 | yes: `success: true` (test sitekey 3x…FF, interactive) | **before:** not seen at all (iframe in a *closed* shadow root), and the 2Captcha logo was taken for a text image. **Fix:** CDP DOM walk with `pierce`; logo/icon filter |
| Text image (2Captcha "normal") | https://2captcha.com/demo/normal | image-text | TYPED | 2 | 13 s | $0.03 | yes: "Captcha is passed successfully!" | read W9H5K |
| Text image (BotDetect) | https://captcha.com/demos/features/captcha-demo.aspx | image-text | TYPED | 2 | 10 s | $0.03 | yes: page says "Correct!" | |
| ↳ before | same | image-text | TYPED | 3 | 16 s | $0.03 | – | Claude clicked the form's own **Validate** button (it was inside the region). **Fix:** the form's submit buttons in a text-image region are refused, and the prompt says not to submit |
| MTCaptcha | https://2captcha.com/demo/mtcaptcha | mtcaptcha | SOLVED | 2 | 16 s | $0.04 | yes: `success: true`, `valid:captcha-solved` | text image inside the widget, read IYKI |
| Friendly Captcha (v2) | https://friendlycaptcha.com/demo/ → developer.friendlycaptcha.com/playground | friendly | SOLVED | 1 | 9 s | $0.02 | no: the playground has no verify step | `frc-captcha-response` 6725 chars |
| ALTCHA | https://altcha.org/ | altcha | SOLVED | 1 | 9 s | $0.02 | no: the widget is in test mode (token `{"test":true}`) | proof-of-work toggle |
| Cap | https://trycap.dev/guide/demo | cap | SOLVED | 1 | 8 s | $0.02 | no: the demo endpoint hands out an empty token | counted from the widget's own `data-state=done` |
| ↳ before | same | cap | FAILED | 1 | 25 s / 20 s (2 runs) | $0.04 / $0.03 | – | the widget said "You're a human", but its `solve` event carried `{token: ""}`, so no token ever appeared. **Fix:** a widget's own passed state counts as solved |
| Prosopo | https://demo.prosopo.io/ | prosopo | SOLVED | 1 | 15 s | $0.03 | no: the demo is a sign-up form, not submitted | iframe in a closed shadow root, found by the new CDP walk; `procaptcha-response` 1098 chars |
| CaptchaFox | https://captchafox.com/#demo | captchafox | SOLVED | 1 | 24 s | $0.03 | no: the homepage demo has no verify step | **before:** NONE. **Fix:** container `[id^=cf-widget-]` and token `cf-captcha-response` added |
| Yandex SmartCaptcha | https://captcha-api.yandex.ru/demo | yandex-checkbox → yandex | SOLVED | 4 | 27 s | $0.09 | yes: the form POST answered "Hello, user!" | checkbox, then a text challenge ("grunt crumbs"). **Before:** detected as `awswaf` (Yandex also uses `#captcha-container`) and its iframe src was not matched. **Fix:** Yandex frame signatures; the AWS selector applies only when AWS's script is present |
| GeeTest v4 | https://2captcha.com/demo/geetest-v4 | geetest | SOLVED | 2 | 31 s | $0.06 | yes: `result: success` | slide puzzle, first drag right |
| ↳ before | same | geetest | FAILED | 2 | 39 s | $0.09 | yes: `result: success` | the widget passed, but v4 writes no token field. **Fix:** `geetest_lock_success` counts as passed |
| GeeTest v3 | https://2captcha.com/demo/geetest | geetest | SOLVED | 9 | 1 m 50 s | $0.22 | yes: `success: true`, seccode | slide puzzle, passed on round 5 |
| ↳ before | same | geetest | FAILED | 1 | 26 s | $0.04 | – | the popup was not photographed: its button and its popup had the same priority. **Fix:** popup selectors rank first |
| ↳ later | same | geetest | FAILED | 10 / 6 | 2 m 3 s / 1 m 9 s | $0.25 / $0.14 | no | **vendor:** in all 8 rounds the piece sat on the gap, yet each was "Try again", then "Network failure 113". That is GeeTest's risk check on this browser/IP after repeated tries. The new drag passed v4 first time and the same page passed once earlier |
| Tencent (slider) | https://cloud.tencent.com/product/captcha (first 立即体验) | tencent | SOLVED | 1 | 23 s | $0.06 | yes: Tencent's page says 验证成功！ | **before:** NONE (new in-page markup `#tcaptcha_transform_dy.tencent-captcha__transform`). **Fix:** selector |
| Tencent (click the characters in order) | same page, second 立即体验 (文字点选) | tencent | SOLVED | 4 | 21 s | $0.06 | yes: 验证成功！ | 3 characters in order, then 确定 |
| NetEase Yidun (slider) | https://dun.163.com/trial/jigsaw | yidun | SOLVED | 8 | 2 m 3 s | $0.28 | partly: the `NECaptchaValidate` token was filled; the trial page has no form check | float slider. The picture shows only while the mouse is over the slider, and the piece moves about 0.9× the handle. **Fix:** the region covers the panel above the slider; new `hover` tool; the prompt says to scale after a miss |
| Shumei (slider) | https://www.ishumei.com/trial/captcha.html | shumei | SOLVED | 1 | 27 s | $0.06 | the widget showed its own success (`slide_success`); no form check | float slider with a decoy gap |
| ↳ before | same | shumei | FAILED | 4 / 6 | 1 m 19 s / 1 m 59 s | $0.20 / $0.31 | – | **before:** not detected (no Shumei signature). Then passes were missed: the trial page shows success for about a second before it resets, and we looked 1.2 s after the drag. **Fix:** Shumei signature with its panel, its success classes count as passed, and the page is watched for a pass during each action's settle time |

## Kinds not run, and why

| Kind | Where we looked | Why not |
|---|---|---|
| Lemin | https://2captcha.com/demo/lemin | the widget never loads (`#lemin-cropped-captcha` stays 0 px high); lemin.me does not resolve. Vendor down |
| Arkose / FunCaptcha | https://nopecha.com/demo/funcaptcha | the page only says "Requires NopeCHA extension"; no other public demo found |
| VAPTCHA | https://www.vaptcha.com/ | the homepage shows an SVG drawing of the widget, not a live one |
| DataDome | https://antoinevastel.com/bots/datadome | redirects to the author's home page; no challenge shown to this browser |
| Aliyun, AWS WAF, Capy, Kasada, HUMAN, Akamai, TikTok, Temu, Binance | vendor sites | no public demo found (Capy's site does not resolve). Kasada, HUMAN and Akamai have nothing to look at anyway |
| 2Captcha "rotatecaptcha", "clickcaptcha", "text" | 2captcha.com/demo | 2Captcha's own mock-ups, not vendor widgets |

## Summary

All 20 kinds/variants with a live demo have a passing run after this branch's fixes (SOLVED,
TYPED, or for invisible reCAPTCHA no challenge at all). 13 of them were confirmed by the demo's
server or the vendor's own page. GeeTest v3 is the weak spot: one pass in four runs, with the
vendor rejecting well-placed pieces.

Before this branch, 8 of them could not have passed: Turnstile and Prosopo (closed shadow
root), CaptchaFox, Shumei and the current Tencent markup (no signature), Yandex (taken for AWS
WAF), GeeTest v4 and Cap (no token field). In addition, GeeTest v3's popup was never
photographed, the invisible reCAPTCHA badge was taken for a CAPTCHA, and on BotDetect Claude
could press the form's own submit button.

## Regression after the reviewers' minor fixes (2026-12-16, branch worktree-captcha-minor-fixes)

What changed: lure checked before any solved/passed test; text-image region built only from
the CAPTCHA's own box or a field named captcha, capped at 650x300 px, every other control in it
refused (the CAPTCHA's refresh stays clickable); no Enter key, no control characters typed, no
keys while the focus is outside the CAPTCHA; answer fields judged by the browser's `type`;
drags take the asked time in all. Each demo in a new tab, closed afterwards; 4 solver runs, $0.15.

| Kind | Demo URL | Detected as | Outcome | Actions | Time | Cost | Server verified | Notes |
|---|---|---|---|---|---|---|---|---|
| reCAPTCHA v2 | https://www.google.com/recaptcha/api2/demo | recaptcha-checkbox | SOLVED | 1 | 10 s | $0.04 | yes: "Verification Success... Hooray!" | checkbox only |
| hCaptcha | https://accounts.hcaptcha.com/demo | hcaptcha-checkbox → hcaptcha-challenge | SOLVED | 3 | 26 s | $0.05 | yes: siteverify `success: true` | pipe drag puzzle, one round |
| Text image (2Captcha "normal") | https://2captcha.com/demo/normal | image-text, 276x162, 0 controls refused | TYPED | 2 | 12 s | $0.03 | yes: "Captcha is passed successfully!" | read W9H5K |
| Text image (BotDetect) | https://captcha.com/demos/features/captcha-demo.aspx | image-text, 538x94, 2 controls refused (Validate, audio link) | TYPED | 2 | 15 s | $0.03 | yes: page says "Correct!" | **before this fix** `--detect` also found 3 more 757-px-wide image-text regions: the sidebar's sample pictures, each joined to the `captchaCode` field. Now one region |

Not re-tested live: the Zoho Recruit text image (it is in the user's own tab, which is not
touched). Its shape is covered by the fixture tests in `internal/page/detect_test.go` only as
far as it matches them: a picture with its answer field inside a captcha-named box, or a field
named captcha near the picture. Run `bin/captchasolver --tab zohorecruit --detect --shots /tmp/x`
before the next real application to confirm.

Re-run a row with:

    curl -s -X PUT 'http://127.0.0.1:9333/json/new?<demo url>'      # prints the new tab's id
    bin/captchasolver --tab <id prefix> --detect --shots /tmp/x     # what it sees
    bin/captchasolver --tab <id prefix> --shots /tmp/x              # solve
    curl -s http://127.0.0.1:9333/json/close/<id>                   # close only that tab

## Real forms (2026-12-16)

| Form | CAPTCHA | Outcome | Notes |
|---|---|---|---|
| BambooHR ×2 | reCAPTCHA v2 checkbox | SOLVED, 1 action, 10-12 s, $0.02 | form submitted ("Thank You") |
| Zoho Recruit | text image | TYPED, 13 s, $0.04 | accepted ("Success! Thank you") |
| Zoho Recruit | text image (754 px answer field) | TYPED, 14 s, $0.04 | accepted ("submitted successfully") |
| Lever | hCaptcha (new full-page "enclave" frame) | token issued (hCaptcha checkcaptcha pass:true) | **Lever refused the first token** (POST /apply 400 "error verifying"); 2026-12-17: solving it once and then submitting again (files attached again) went through without a new challenge |

Fixed from these runs: the enclave frame is an `hcaptcha-challenge`; a full-page CAPTCHA frame is narrowed to the
challenge panel inside it (read over its own CDP target), and an idle one is dropped; hCaptcha, reCAPTCHA and
Turnstile count as solved only with a filled token, never because the frame went away (hCaptcha hides it between
rounds: the first Lever runs said SOLVED with an empty token).
