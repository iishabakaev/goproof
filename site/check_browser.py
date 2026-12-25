"""Optional keyboard and layout run against the local preview. See site/README.md."""

import sys
from pathlib import Path

from playwright.sync_api import sync_playwright

BASE = "http://127.0.0.1:18765/goproof/"
START = "guide/quickstart/"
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
    for width in (360, 1280):
        page = browser.new_page(viewport={"width": width, "height": 800})
        for path in ("guide/", START, "guide/contracts/", "guide/cli/", PLUGIN, ""):
            assert page.goto(BASE + path).status == 200
            assert page.url == BASE + path
            count = check_page(page, width)
            assert page.reload().status == 200
            assert page.url == BASE + path
            assert check_page(page, width) == count
            print(width, path or "home", "scrollable pre", count)
        navigate(page, width, 8, START, "home")
        navigate(page, width, 6, PLUGIN, "quickstart")
        navigate(page, width, 1, "", "plugin")
        page.close()
    browser.close()
