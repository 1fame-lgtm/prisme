"""Fabrique les icônes de Prisme (appli, installeur, zone de notification) à partir du logo SVG.

Rendu dans un Chromium sans fenêtre (Playwright) : rien ne s'affiche à l'écran.
Usage : python -I scripts/make_icons.py
"""

from pathlib import Path

from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parent.parent
BUILD = ROOT / "build"

# Logo « Spectre » (choisi le 21/12) : trois prismes de couleur qui se mêlent sur fond nuit.
# spread : écart entre les trois prismes (un peu plus grand en 32 px pour que les couleurs restent lisibles)
def logo(size: int, spread: float) -> str:
    tri = "M15 6.5L23 21.5H7z"
    return f"""<!doctype html><html><body style="margin:0;background:transparent">
<svg width="{size}" height="{size}" viewBox="0 0 30 30" xmlns="http://www.w3.org/2000/svg">
  <rect width="30" height="30" rx="8" fill="#151a2e"/>
  <g style="isolation:isolate">
    <path d="{tri}" transform="translate({-spread} {spread / 2})" fill="#ff4d8d" style="mix-blend-mode:screen"/>
    <path d="{tri}" transform="translate({spread} {spread / 2})" fill="#3fc8ff" style="mix-blend-mode:screen"/>
    <path d="{tri}" transform="translate(0 {-spread * 0.78})" fill="#8b6bff" style="mix-blend-mode:screen"/>
  </g>
</svg></body></html>"""


def main() -> None:
    BUILD.mkdir(exist_ok=True)
    targets = [("icon.png", 256, 1.8), ("tray.png", 32, 2.2)]
    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        for name, size, spread in targets:
            page = browser.new_page(viewport={"width": size, "height": size}, device_scale_factor=1)
            page.set_content(logo(size, spread))
            page.locator("svg").screenshot(path=str(BUILD / name), omit_background=True)
            page.close()
            print(f"{name} : {size}x{size}")
        browser.close()


if __name__ == "__main__":
    main()
