# Shh for iPad

iPadOS doesn't run the Windows app, so the iPad uses two pieces. Neither needs a Mac or a paid Apple developer account.

| Covers | Piece |
|---|---|
| Ads and trackers in apps and websites | `Shh-iPad.mobileconfig`, a settings profile from this folder |
| YouTube, and leftover ads on websites, in Safari | [uBlock Origin Lite](https://apps.apple.com/app/ublock-origin-lite/id6745342698), a free App Store app made by others (needs iPadOS 18.6) |

## Install the profile

1. On the iPad, open `Shh-iPad.mobileconfig` on GitHub in Safari and use the **Download raw file** button.
2. Open the **Files** app, then **Downloads**, and tap the file.
3. Open **Settings**, tap **Profile Downloaded** and choose **Install**. It says "Not Signed" because it has no paid certificate.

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
