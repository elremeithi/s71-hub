// Keeps the browser in the S71-Fastmail container on Fastmail, and makes it feel like one app:
//  - a page that isn't Fastmail's never loads here. Its address goes to the browser that shows
//    this one, through a small program of the container (gate/link.go);
//  - what Fastmail opens (a message, writing, a print view) gets a window of its own, as there are
//    no tabs to see;
//  - the mail comes back by itself after a failed load or a crash;
//  - a saved file is announced, as the usual downloads button isn't there either;
//  - it says when the cursor is in a text field, for a tablet's keyboard.
'use strict';

const HOME = 'https://app.fastmail.com/';
// Fastmail's pages. A subset of what the container can reach at all (gate/out.go).
const PAGES = ['fastmail.com', 'fastmailusercontent.com', 'fastmailcdn.com'];
const isOurs = (link) => {
  const u = new URL(link);
  return /^(https?|wss?):$/.test(u.protocol) && PAGES.some((p) => u.hostname.endsWith('.' + p));
};

// ---- links to other sites
let port = null;
function pass(link) {
  if (!port) {
    port = browser.runtime.connectNative('s71.links');
    port.onMessage.addListener((m) => { if (m.error) console.error('link:', m.error); });
    port.onDisconnect.addListener(() => { port = null; });
  }
  port.postMessage({ open: link });
}

// A page that sends itself elsewhere again and again mustn't open window after window.
let recent = [];
function tooMany(link) {
  const now = Date.now();
  recent = recent.filter((r) => now - r.at < 10000);
  if (recent.length >= 10 || recent.some((r) => r.link === link && now - r.at < 1500)) return true;
  recent.push({ link, at: now });
  return false;
}

const waiting = new Map(); // tabs that were just opened and show nothing yet: tab -> timer

browser.webRequest.onBeforeRequest.addListener((d) => {
  if (isOurs(d.url)) return {};
  if (d.method === 'GET' && !tooMany(d.url)) pass(d.url); // what a form sends isn't a link
  browser.tabs.get(d.tabId).then((t) => {
    if (/^about:(blank|newtab|home)$/.test(t.url) || waiting.has(t.id)) browser.tabs.remove(t.id); // opened only for this link
  }).catch(() => {});
  return { cancel: true };
}, { urls: ['http://*/*', 'https://*/*'], types: ['main_frame'] }, ['blocking']);

// ---- windows instead of tabs. A new tab opens behind the one in view (loadDivertedInBackground in
// s71.cfg), so a link to another site is gone before anything of it shows.
function apart(id) {
  if (!waiting.has(id)) return;
  forget(id);
  browser.tabs.get(id).then((t) => browser.tabs.query({ windowId: t.windowId }))
    .then((all) => (all.length > 1 ? browser.windows.create({ tabId: id }) : null)).catch(() => {});
}
function forget(id) { clearTimeout(waiting.get(id)); waiting.delete(id); }

// Some are never sent anywhere: a print view is written into an empty one, and some links lead to
// nothing (javascript:). Those get their window once something is in them, or go away.
async function look(id, times) {
  const filled = await browser.tabs.executeScript(id, { code: '!!document.body && document.body.childNodes.length > 0', matchAboutBlank: true }).catch(() => [false]);
  if (!waiting.has(id)) return;
  if (filled[0]) apart(id);
  else if (times > 0) waiting.set(id, setTimeout(look, 500, id, times - 1));
  else { forget(id); browser.tabs.remove(id).catch(() => {}); }
}
browser.tabs.onCreated.addListener(async (t) => {
  if (t.openerTabId) { waiting.set(t.id, setTimeout(look, 500, t.id, 40)); return; }
  // An empty one from the keyboard (Ctrl+T) would only hide the mail.
  const all = await browser.tabs.query({ windowId: t.windowId });
  if (all.length > 1 && /^about:(newtab|home|blank|privatebrowsing)$/.test(t.url)) browser.tabs.remove(t.id).catch(() => {});
});
browser.tabs.onRemoved.addListener(forget);
browser.webNavigation.onCommitted.addListener((d) => { if (d.frameId === 0 && d.url !== 'about:blank') apart(d.tabId); });

// ---- the mail stays open. A failed load is tried again, sooner at first: the network may not be
// there yet when the server starts. So is a page whose process crashed; Firefox puts a page with
// this title in its place, and doesn't tell an extension in another way.
const CRASHED = 'Tab crash reporter';
const failed = new Map(); // tab -> how often in a row
function again(id, url) {
  const n = (failed.get(id) || 0) + 1;
  failed.set(id, n);
  setTimeout(() => { if (failed.get(id) === n) browser.tabs.update(id, { url }).catch(() => {}); }, Math.min(60, 2 ** n) * 1000);
}
browser.webNavigation.onErrorOccurred.addListener((d) => { if (d.frameId === 0 && isOurs(d.url)) again(d.tabId, d.url); });
browser.webNavigation.onCompleted.addListener((d) => { if (d.frameId === 0) failed.delete(d.tabId); });
browser.tabs.onRemoved.addListener((id) => failed.delete(id));
browser.tabs.onUpdated.addListener((id, c, t) => { if (c.title === CRASHED) again(id, t.url); });
browser.tabs.query({ title: CRASHED }).then((all) => all.forEach((t) => again(t.id, t.url))); // this extension went down with it

// ---- typing. A window's title starts with this mark while the cursor is in a text field in it. The
// page that shows the window takes it off again, and opens a tablet's keyboard (web/app.js).
const TYPING = '\u2063';
const typing = new Map(); // window -> the frames where the cursor is in a field
function mark(id, key, on) {
  const frames = typing.get(id) || new Set(), had = frames.size > 0;
  if (on) frames.add(key); else frames.delete(key);
  typing.set(id, frames);
  if (frames.size > 0 !== had) browser.windows.update(id, { titlePreface: frames.size > 0 ? TYPING : '' }).catch(() => {});
}
browser.runtime.onMessage.addListener((m, from) => { if (from.tab) mark(from.tab.windowId, from.tab.id + ':' + from.frameId, m.typing === true); });
browser.webNavigation.onCommitted.addListener((d) => {
  for (const [id, frames] of typing) for (const key of [...frames]) if (key === d.tabId + ':' + d.frameId || (d.frameId === 0 && key.startsWith(d.tabId + ':'))) mark(id, key, false);
});
browser.windows.onRemoved.addListener((id) => typing.delete(id));

// ---- saved files
browser.downloads.onChanged.addListener(async (d) => {
  if (d.state?.current !== 'complete') return;
  const [f] = await browser.downloads.search({ id: d.id });
  if (f) browser.notifications.create({ type: 'basic', title: 'Saved in Files', message: f.filename.split('/').pop() });
});
