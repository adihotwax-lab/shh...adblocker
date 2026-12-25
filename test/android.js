// Installs the debug app on a connected emulator and uses it like a person
// would.   node test/android.js path/to/app-debug.apk
const {execFileSync} = require('child_process');
const fs = require('fs'), path = require('path');

const apk = process.argv[2], id = 'shh.adblocker', shots = path.join(__dirname, '..', 'dist', 'android-screens');
fs.mkdirSync(shots, {recursive: true});
let failed = 0;
const check = (what, ok, extra = '') => { console.log(ok ? 'PASS ' : 'FAIL ', what, ok ? '' : extra); if (!ok) failed++ };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const until = async (f, tries = 40) => { for (let i = 0; i < tries; i++) { try { const v = await f(); if (v) return v } catch {} await sleep(500) } };
const adb = (...a) => execFileSync('adb', a, {encoding: 'utf8', maxBuffer: 1 << 26, timeout: 120000});
const sh = cmd => adb('shell', cmd);
const shot = name => fs.writeFileSync(path.join(shots, name + '.png'), execFileSync('adb', ['exec-out', 'screencap', '-p'], {maxBuffer: 1 << 26}));
// The dump tool itself sometimes crashes after writing its file.
const screen = () => { sh('uiautomator dump /sdcard/ui.xml || true'); return sh('cat /sdcard/ui.xml') };
// What another app on the phone gets when it looks up a name.
const lookup = name => /\(([\d.a-f:]+)\)/.exec(sh(`ping -c 1 -W 1 ${name} 2>&1 || true`))?.[1];
const blocked = name => ['0.0.0.0', '127.0.0.1', '::', '::1'].includes(lookup(name));

// Runs JavaScript in one of the app's web views.
async function run(url, code) {
  const pid = sh(`pidof ${id}`).trim();
  adb('forward', 'tcp:9222', 'localabstract:webview_devtools_remote_' + pid);
  const pages = await (await fetch('http://127.0.0.1:9222/json')).json();
  const page = pages.find(p => p.url.includes(url));
  if (!page) throw Error('no page ' + url + ' in ' + pages.map(p => p.url));
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = () => j(Error('no connection to the page')) });
  const reply = await new Promise(r => { ws.onmessage = e => r(JSON.parse(e.data));
    ws.send(JSON.stringify({id: 1, method: 'Runtime.evaluate', params: {expression: code, awaitPromise: true, returnByValue: true, userGesture: true}})) });
  ws.close();
  if (reply.result?.exceptionDetails) throw Error(JSON.stringify(reply.result.exceptionDetails));
  return reply.result.result.value;
}
const ui = code => run('index.html', code);
const press = text => ui(`[...document.querySelectorAll('button')].find(b => b.textContent === ${JSON.stringify(text)}).click()`);
const state = text => until(async () => await ui(`document.getElementById('state').textContent`) === text);

