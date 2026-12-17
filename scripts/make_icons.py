"""Fabrique les icônes de Prisme (appli, installeur, zone de notification) à partir du logo SVG.

Rendu dans un Chromium sans fenêtre (Playwright) : rien ne s'affiche à l'écran.
Usage : python -I scripts/make_icons.py
"""

from pathlib import Path

from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parent.parent
BUILD = ROOT / "build"

# stroke : épaisseur des traits du prisme (plus épais pour la petite icône, sinon il disparaît)
def logo(size: int, stroke: float, ray: float) -> str:
    return f"""<!doctype html><html><body style="margin:0;background:transparent">
<svg width="{size}" height="{size}" viewBox="0 0 30 30" xmlns="http://www.w3.org/2000/svg">
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#8ea8ff"/><stop offset="1" stop-color="#b59cff"/>
    </linearGradient>
  </defs>
  <rect width="30" height="30" rx="9" fill="url(#g)"/>
  <path d="M15 7.2l7.4 13.2H7.6z" fill="none" stroke="#fff" stroke-width="{stroke}" stroke-linejoin="round"/>
  <path d="M4 15.9L10.75 14.75M18.9 14.2L25.8 11.7M19.6 15.4L26.2 15.9M20.3 16.6L25.4 19.5" fill="none" stroke="#fff"
        stroke-width="{ray}" stroke-linecap="round" opacity="0.9"/>
</svg></body></html>"""


def main() -> None:
    BUILD.mkdir(exist_ok=True)
    targets = [("icon.png", 256, 1.7, 1.4), ("tray.png", 32, 2.4, 2.0)]
    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        for name, size, stroke, ray in targets:
            page = browser.new_page(viewport={"width": size, "height": size}, device_scale_factor=1)
            page.set_content(logo(size, stroke, ray))
            page.locator("svg").screenshot(path=str(BUILD / name), omit_background=True)
            page.close()
            print(f"{name} : {size}x{size}")
        browser.close()


if __name__ == "__main__":
    main()
