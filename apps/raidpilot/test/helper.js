'use strict';
// Starts Dashboard itself (its own process and folder, a free port) the way RaidPilot does.
const { spawn } = require('child_process');
const fs = require('fs');
const net = require('net');
const os = require('os');
const path = require('path');

const SECRET = 'hub-secret-for-tests';

const freePort = () => new Promise((r) => { const s = net.createServer().listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => r(p)); }); });

// config: what's saved from before; env: the container settings.
async function startRaidPilot({ env = {}, config, dir = fs.mkdtempSync(path.join(os.tmpdir(), 'raidpilot-')) } = {}) {
  if (config) fs.writeFileSync(path.join(dir, 'config.json'), JSON.stringify(config));
  const port = await freePort();
  const clean = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^UNRAID_|^MOCK$|^ADMIN_PASSWORD$/.test(k)));
  const p = spawn(process.execPath, [path.join(__dirname, '..', 'src', 'server.js')], { env: { ...clean, NO_PROXY: '127.0.0.1', PORT: String(port), HOST: '127.0.0.1', DATA_DIR: dir, S71_HUB_SECRET: SECRET, ...env }, stdio: ['ignore', 'pipe', 'inherit'] });
  await new Promise((resolve, reject) => { p.stdout.once('data', resolve); p.once('exit', (c) => reject(new Error('Dashboard stopped: ' + c))); });
  const base = `http://127.0.0.1:${port}`;
  const rp = {
    base, dir,
    saved: () => JSON.parse(fs.readFileSync(path.join(dir, 'config.json'), 'utf8')),
    // asks as the hub does for a signed-in browser
    async call(method, p2, body, headers = {}) {
      const res = await fetch(base + p2, { method, headers: { 'X-S71-Hub': SECRET, 'X-Requested-With': 'raidpilot', 'Content-Type': 'application/json', ...headers }, body: body === undefined ? undefined : JSON.stringify(body) });
      const text = await res.text();
      return { status: res.status, text, json: JSON.parse(text) };
    },
    async stop(keep) {
      p.removeAllListeners('exit');
      await new Promise((r) => { p.once('exit', r); p.kill('SIGKILL'); });
      if (!keep) fs.rmSync(dir, { recursive: true, force: true });
    },
  };
  return rp;
}

module.exports = { startRaidPilot, SECRET };