(async () => {
  const sdk = +sh('getprop ro.build.version.sdk');
  adb('install', '-r', apk);
  if (sdk >= 33) sh(`pm grant ${id} android.permission.POST_NOTIFICATIONS`);
  sh(`am start -W -n ${id}/.MainActivity`);
  check('starts with blocking off', await state('Blocking is off'));
  shot('1-off');
  check('ads load without Shh', !blocked('ad.doubleclick.net'), lookup('ad.doubleclick.net'));

  await press('Turn on');
  check('Android asks before the VPN starts', await until(() => /com\.android\.vpndialogs/.test(sh('dumpsys activity activities | grep -i resumed'))));
  shot('2-consent');
  // Its OK button is what a person taps; find it on the screen.
  const ok = await until(() => /text="OK"[^>]*bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"/i.exec(screen()), 6);
  if (ok) sh(`input tap ${(+ok[1] + +ok[3]) / 2} ${(+ok[2] + +ok[4]) / 2}`);
  check('blocking turns on', await state('Blocking ads'), await ui('document.body.innerText').catch(e => e.message));

  check('an ad server is blocked for other apps', await until(() => blocked('googleads.g.doubleclick.net'), 10), lookup('googleads.g.doubleclick.net'));
  check('normal sites still resolve', !!lookup('example.com') && !blocked('example.com'), lookup('example.com'));
  check('JioHotstar is left alone', !blocked('www.hotstar.com'), lookup('www.hotstar.com'));
  check('the block shows in the app', await until(() => ui(`document.getElementById('log').textContent.includes('googleads.g.doubleclick.net')`)));
  shot('3-on');

  await ui(`window.updated = user('update'); 0`);
  check('lists download', await ui('window.updated') && await ui('!!last.listsUpdated && last.rules > 200000'), await ui('JSON.stringify([last.listError, last.rules, last.listsUpdated])'));
  await ui(`user('rule', 'example.org', 'block')`);
  check('own rule blocks', blocked('example.org'), lookup('example.org'));
  await ui(`user('rule', 'pagead2.googlesyndication.com', 'allow')`);
  check('own rule allows', !blocked('pagead2.googlesyndication.com'));
  await press('Pause 5 min');
  check('pause lets ads through', await state('Blocking is paused') && !blocked('securepubads.g.doubleclick.net'), lookup('securepubads.g.doubleclick.net'));
  await press('Resume');
  check('resume blocks again', await state('Blocking ads') && blocked('adservice.google.com'), lookup('adservice.google.com'));

  adb('install', '-r', apk);
  // Android tells the app about its update when it gets to it, which took
  // between 1 and more than 20 seconds here.
  const t = Date.now(), up = await until(() => /tun\d/.test(sh('ip addr show')), 180);
  check('blocking comes back after an update', up && await until(() => blocked('stats.g.doubleclick.net'), 10), lookup('stats.g.doubleclick.net') + sh('logcat -d | grep -iE "shh|vpn" | tail -40; true'));
  const net = () => sh('ping -c 1 -W 2 example.com 2>&1; ping -c 1 -W 2 1.1.1.1 2>&1; ip addr show | grep "inet "; ip route show table all | grep -E "default|198.18"; dumpsys connectivity | grep -E "NetworkAgentInfo|Active default" | cut -c1-400; logcat -d | grep -iE "shh|NetworkMonitor|ConnectivityService" | tail -60; true');
  check('normal sites resolve after an update', await until(() => lookup('example.net'), 10), net());
  console.log('TIME ', Math.round((Date.now() - t) / 1000) + 's');

  sh(`am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT 'Me at the zoo https://youtu.be/jNQXAC9IVRw?si=x' -n ${id}/.YouTubeActivity`);
  if (sdk < 33) { // this emulator's web viewer is from 2019
    check('an old web viewer gets an explanation', await until(() => /too old/.test(screen()), 10), screen());
  } else {
    const yt = code => run('youtube.com', code);
    check('a shared video opens', await until(() => yt(`document.readyState === 'complete' && location.href.includes('jNQXAC9IVRw')`), 60), net());
    check('ads are cut from YouTube data', await yt(`(() => { const p = JSON.parse('{"adPlacements":[1],"adSlots":[1],"videoDetails":{"title":"x"}}'); return !p.adPlacements && !p.adSlots && p.videoDetails.title === 'x' })()`));
    check('ad tiles are hidden', await yt(`(() => { const e = document.body.appendChild(document.createElement('ad-slot-renderer')); const d = getComputedStyle(e).display; e.remove(); return d === 'none' })()`));
    check("YouTube can't reach the app", await yt('typeof window.shhApp') === 'undefined' && (console.log('NOTE  window.android on YouTube is', await yt('String(window.android) + " " + typeof window.android?.act')), true));
    await sleep(10000);
    console.log('LIVE ', await yt(`(() => { const p = window.ytInitialPlayerResponse, v = document.querySelector('video');
      return JSON.stringify({title: document.title, status: p?.playabilityStatus?.status, reason: p?.playabilityStatus?.reason, ads: ['adPlacements', 'adSlots', 'playerAds'].filter(k => p && k in p), time: v?.currentTime, adShowing: !!document.querySelector('.ad-showing')}) })()`));
  }
  shot('4-youtube');

  sh('input keyevent KEYCODE_HOME');
  sh(`am start -W -n ${id}/.MainActivity`);
  await state('Blocking ads');
  await press('Turn off');
  check('blocking turns off', await state('Blocking is off') && await until(() => !blocked('www.googleadservices.com'), 10), lookup('www.googleadservices.com'));
const log = adb('logcat', '-d');
  check('no crashes', !/FATAL EXCEPTION[^\n]*\n[^\n]*shh\.adblocker|>>> shh\.adblocker <<<| (panic|fatal error): /.test(log), log.split('\n').filter(l => /AndroidRuntime|DEBUG|Go /.test(l)).join('\n').slice(-3000));
})().catch(e => { console.error(e); failed++ }).finally(() => {
  try { shot('5-end'); console.log(adb('logcat', '-d', '-s', 'Shh:*').slice(-3000)); if (failed) console.log(adb('logcat', '-b', 'crash', '-d').slice(-8000), sh('logcat -d | grep -iE "watchdog|system_server|zygote|lowmemory|died|>>> " | tail -40 || true')) } catch {}
  console.log(failed ? failed + ' checks failed' : 'All checks passed');
  process.exit(failed ? 1 : 0);
});
