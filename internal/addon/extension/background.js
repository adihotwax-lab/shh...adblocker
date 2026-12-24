// Follows the on/off state of the Shh app and applies the YouTube scripts.
const matches = ['https://*.youtube.com/*', 'https://*.youtube-nocookie.com/*'];
const common = {matches, allFrames: true, matchOriginAsFallback: true, runAt: 'document_start'};
const scripts = [
  // MAIN world: it has to change the page's own JSON before the player reads it.
  {...common, id: 'player', js: ['player.js'], world: 'MAIN'},
  {...common, id: 'page', css: ['page.css'], js: ['page.js']},
];

function browserName() {
  const brands = (navigator.userAgentData?.brands || []).map(b => b.brand);
  if (navigator.brave) return 'Brave';
  return ['Microsoft Edge', 'Opera', 'Vivaldi', 'Google Chrome'].find(b => brands.includes(b)) || 'Chromium';
}

async function setActive(active) {
  const ids = (await chrome.scripting.getRegisteredContentScripts()).map(s => s.id);
  if (active && ids.length !== scripts.length) {
    if (ids.length) await chrome.scripting.unregisterContentScripts({ids});
    await chrome.scripting.registerContentScripts(scripts);
  } else if (!active && ids.length) {
    await chrome.scripting.unregisterContentScripts({ids});
  }
}

async function sync() {
  const {version} = chrome.runtime.getManifest();
  let app;
  try {
    const r = await fetch('http://127.0.0.1:7447/api/addon', {
      method: 'POST', headers: {'X-Shh': '1'}, body: JSON.stringify({browser: browserName(), version}),
    });
    if (!r.ok) return;
    app = await r.json();
  } catch {
    return; // Shh is restarting; keep doing what we were doing
  }
  await setActive(app.active);
  // After a Shh update the files on disk are newer than what is running.
  if (app.version !== version) {
    const {reloadedFor} = await chrome.storage.local.get('reloadedFor');
    if (reloadedFor !== app.version) {
      await chrome.storage.local.set({reloadedFor: app.version});
      chrome.runtime.reload();
    }
  }
}

// One at a time, so two events can't register the same script twice.
let queue = Promise.resolve();
const run = f => (queue = queue.then(f).catch(e => console.warn('Shh:', e)));

chrome.runtime.onInstalled.addListener(() => run(async () => {
  // Drop scripts registered by an older version, whose options may differ.
  await setActive(false);
  await setActive(true);
  await sync();
}));
chrome.runtime.onStartup.addListener(() => run(sync));
chrome.alarms.onAlarm.addListener(() => run(sync));
chrome.tabs.onUpdated.addListener((_, info, tab) => {
  if (info.status === 'loading' && /^https:\/\/([\w-]+\.)*youtube\.com\//.test(tab.url || '')) run(sync);
});
chrome.alarms.create('sync', {periodInMinutes: 1});
