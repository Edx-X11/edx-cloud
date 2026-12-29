#!/usr/bin/env python3
"""Builds the EDX Drive website into a folder for GitHub Pages.

    python3 site/build.py --out _site [--release release.json] [--repo Edx-X11/edx-cloud] [--address https://...]

release.json is GitHub's answer for the latest release. Without it the download buttons point at the releases page.
Every link inside the site is relative, so it works at any address; --address is only for search engines.
"""
import argparse
import html
import json
import shutil
from pathlib import Path

HERE = Path(__file__).resolve().parent
KINDS = [
    ("windows-x64.zip", "windows", "Windows 10 and 11", "Unzip it anywhere and open EDX Drive.exe."),
    ("windows-arm64.zip", "", "Windows on ARM", "The same, for ARM laptops."),
    ("mac.dmg", "mac", "Mac, any kind", "macOS 12 or later. Drag EDX Drive to Applications."),
    ("_amd64.deb", "linux", "Debian, Ubuntu, Mint", "sudo apt install ./ the file."),
    ("_arm64.deb", "", "Raspberry Pi OS (64-bit)", "sudo apt install ./ the file."),
    ("linux-x86_64.tar.gz", "", "Any other Linux", "Unpack it and run ./edx-drive."),
    ("linux-arm64.tar.gz", "", "Linux on ARM", "Unpack it and run ./edx-drive."),
    ("freebsd-x86_64.tar.gz", "", "FreeBSD", "Unpack it and run ./edx-drive. A service script is inside."),
    ("android.apk", "android", "Android 10 and later", "Open it on the phone and allow the install."),
    ("ios-unsigned.ipa", "ios", "iPhone and iPad", "Not signed: AltStore or Sideloadly has to put it on."),
]


def esc(s):
    return html.escape(str(s), quote=True)


def build(out, release, repo, address):
    page = f"https://github.com/{repo}/releases/latest"
    files = []
    for end, system, label, how in KINDS:
        a = next((a for a in (release or {}).get("assets", []) if a["name"].endswith(end)), None)
        if a:
            files.append((system, label, how, a["name"], a["browser_download_url"], f"{a['size'] / 1e6:.0f} MB"))
    names = {"windows": "Windows", "mac": "Mac", "linux": "Linux", "android": "Android", "ios": "iPhone"}
    buttons = "".join(f'<a class="btn main" data-os="{s}" href="{esc(next((f[4] for f in files if f[0] == s), page))}">Download for {n}</a>' for s, n in names.items())
    rows = "".join(f"<tr><th scope=\"row\">{esc(l)}<small>{esc(h)}</small></th><td><a href=\"{esc(u)}\">{esc(n)}</a></td><td>{z}</td></tr>" for _, l, h, n, u, z in files)
    if not rows:
        rows = f'<tr><td colspan="3">Every download is on the <a href="{page}">releases page</a>.</td></tr>'
    version = (release or {}).get("tag_name", "").lstrip("v")
    data = {"@context": "https://schema.org", "@type": "SoftwareApplication", "@id": address + "#app", "name": "EDX Drive", "url": address, "applicationCategory": "UtilitiesApplication",
            "description": "A free, open-source file manager, storage manager and personal cloud that shares files across your devices.",
            "operatingSystem": "Windows, macOS, Linux, FreeBSD, Android, iOS", "isAccessibleForFree": True, "offers": {"@type": "Offer", "price": "0", "priceCurrency": "GBP"},
            "license": "https://opensource.org/licenses/MIT", "downloadUrl": page, "screenshot": address + "static/img/photos.jpg",
            "author": {"@type": "Person", "@id": "https://maddie.etworks.xyz/#me", "name": "Maddie/Matta", "alternateName": ["E_DX", "Edx-X11"], "url": "https://maddie.etworks.xyz/"},
            "sameAs": [f"https://github.com/{repo}"]}
    if version:
        data["softwareVersion"] = version
    gh = f"https://github.com/{repo}"
    fill = {"JSONLD": '<script type="application/ld+json">' + json.dumps(data).replace("</", "<\\/") + "</script>", "BUTTONS": buttons, "ROWS": rows, "GITHUB": gh, "WIKI": gh + "/wiki",
            "RELEASES": page, "ADDRESS": address, "VERSION": f"Version {esc(version)}." if version else ""}
    if out.exists():
        shutil.rmtree(out)
    shutil.copytree(HERE / "static", out / "static")
    for name in ("index", "404"):
        s = (HERE / f"{name}.template.html").read_text(encoding="utf-8")
        for k, v in fill.items():
            s = s.replace("{{" + k + "}}", v)
        assert "{{" not in s, "a placeholder was left in the page"
        (out / f"{name}.html").write_text(s, encoding="utf-8")
    ipa = next((f for f in files if f[0] == "ios"), None)
    if ipa:  # AltStore and SideStore read this, and bring new versions to iPhones by themselves
        a = next(x for x in release["assets"] if x["name"] == ipa[3])
        about = "Your files, on all your devices, from your own computer: files, sync, sharing and network drives."
        source = {"name": "EDX Drive", "identifier": "xyz.etworks.edxdrive.source", "subtitle": "By E_DX", "website": address, "iconURL": address + "static/icon-192.png", "tintColor": "#C46B78",
                  "apps": [{"name": "EDX Drive", "bundleIdentifier": "xyz.etworks.edxdrive", "developerName": "Maddie/Matta (E_DX)", "subtitle": "Your files, on all your devices", "localizedDescription": about,
                            "iconURL": address + "static/icon-192.png", "tintColor": "#C46B78", "category": "utilities", "screenshots": [address + "static/img/phone.jpg"],
                            "versions": [{"version": version, "buildVersion": version, "date": release.get("published_at", ""), "localizedDescription": f"EDX Drive {version}", "downloadURL": a["browser_download_url"], "size": a["size"], "minOSVersion": "15.0"}],
                            "appPermissions": {"entitlements": [], "privacy": {
                                "NSLocalNetworkUsageDescription": "EDX Drive finds your other devices on this network, and lets them reach this one.",
                                "NSPhotoLibraryAddUsageDescription": "To save pictures you choose to your photos.",
                                "NSCameraUsageDescription": "To take a photo or video when you add one to the drive.",
                                "NSMicrophoneUsageDescription": "For the sound in a video you take."}}}],
                  "news": []}
        (out / "altstore.json").write_text(json.dumps(source, indent=1), encoding="utf-8")
    (out / ".nojekyll").write_text("")
    (out / "robots.txt").write_text(f"User-agent: *\nAllow: /\nSitemap: {address}sitemap.xml\n")
    (out / "sitemap.xml").write_text(f'<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>{address}</loc></url></urlset>\n')
    print(f"Built {out}: {len(files)} downloads, version {version or 'not released yet'}")


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="_site")
    ap.add_argument("--release")
    ap.add_argument("--repo", default="Edx-X11/edx-cloud")
    ap.add_argument("--address")
    a = ap.parse_args()
    rel = None
    if a.release and Path(a.release).is_file():
        try:
            rel = json.loads(Path(a.release).read_text(encoding="utf-8"))
        except json.JSONDecodeError:
            pass
        rel = rel if rel and "assets" in rel else None
    owner, name = a.repo.split("/")
    build(Path(a.out), rel, a.repo, (a.address or f"https://{owner.lower()}.github.io/{name}").rstrip("/") + "/")
