"""Optional keyboard and layout run against the local preview. See site/README.md."""

import sys
from pathlib import Path

from playwright.sync_api import sync_playwright

BASE = "http://127.0.0.1:18765/goproof/"
START = "guide/quickstart/"
EXAMPLES = "guide/examples/"
AUDIO = "guide/audioplan/"
PLUGIN = "guide/golangci-lint/"


def check_page(page, width):
    assert page.evaluate("[innerWidth, innerHeight]") == [width, 800]
    assert page.evaluate("document.documentElement.scrollWidth") == width
    assert page.locator("main h1").is_visible()
    assert page.evaluate("document.styleSheets[0].cssRules.length > 0")
    overflow = page.evaluate("""Array.from(document.querySelectorAll('*')).filter(e =>
        e.clientWidth && e.scrollWidth > e.clientWidth && !e.closest('pre')
    ).map(e => e.tagName)""")
    assert not overflow, (page.url, overflow)
    install = page.locator('pre:has(code.language-sh):has-text("go install github.com/iishabakaev/")')
    assert install.count() == 1 and install.evaluate("el => el.scrollWidth <= el.clientWidth"), page.url
    return page.locator("pre").evaluate_all(
        "els => els.filter(e => e.scrollWidth > e.clientWidth).length"
    )


def navigate(page, width, tabs, destination, name):
    for _ in range(tabs):
        page.keyboard.press("Tab")
        focus = page.evaluate("""() => {
            const a = document.activeElement;
            const style = getComputedStyle(a);
            const rect = a.getBoundingClientRect();
            return [document.hasFocus(), a.matches('a:focus-visible'),
                    style.outline, rect.top >= 0 && rect.bottom <= innerHeight, a.href];
        }""")
        assert focus[:4] == [True, True, "3px solid rgb(229, 131, 0)", True], focus
    assert focus[4] == BASE + destination, focus
    page.screenshot(path=output / f"{width}-{name}.png")
    page.keyboard.press("Enter")
    page.wait_for_url(BASE + destination, timeout=5000)
    check_page(page, width)


output = Path(sys.argv[1])
if not __debug__:
    sys.exit("Run without -O to enable assertions")
with sync_playwright() as playwright:
    browser = playwright.chromium.launch()
    print("Chromium", browser.version)
    page = browser.new_page(viewport={"width": 1200, "height": 630})
    assert page.goto(BASE).status == 200
    page.screenshot(path=output / "preview.png")
    page.close()
    for width in (320, 360, 768, 961, 1280):
        page = browser.new_page(viewport={"width": width, "height": 800})
        for path in ("guide/", START, "guide/contracts/", EXAMPLES, AUDIO, "guide/cli/", "guide/library/", PLUGIN, ""):
            assert page.goto(BASE + path).status == 200
            assert page.url == BASE + path
            count = check_page(page, width)
            rows = page.locator(".sections a").evaluate_all("links => links.map(a => a.offsetTop)")
            if width <= 360:
                assert rows == [rows[0]] * 4 + [rows[-1]] * 4 and rows[0] < rows[-1], rows
            else:
                assert rows == [rows[0]] * 8, rows
            if path == EXAMPLES:
                assert count == 0
                assert page.locator("article pre code.language-go").count() == 17
            if path == AUDIO:
                assert count == 0
                assert page.locator("article pre code.language-go").count() == 4
            assert page.reload().status == 200
            assert page.url == BASE + path
            assert check_page(page, width) == count
            print(width, path or "home", "scrollable pre", count)
        navigate(page, width, 12, START, "home")
        navigate(page, width, 10, PLUGIN, "quickstart")
        navigate(page, width, 2, "", "plugin")

        assert page.locator(".output .bug").is_visible()
        assert page.locator(".output .fix").is_hidden()
        page.get_by_role("radio", name="With bug").focus()
        page.keyboard.press("ArrowRight")
        assert page.get_by_role("radio", name="Fixed").is_checked()
        assert page.locator(".source .bug").is_hidden()
        assert page.locator(".output .bug").is_hidden()
        assert page.locator(".output .fix").is_visible()
        assert check_page(page, width) == 0
        page.keyboard.press("ArrowLeft")
        assert page.locator(".source .bug").is_visible()
        assert page.locator(".output .bug").is_visible()

        page.goto(BASE + "guide/")
        navigate(page, width, 6, EXAMPLES, "guide")
        for label, anchor in (("Apply quotas and roll back", "10-batch-sizing"),
                              ("Verify a group booking", "11-group-booking")):
            page.get_by_role("link", name=label).click()
            page.wait_for_url(BASE + EXAMPLES + "#" + anchor, timeout=5000)
            assert page.locator(f'h2[id="{anchor}"]').evaluate(
                "el => { const r = el.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; }"
            )
            page.screenshot(path=output / f"{width}-{anchor}.png")

        page.goto(BASE + EXAMPLES)
        navigate(page, width, 7, AUDIO, "examples")
        assert page.get_by_role("heading", name="Verify an AudioPlan").is_visible()

        page.goto(BASE + "guide/cli/")
        if page.locator("details.toc").is_visible():
            page.locator("details.toc summary").click()
        page.locator('.toc a[href="#exit-codes"]:visible').click()
        page.wait_for_url(BASE + "guide/cli/#exit-codes", timeout=5000)
        assert page.locator("#exit-codes").evaluate(
            "el => { const r = el.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; }"
        )
        page.close()
    browser.close()
