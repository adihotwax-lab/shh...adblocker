// Runs the add-on in a real Chromium against the real Shh control API.
//   node test/youtube.js          uses a stand-in for youtube.com
//   node test/youtube.js --live   also opens the real site
// Needs Go and Playwright.
const {chromium} = require('playwright');
const {spawn, execFileSync} = require('child_process');
const fs = require('fs'), os = require('os'), path = require('path');

const root = path.join(__dirname, '..'), work = fs.mkdtempSync(path.join(os.tmpdir(), 'shh-'));
const exe = path.join(work, 'shh'), data = path.join(work, 'data'), addon = path.join(data, 'youtube-addon');
const api = 'http://127.0.0.1:7447/api/';
let failed = 0;
const check = (what, ok, extra = '') => { console.log(ok ? 'PASS ' : 'FAIL ', what, ok ? '' : extra); if (!ok) failed++ };
const until = async f => { for (let i = 0; i < 60; i++) { try { const v = await f(); if (v) return v } catch {} await new Promise(r => setTimeout(r, 200)) } };
const post = (p, body) => fetch(api + p, {method: 'POST', headers: {'X-Shh': '1'}, body: JSON.stringify(body)});
const status = async () => (await fetch(api + 'status')).json();
const build = version => execFileSync('go', ['build', '-ldflags', '-X main.version=' + version, '-o', exe, '.'], {cwd: root});
let app;
const start = async () => { app = spawn(exe, ['run', '-data', data, '-listen', '127.0.0.1:0'], {stdio: 'ignore'}); if (!await until(status)) throw Error('Shh did not start') };
const stop = () => new Promise(r => { app.once('exit', r); app.kill() });

// 30 seconds of silence stands in for an ad's video file.
const rate = 8000, wav = Buffer.alloc(44 + rate * 30, 128);
wav.write('RIFF', 0); wav.writeUInt32LE(36 + rate * 30, 4); wav.write('WAVEfmt ', 8); wav.writeUInt32LE(16, 16);
wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22); wav.writeUInt32LE(rate, 24); wav.writeUInt32LE(rate, 28);
wav.writeUInt16LE(1, 32); wav.writeUInt16LE(8, 34); wav.write('data', 36); wav.writeUInt32LE(rate * 30, 40);

const video = {videoDetails: {title: 'Cats'}, streamingData: {formats: [1]}, adPlacements: [1], adSlots: [2], playerAds: [3]};
const page = `<!doctype html><title>watch</title><script>var ytInitialPlayerResponse = ${JSON.stringify(video)};</script>
<ytd-ad-slot-renderer id="tile">Sponsored</ytd-ad-slot-renderer><ytd-video-renderer id="normal">Cats</ytd-video-renderer>
<div id="movie_player" class="html5-video-player"><video src="data:audio/wav;base64,${wav.toString('base64')}" preload="auto"></video><button class="ytp-ad-skip-button-modern">Skip</button></div>
<script>document.querySelector('button').onclick = () => { window.skipped = true };</script>`;

