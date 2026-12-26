'use strict';
// Finding words the way people type them: without accents, with either kind of digits, and in Arabic
// whatever way the hamza, the tied t or the vowel signs were written. RaidPilot's own search does the
// same (hub/fold.go), so both find the same things.

const PLAIN = /^[\x00-\x7f]*$/;
const SAME = { '\u0671': '\u0627', '\u0649': '\u064a', '\u06cc': '\u064a', '\u0629': '\u0647', '\u06a9': '\u0643', 'ß': 'ss', 'æ': 'ae', 'œ': 'oe', 'ø': 'o', 'đ': 'd', 'ð': 'd', 'ł': 'l', 'ı': 'i', '’': "'", '‘': "'", '\u2010': '-', '\u2011': '-', '\u2013': '-', '\u2014': '-' };
/** A text in plain small letters. Its lines stay lines. */
function fold(s) {
  if (PLAIN.test(s)) return s.toLowerCase();
  return s.normalize('NFKD').replace(/[\p{Mn}\p{Cf}\u0640]/gu, '').toLowerCase()
    .replace(/[\u0660-\u0669\u06f0-\u06f9]/g, (c) => String(c.charCodeAt(0) & 15))
    .replace(/[\u0671\u0649\u06cc\u0629\u06a9ßæœøđðłı’‘\u2010\u2011\u2013\u2014]/g, (c) => SAME[c]);
}

const LETTER = /[\p{L}\p{N}]/u;
/** What was typed as words to find: [{ s, start }]. Every one of them has to be there. */
function wordsOf(q) {
  const out = [];
  const add = (s) => {
    s = s.replace(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu, '').replace(/\s+/g, ' ');
    if (!s || out.length === 12) return;
    // "and", "by", "for" and "the" are written against the Arabic word they belong to
    if (/^[\u0600-\u06ff]/.test(s)) out.push({ s: /^ال.{3}/u.test(s) ? s.slice(2) : s, start: false });
    else out.push({ s, start: true });
  };
  fold(String(q || '').slice(0, 400).replace(/[“”„«»]/g, '"')).split('"').forEach((part, i) => { if (i % 2) add(part); else part.split(/\s+/).forEach(add); });
  return out;
}
/** Where a word is in a folded text, or -1. */
function at(text, w) {
  for (let i = text.indexOf(w.s); i >= 0; i = text.indexOf(w.s, i + 1)) if (!w.start || i === 0 || !LETTER.test(text[i - 1])) return i;
  return -1;
}

/** Searches the messages, the newest first, and the notes of the encrypted store. */
function find(q, most, messages, notes) {
  const words = wordsOf(q), hits = [];
  let all = 0;
  if (!words.length) return { hits, all };
  const piece = (text) => { // a long text from a little before the first word
    if (text.length < 1200) return text;
    const low = fold(text), i = Math.min(...words.map((w) => at(low, w)).filter((n) => n >= 0));
    return Number.isFinite(i) ? text.slice(Math.max(0, i - 200), i + 1000) : text.slice(0, 400);
  };
  const has = (s) => { const low = fold(s); return words.every((w) => at(low, w) >= 0); };
  for (const n of [...notes].sort((a, b) => b.updated - a.updated)) {
    if (!has(`${n.title || ''}\n${n.body || ''}`)) continue;
    if (++all <= most) hits.push({ id: n.id, kind: 'note', title: n.title || (n.body || '').trim().split('\n', 1)[0].slice(0, 80) || 'Untitled', text: piece(n.body || ''), ts: n.updated, device: n.by || '' });
  }
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i];
    if (!has(m.file ? m.file.name : m.text || '')) continue;
    if (++all <= most) hits.push(m.file ? { id: m.id, kind: 'file', title: m.file.name, ts: m.ts, device: m.device } : { id: m.id, kind: 'text', text: piece(m.text), ts: m.ts, device: m.device });
  }
  return { hits, all };
}

module.exports = { fold, wordsOf, at, find };
