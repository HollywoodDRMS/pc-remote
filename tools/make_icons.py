"""Draws the PC Remote icon for the iPhone app, the Windows app and its tray."""
import json, os
from PIL import Image, ImageDraw
root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
INK, CREAM, AMBER, LIVE = (21, 23, 26), (236, 234, 228), (240, 164, 60), (98, 194, 127)

def mark(size, lamp, bg=True, bold=1.0):
    k = 4
    n = size * k
    im = Image.new("RGBA", (n, n), INK + (255,) if bg else (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    u = n / 100
    box = lambda a, b, c, e: [a * u, b * u, c * u, e * u]
    t = 6 * bold
    if bg:
        m = lambda v: v
    else:
        m = lambda v: 50 + (v - 50) * 1.42       # the tray mark fills its square
    b4 = lambda a, b, c, e: box(m(a), m(b), m(c), m(e))
    s = 1 if bg else 1.42
    # the PC's screen
    d.rounded_rectangle(b4(18, 25, 76, 64), radius=5 * u * s, outline=CREAM, width=int(t * u))
    d.rectangle(b4(42, 64, 52, 72), fill=CREAM)
    d.rounded_rectangle(b4(32, 70, 58, 76), radius=3 * u * s, fill=CREAM)
    # the phone in front of it, with a gap around it
    gap = 4
    d.rounded_rectangle(b4(60 - gap, 41 - gap, 84 + gap, 81 + gap), radius=8 * u * s, fill=INK if bg else (0, 0, 0, 0))
    d.rounded_rectangle(b4(60, 41, 84, 81), radius=5.5 * u * s, fill=lamp)
    d.rounded_rectangle(b4(67.5, 74, 76.5, 76.5), radius=1.2 * u * s, fill=INK)
    return im.resize((size, size), Image.LANCZOS)

ios = os.path.join(root, "ios/Resources/Assets.xcassets")
mark(1024, AMBER).convert("RGB").save(f"{ios}/AppIcon.appiconset/icon-1024.png")
json.dump({"images": [{"filename": "icon-1024.png", "idiom": "universal", "platform": "ios", "size": "1024x1024"}],
           "info": {"author": "xcode", "version": 1}}, open(f"{ios}/AppIcon.appiconset/Contents.json", "w"), indent=1)
json.dump({"info": {"author": "xcode", "version": 1}}, open(f"{ios}/Contents.json", "w"), indent=1)
win = os.path.join(root, "host/winres")
for name, lamp in (("idle", AMBER), ("live", LIVE)):
    sizes = [16, 20, 24, 32, 40, 48, 64, 256]
    ims = [mark(s, lamp, bg=False, bold=1.3 if s < 40 else 1.0) for s in sizes]
    ims[-1].save(f"{win}/{name}.ico", append_images=ims[:-1], sizes=[(s, s) for s in sizes])
json.dump({
    "RT_GROUP_ICON": {"#1": {"0000": "idle.ico"}},
    "RT_MANIFEST": {"#1": {"0409": {"identity": {"name": "PC Remote", "version": "1.0.0.0"}, "description": "PC Remote",
        "minimum-os": "win10", "execution-level": "as invoker", "dpi-awareness": "per monitor v2", "long-path-aware": True, "use-common-controls-v6": True}}},
    "RT_VERSION": {"#1": {"0000": {"fixed": {"file_version": "1.0.0.0", "product_version": "1.0.0.0"},
        "info": {"0409": {"FileDescription": "PC Remote", "ProductName": "PC Remote", "OriginalFilename": "PC Remote.exe", "FileVersion": "1.0.0.0", "ProductVersion": "1.0.0.0"}}}}},
}, open(f"{win}/winres.json", "w"), indent=1)