const ads = o => JSON.stringify(o).match(/adPlacements|adSlots|playerAds|isAd":true/g);
async function probe(tab) {
  return tab.evaluate(async raw => {
    const xhr = await new Promise(r => { const x = new XMLHttpRequest(); x.open('POST', '/youtubei/v1/player'); x.responseType = 'json'; x.onload = () => r(x.response); x.send() });
    return {
      initial: window.ytInitialPlayerResponse, parse: JSON.parse(raw), wrapped: JSON.parse(`[{"page":"watch"},{"playerResponse":${raw}}]`),
      fetch: await (await fetch('/youtubei/v1/player')).json(), xhr,
      shorts: JSON.parse('{"entries":[{"command":{"reelWatchEndpoint":{"videoId":"a"}}},{"command":{"reelWatchEndpoint":{"adClientParams":{"isAd":true}}}}]}'),
      tile: getComputedStyle(document.getElementById('tile')).display, normal: getComputedStyle(document.getElementById('normal')).display,
    };
  }, JSON.stringify(video));
}

(async () => {
  build('0.0.1');
  await start();
  const ctx = await chromium.launchPersistentContext(path.join(work, 'profile'), {
    channel: 'chromium', headless: true, args: [`--disable-extensions-except=${addon}`, `--load-extension=${addon}`],
  });
  // Loading a folder needs developer mode, so users always have it on.
  const settings = await ctx.newPage();
  await settings.goto('chrome://extensions');
  await settings.evaluate(() => chrome.developerPrivate.updateProfileConfiguration({inDeveloperMode: true}));
  await settings.close();
  const fake = r => {
    const u = new URL(r.request().url());
    if (u.pathname.startsWith('/youtubei/')) return r.fulfill({json: video});
    return r.fulfill({contentType: 'text/html', body: page});
  };
  await ctx.route(/^https:\/\/www\.youtube(-nocookie)?\.com\//, fake);
  await ctx.route('https://blog.example/', r => r.fulfill({contentType: 'text/html', body: '<iframe src="https://www.youtube-nocookie.com/embed/x"></iframe>'}));

  check('add-on reports to Shh', await until(async () => (await status()).browsers.length === 1), JSON.stringify(await status()));
  const tab = await ctx.newPage();
  const errors = []; tab.on('pageerror', e => errors.push(e.message));
  const open = async () => { await tab.goto('https://www.youtube.com/watch?v=x'); return probe(tab) };
  const clean = r => !ads(r) && r.tile === 'none';

  const r = await until(async () => { const r = await open(); return clean(r) && r }) || await open();
  for (const k of ['initial', 'parse', 'wrapped', 'fetch', 'xhr', 'shorts']) check(`no ads in ${k}`, !ads(r[k]), JSON.stringify(r[k]));
  check('video data is intact', r.initial?.videoDetails?.title === 'Cats' && r.fetch.streamingData && r.xhr.streamingData);
  check('real Shorts are kept', r.shorts.entries.length === 1);
  check('sponsored tile hidden, normal video shown', r.tile === 'none' && r.normal !== 'none');

  await tab.waitForTimeout(1200);
  await tab.evaluate(() => document.getElementById('movie_player').classList.add('ad-showing'));
  check('an ad that slips through is muted and skipped', await until(() => tab.evaluate(() => { const v = document.querySelector('video'); return v.muted && v.currentTime >= v.duration - 0.3 && window.skipped })));
  await tab.evaluate(() => { document.querySelector('video').currentTime = 1; document.getElementById('movie_player').classList.remove('ad-showing') });
  await tab.waitForTimeout(600);
  check('sound returns and the video is left alone', await tab.evaluate(() => { const v = document.querySelector('video'); return !v.muted && v.currentTime < 2 }));

  const blog = await ctx.newPage(); await blog.goto('https://blog.example/');
  const frame = await until(() => blog.frames().find(f => f.url().includes('nocookie')));
  await frame.waitForLoadState();
  check('videos embedded in other sites are covered', !ads(await frame.evaluate(() => window.ytInitialPlayerResponse)));
  check('no script errors', !errors.length, errors.join());

  // The first load after a change tells the add-on; the next one shows it.
  await post('enabled', {enabled: false, minutes: 5});
  check('pausing Shh pauses the add-on', await until(async () => ads((await open()).initial)));
  await post('enabled', {enabled: true});
  check('turning Shh on resumes it', await until(async () => clean(await open())));
  await stop();
  await open();
  check('keeps blocking while Shh is down', clean(await open()));

  build('0.0.2');
  await start();
  const versionNow = () => JSON.parse(fs.readFileSync(path.join(addon, 'manifest.json'))).version;
  await open();
  check('add-on updates itself with Shh', versionNow() === '0.0.2' && await until(async () => {
    await open();
    const w = ctx.serviceWorkers().at(-1);
    return await w?.evaluate(() => chrome.runtime.getManifest().version) === '0.0.2';
  }));
  check('still blocking after the update', await until(async () => clean(await open())));

  if (process.argv.includes('--live')) {
    await ctx.unroute(/^https:\/\/www\.youtube(-nocookie)?\.com\//, fake);
    const live = await ctx.newPage(); const liveErrors = [];
    live.on('pageerror', e => liveErrors.push(e.message));
    await live.goto('https://www.youtube.com/watch?v=jNQXAC9IVRw', {waitUntil: 'domcontentloaded'});
    await live.waitForTimeout(12000);
    const s = await live.evaluate(() => { const v = document.querySelector('video'), p = window.ytInitialPlayerResponse;
      return {title: document.title, playability: p?.playabilityStatus?.status, reason: p?.playabilityStatus?.reason, adFields: ['adPlacements', 'adSlots', 'playerAds'].filter(k => p && k in p),
        rawHadAds: /"adPlacements"|"adSlots"/.test(document.documentElement.outerHTML), time: v?.currentTime, adShowing: !!document.querySelector('.ad-showing')} });
    console.log('LIVE ', JSON.stringify(s), 'errors:', JSON.stringify(liveErrors));
    await live.screenshot({path: path.join(root, 'dist', 'youtube-live.png')}).catch(() => {});
  }
  await ctx.close(); await stop();
  console.log(failed ? failed + ' checks failed' : 'All checks passed');
  process.exit(failed ? 1 : 0);
})().catch(e => { console.error(e); app?.kill(); process.exit(1) });
