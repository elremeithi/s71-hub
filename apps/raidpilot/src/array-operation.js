'use strict';

// Unraid's parityCheckStatus can be idle for operations started in the native
// GUI. Driver counters (the narrow, read-only vars query) take precedence.
// mdResyncAction can persist after completion, so an action alone is not proof.
const number = (v) => v != null && /^\d+(?:\.\d+)?$/.test(String(v)) && Number.isFinite(Number(v)) ? Number(v) : null;
function arrayOperation(vars = {}, parity = {}, prev, now = Date.now(), arrayDisks = []) {
  const active = number(vars.mdResync), pos = number(vars.mdResyncPos), nativeSize = number(vars.mdResyncSize);
  const action = String(vars.mdResyncAction || '').trim().toLowerCase();
  const match = /^(recon|check|clear)(?:\s+([dpq0-9\s]+))?$/.exec(action);
  const targets = match?.[2]?.trim().split(/\s+/) || [];
  const disks = [...new Set(targets.filter(x => /^d[1-9]\d{0,2}$/.test(x)).map(x => 'disk' + x.slice(1)))];
  const hasParity = targets.some(x => x === 'p' || x === 'q');
  // mdResyncSize is GraphQL Int in some API versions, and can overflow at
  // multi-TB capacities; an identified data target's size is an estimate.
  const targetSize = match?.[1] === 'recon' && disks.length === 1 && !hasParity
    ? number(arrayDisks.find(d => d.name === disks[0])?.size) : null;
  const size = nativeSize > 0 ? nativeSize : targetSize;
  const estimated = !(nativeSize > 0) && targetSize > 0;
  // Nonzero position below total identifies a paused native operation.
  const incomplete = pos != null && size != null && pos > 0 && pos < size;
  const nativeActive = active != null && active > 0;
  const nativePaused = active === 0 && incomplete && !!match;
  const nativeIdle = active === 0 && !nativePaused;
  if (!nativeActive && !nativePaused && (nativeIdle || !(parity?.running || parity?.paused))) return null;
  // With no driver counters, the GraphQL fallback can describe a parity check,
  // but never promote a stale recon action to a verified rebuild.
  const op = nativeActive || nativePaused ? match?.[1] : 'check';
  const kind = op === 'recon' ? (disks.length && hasParity ? 'rebuild-sync' : disks.length ? 'rebuild' : hasParity ? 'parity-sync' : 'reconstruct')
    : op === 'check' ? 'parity-check' : op === 'clear' ? 'clear' : 'array-operation';
  const paused = nativePaused || (!nativeActive && !!parity?.paused);
  const progress = (nativeActive || nativePaused) && pos != null && size > 0 && pos <= size ? pos * 100 / size
    : kind === 'parity-check' && (parity?.running || parity?.paused) && number(parity?.progress) <= 100 ? number(parity?.progress) : null;
  const signature = kind + ':' + targets.join(' ') + ':' + size;
  const elapsed = prev && (now - prev.at) / 1000;
  const speed = nativeActive && !paused && pos != null && prev?.signature === signature && !prev.paused &&
    prev.pos != null && elapsed >= 1 && elapsed <= 120 && pos > prev.pos ? (pos - prev.pos) * 1024 / elapsed : null;
  const eta = speed > 0 && size > pos && pos != null ? (size - pos) * 1024 / speed : null;
  return {
    sample: { signature, pos, at: now, paused },
    view: { kind, disks: nativeActive || nativePaused ? disks : [], paused, progress, estimated: (nativeActive || nativePaused) && estimated, speed, eta, correcting: kind === 'parity-check' &&
      (vars.mdResyncCorr === '1' || vars.mdResyncCorr === 1 || !!parity?.correcting) },
  };
}
module.exports = { arrayOperation };
