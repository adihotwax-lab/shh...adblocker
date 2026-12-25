# Shh for Android

An ad and tracker blocker for a whole Android phone or tablet. It covers every app and browser, and has its own screen for YouTube without ads. Needs Android 8 or newer.

## Install

1. On the phone, download [Shh.apk](https://github.com/adihotwax-lab/shh...adblocker/releases/download/android-v0.3.0/Shh.apk) and open it.
2. Android asks whether your browser may install apps. Allow it, go back and choose **Install**. If Play Protect warns that it doesn't know the app, choose **More details**, then **Install anyway**.
3. Open Shh, tap **Turn on** and accept the VPN request.

To update, install a newer Shh.apk over the old one. Your rules stay.

From January 2027 Google starts to require an extra step for apps from developers it hasn't verified. Where that applies, Android shows how to allow them, and the first time takes a day.

## How it works

Before an app can show an ad, it has to look up the address of the ad server. Shh becomes the phone's DNS server and answers "nowhere" for almost 300,000 known ad and tracker domains. It uses the same lists and rules as [Shh for Windows](../README.md).

Android only allows this through its VPN feature, so a key icon shows while Shh is on. There is no VPN server. Only lookups go to Shh, on the phone itself, and all other traffic goes straight to the network as before.

## YouTube

The YouTube app gets its ads from the same place as its videos, and other apps can't change it. So Shh has its own YouTube screen, which shows YouTube's website with the ads taken out. Open it from Shh, or choose **Share**, then **Shh** on a video in the YouTube app.

Google doesn't allow signing in there. To watch signed in, use Firefox with the uBlock Origin add-on.

## What it can't block

- Ads inside the YouTube app, and sponsored posts in apps such as Instagram and Facebook.
- Anything while another VPN is on. Android runs one VPN at a time.
- Lookups sent to a **Private DNS** provider you chose in Android's settings, or to a browser's own secure DNS. Shh warns about the first.
- **JioHotstar**, on purpose. Its users report accounts being locked for about a day after using ad blockers.

## Development

`./android/build.sh` builds the app (see the top of that file for what it needs). `node test/android.js app-debug.apk` tries it out on a connected emulator. GitHub Actions runs both on every push.

CI leaves the unsigned release build in a draft GitHub release. Sign it, then publish it as `android-v<version>` with the file named `Shh.apk`. Android only installs an update that is signed with the same key as the installed app, so the key must never be lost, and it is not in this repository.
