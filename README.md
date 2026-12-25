# Shh

An ad and tracker blocker for a whole Windows laptop. It covers every browser and every app, and an included add-on also removes YouTube ads.

For a phone or tablet, see [Shh for Android](android/README.md) or [Shh for iPad](ipad/README.md).

## Install

1. Run `Shh-Setup-0.2.1.exe` and accept the administrator prompt. The file isn't code-signed yet, so Windows may show "Windows protected your PC". Choose **More info**, then **Run anyway**.
2. The control page opens at http://127.0.0.1:7447. You can also find **Shh ad blocker** in the Start menu.

### YouTube ads

YouTube serves its ads from the same place as its videos, so removing them takes an add-on inside the browser. It comes with Shh, but Chrome, Edge and Brave don't let a program switch on an add-on by itself. Once per browser, open the control page and follow the steps under **YouTube ads**. After that the add-on follows Shh's pause and off switches, and updates along with it.

Firefox isn't supported yet, because it only accepts add-ons signed by Mozilla.

To remove Shh, use **Settings > Apps > Installed apps > Shh ad blocker > Uninstall**. Your previous DNS settings come back.

## How it works

Before an app can show an ad, it has to look up the address of the ad server. Shh runs a small DNS server on the laptop and points every Wi-Fi, Ethernet and mobile connection at it. Lookups for almost 300,000 known ad and tracker domains get the answer "nowhere". All other lookups go to the DNS servers your network already uses.

- The lists are [HaGeZi Multi](https://github.com/hagezi/dns-blocklists) and [StevenBlack hosts](https://github.com/StevenBlack/hosts), refreshed daily. A StevenBlack snapshot is built in, so it works before the first download.
- If your network's DNS servers don't respond, Shh falls back to Cloudflare (1.1.1.1) and Quad9 (9.9.9.9).
- Lookup history stays in memory, is never sent anywhere, and is gone after a restart. Programs on this laptop can read it from the control page.

## What it can't block

- **Ads from the same servers as the content**, such as sponsored posts on Facebook, Instagram and X, and Google search ads. Blocking those domains would block the site too.
- **Empty spaces** where an ad used to be. Shh stops the ad but can't change the page.
- **Browsers where you chose your own secure DNS provider.** They skip the laptop's DNS. Set secure DNS to the default or off.
- **VPN connections**, which keep their own DNS so that names inside the VPN work. The control page shows when this happens.
- Apps that connect to a fixed address without a DNS lookup.

- **YouTube ads, whenever YouTube changes how it serves them.** The add-on then needs an update. It doesn't cover the YouTube app from the Microsoft Store or a TV.

- **JioHotstar**, on purpose. Its users report accounts being locked for about a day after using ad blockers, so Shh lets everything there through, ads included.

## If something breaks

Open the control page, pause blocking, and see if that fixes it. If so, find the blocked name under **Recent lookups** and choose **Allow**.

If the laptop has no internet and the control page doesn't open, run this in a terminal opened as administrator:

    & "$env:ProgramFiles\Shh\shh.exe" uninstall

## Development

    go test ./...
    go run . run          # DNS on 127.0.0.1:5353, changes no system settings
    ./build.sh            # builds the installers into dist/

`node test/youtube.js` runs the YouTube add-on in Chromium (needs Playwright). `test/windows.ps1` installs, uses, breaks and removes Shh on a real Windows machine. GitHub Actions runs both on every push.
