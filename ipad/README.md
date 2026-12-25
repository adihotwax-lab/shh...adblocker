# Shh for iPad

iPadOS doesn't run the Windows app, so the iPad uses two pieces. Neither needs a Mac or a paid Apple developer account.

| Covers | Piece |
|---|---|
| Ads and trackers in apps and websites | `Shh-iPad.mobileconfig`, a settings profile from this folder |
| YouTube, and leftover ads on websites, in Safari | [uBlock Origin Lite](https://apps.apple.com/app/ublock-origin-lite/id6745342698), a free App Store app made by others (needs iPadOS 18.6) |

## Install the profile

1. On the iPad, open [this install link](https://github.com/adihotwax-lab/shh...adblocker/raw/main/ipad/Shh-iPad.mobileconfig) in the Safari app. Other browsers, and pages opened inside another app, may only show or save the file.
2. Tap **Allow** when Safari says the website wants to download a configuration profile.
3. Straight away, open **Settings**, tap **Profile Downloaded** and choose **Install**. iPadOS warns that it can't verify who signed the profile, because it has no paid certificate.

Opening a saved copy from the Files app shows its text instead of installing it.

To turn it off, remove **Shh ad blocker** under **Settings > General > VPN & Device Management**.

## Set up YouTube

1. Install uBlock Origin Lite from the App Store.
2. In **Settings > Apps > Safari > Extensions**, turn it on and allow it on all websites.
3. Watch at youtube.com in Safari. Ads in the YouTube app can't be blocked.

## Differences from Windows

- Address lookups go to [Control D's free DNS](https://docs.controld.com/docs/free-dns), which says it keeps no logs. On Windows, Shh filters on the laptop itself.
- It uses the HaGeZi Multi list only, not StevenBlack's as well.
- There is no control page: a single site can't be allowed without editing the profile.
- A VPN or iCloud Private Relay can bypass the profile.
- JioHotstar's own addresses skip the filter, as on Windows. uBlock Origin Lite doesn't know about this, so watch JioHotstar in its app instead of Safari.
- On iPadOS 26 and later, the iPad uses its normal DNS if Control D can't be reached, so ads can briefly return.

Apple marks this kind of profile as deprecated from iPadOS 27 but still lists it as supported there. A later iPadOS may need the newer format.

## Changing the profile

Edit `profile.xml`, then run `ipad/sign.sh` to rebuild `Shh-iPad.mobileconfig`. Remove the old profile from the iPad before installing the new one, because each build is signed with a new certificate.
