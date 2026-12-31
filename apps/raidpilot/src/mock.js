'use strict';
// Demo mode (MOCK=1): a fake Unraid API that answers Dashboard's named
// GraphQL operations with plausible data and keeps a little state.

const { FEATURES } = require('./unraid');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const rnd = (a, b) => a + Math.random() * (b - a);
const pid = (s) => 'a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8e9f0a1b2:' + s;
const icon = (n) => `https://raw.githubusercontent.com/linuxserver/docker-templates/master/linuxserver.io/img/${n}-logo.png`;

const containers = [
  ['plex', 'lscr.io/linuxserver/plex:latest', 'RUNNING', false, 32400],
  ['sonarr', 'lscr.io/linuxserver/sonarr:latest', 'RUNNING', true, 8989],
  ['radarr', 'lscr.io/linuxserver/radarr:latest', 'RUNNING', false, 7878],
  ['qbittorrent', 'lscr.io/linuxserver/qbittorrent:latest', 'RUNNING', true, 8080],
  ['nginx-proxy-manager', 'jlesage/nginx-proxy-manager:latest', 'RUNNING', false, 7818],
  ['home-assistant', 'ghcr.io/home-assistant/home-assistant:stable', 'RUNNING', false, 8123],
  ['vaultwarden', 'vaultwarden/server:latest', 'EXITED', false, 80],
  ['immich', 'ghcr.io/imagegenius/immich:latest', 'RUNNING', null, 8081],
  ['mariadb', 'lscr.io/linuxserver/mariadb:latest', 'PAUSED', false, null],
].map(([name, image, state, upd, port], i) => ({
  id: pid(name.padEnd(12, '0')), names: ['/' + name], image, state, isUpdateAvailable: upd,
  status: state === 'RUNNING' ? 'Up 3 days' : state === 'PAUSED' ? 'Up 3 days (Paused)' : 'Exited (0) 2 hours ago',
  created: 1764500000 - i * 86400, autoStart: i < 6, autoStartOrder: i, autoStartWait: 0,
  iconUrl: icon(name), webUiUrl: port ? `http://192.168.1.10:${port}/` : null,
  projectUrl: null, supportUrl: null, templatePath: `/boot/config/plugins/dockerMan/templates-user/my-${name}.xml`,
  isRebuildReady: false, isOrphaned: false,
  ports: port ? [{ privatePort: port, publicPort: port, type: 'TCP' }] : [], lanIpPorts: port ? [`192.168.1.10:${port}`] : [],
  hostConfig: { networkMode: i === 5 ? 'host' : 'bridge' },
}));

const vms = [
  { id: pid('vm-win11'), name: 'Windows 11', state: 'RUNNING' },
  { id: pid('vm-ubuntu'), name: 'Ubuntu Server', state: 'SHUTOFF' },
  { id: pid('vm-haos'), name: 'HAOS', state: 'PAUSED' },
];

let arrayState = 'STARTED';
let parity = { status: 'COMPLETED', progress: 0, running: false, paused: false, correcting: false };

const TB = 1e9; // kilobytes in a TB
const disk = (idx, name, device, type, temp, sizeKB, usedKB, fsType, rot = true) => ({
  id: pid('disk-' + name), idx, name, device, size: sizeKB, status: 'DISK_OK', rotational: rot, temp, numErrors: 0,
  fsSize: usedKB == null ? null : sizeKB, fsUsed: usedKB, fsFree: usedKB == null ? null : sizeKB - usedKB,
  type, fsType, color: temp == null ? 'GREEN_BLINK' : 'GREEN_ON', isSpinning: temp != null, warning: 45, critical: 55, transport: rot ? 'ata' : 'nvme',
});
const mockStart = Date.now();
const arrayDisks = {
  parities: [disk(0, 'parity', 'sdb', 'PARITY', 36, 18 * TB, null, null)],
  disks: [
    disk(1, 'disk1', 'sdc', 'DATA', 34, 14 * TB, 9.84 * TB, 'xfs'),
    disk(2, 'disk2', 'sdd', 'DATA', null, 14 * TB, 12.01 * TB, 'xfs'),
    disk(3, 'disk3', 'sde', 'DATA', 51, 18 * TB, 4.1 * TB, 'xfs'),
  ],
  caches: [disk(30, 'cache', 'nvme0n1', 'CACHE', 41, 1 * TB, 0.41 * TB, 'btrfs', false)],
  boot: disk(54, 'flash', 'sda', 'FLASH', null, 31266816, 1239040, 'vfat'),
};

const notifications = [
  { id: pid('n1'), title: 'Unraid Parity check', subject: 'Notice [TOWER] - Parity check finished (0 errors)', description: 'Duration: 14 hours, 2 minutes. Average speed: 158.4 MB/s', importance: 'INFO', link: null, type: 'UNREAD', timestamp: '2026-12-07T14:02:00Z', formattedTimestamp: 'Dec 7, 2:02 PM' },
  { id: pid('n2'), title: 'Docker Auto Update', subject: 'Docker updates available', description: 'sonarr, qbittorrent', importance: 'WARNING', link: '/Docker', type: 'UNREAD', timestamp: '2026-12-08T03:00:00Z', formattedTimestamp: 'Dec 8, 3:00 AM' },
  { id: pid('n3'), title: 'Unraid Disk 3 temperature', subject: 'Warning [TOWER] - Disk 3 is hot (51 C)', description: 'WDC_WD180EDGZ (sde)', importance: 'ALERT', link: null, type: 'UNREAD', timestamp: '2026-12-08T05:12:00Z', formattedTimestamp: 'Dec 8, 5:12 AM' },
];
const archived = [];

function find(list, id) {
  const x = list.find((c) => c.id === id);
  if (!x) throw Object.assign(new Error('Not found'), { status: 404 });
  return x;
}
function counts(list) {
  const c = { info: 0, warning: 0, alert: 0, total: list.length };
  for (const n of list) c[n.importance.toLowerCase()]++;
  return c;
}

const handlers = {
  Info: () => ({ info: { os: { hostname: 'Tower', uptime: new Date(Date.now() - 12.3 * 86400e3).toISOString(), kernel: '6.12.54-Unraid' }, cpu: { brand: 'AMD Ryzen 9 5950X', cores: 16, threads: 32 }, versions: { core: { unraid: '7.2.2', api: '4.36.0' } }, system: { manufacturer: 'ASUS', model: 'ProArt X570-CREATOR WIFI' } } }),
  Metrics: () => ({ metrics: {
    cpu: { percentTotal: rnd(4, 35), cpus: Array.from({ length: 32 }, () => ({ percentTotal: rnd(0, 70) })) },
    memory: { total: 68719476736, used: rnd(28, 36) * 2 ** 30, available: 30 * 2 ** 30, percentTotal: rnd(42, 52), swapTotal: 0, swapUsed: 0 },
    network: [{ name: 'eth0', operstate: 'up', rxSec: rnd(1e5, 9e7), txSec: rnd(1e5, 2e7) }, { name: 'br0', operstate: 'up', rxSec: rnd(1e4, 1e6), txSec: rnd(1e4, 1e6) }],
  } }),
  Temps: () => ({ metrics: { temperature: { summary: { average: 42 }, sensors: [
    { name: 'CPU (Tctl)', type: 'CPU_PACKAGE', location: 'k10temp', current: { value: rnd(45, 60), status: 'NORMAL' }, warning: 80, critical: 90 },
    { name: 'Motherboard', type: 'MOTHERBOARD', location: 'nct6798', current: { value: 33, status: 'NORMAL' }, warning: 60, critical: 75 },
    { name: 'NVMe cache', type: 'NVME', location: 'nvme0', current: { value: 41, status: 'NORMAL' }, warning: 70, critical: 80 },
  ] } } }),
  ArraySummary: () => ({ array: { state: arrayState, capacity: { kilobytes: { total: String(46 * TB), used: String(25.95 * TB), free: String(20.05 * TB) } }, parityCheckStatus: paritySnapshot() } }),
  ArrayDetail: () => ({ array: { state: arrayState, capacity: { kilobytes: { total: String(46 * TB), used: String(25.95 * TB), free: String(20.05 * TB) }, disks: { total: '4', used: '4', free: '24' } }, parityCheckStatus: paritySnapshot(), ...arrayDisks } }),
  Activity: () => {
    const t = (Date.now() - mockStart) / 1000, busy = parity.running && !parity.paused;
    const io = (d, r, w) => ({ name: d.name, device: d.device, size: d.size, isSpinning: true, numReads: String(Math.floor(t * (busy ? 1400 : r))), numWrites: String(Math.floor(t * w)) });
    return {
      array: {
        parityCheckStatus: paritySnapshot(),
        parities: arrayDisks.parities.map((d) => io(d, 2, 9)),
        disks: arrayDisks.disks.map((d, i) => io(d, [40, 3, 0][i], [12, 0, 0][i])),
        caches: arrayDisks.caches.map((d) => io(d, 260, 410)),
      },
      metrics: handlers.Metrics().metrics,
    };
  },
  ActivityVars: () => ({ vars: { shareMoverActive: false, mdResyncAction: 'check P', fsProgress: '' } }),
  ActivitySync: () => ({ vars: { mdResync: parity.running && !parity.paused ? 1 : 0,
    mdResyncPos: parity.running || parity.paused ? String(Math.round((paritySnapshot().progress || 0) * 180000000)) : '0',
    mdResyncSize: 18000000000, mdResyncAction: 'check P', mdResyncCorr: parity.correcting ? '1' : '0' } }),
  Counts: () => ({ docker: { containers: containers.map(({ id, names, state, isUpdateAvailable }) => ({ id, names, state, isUpdateAvailable })) } }),
  VmCounts: () => ({ vms: { domains: vms.map(({ id, state }) => ({ id, state })) } }),
  NotifyCounts: () => ({ notifications: { overview: { unread: counts(notifications) } } }),
  Ups: () => ({ upsDevices: [{ id: 'ups', name: 'APC Back-UPS', model: 'BR1500MS2', status: 'Online', battery: { chargeLevel: 100, estimatedRuntime: 2460, health: 'Good' }, power: { loadPercentage: 23, currentPower: 207 } }] }),

  Containers: () => ({ docker: { containers } }),
  ContainerLogs: ({ id, tail }) => {
    const c = find(containers, id);
    const n = Math.min(tail || 200, 200);
    return { docker: { logs: { lines: Array.from({ length: n }, (_, i) => ({ timestamp: new Date(Date.now() - (n - i) * 15000).toISOString(), message: `[${c.names[0].slice(1)}] ${['INFO', 'INFO', 'DEBUG', 'WARN'][i % 4]} worker heartbeat ${i}` })) } } };
  },
  DockerStart: async ({ id }) => { await sleep(500); const c = find(containers, id); c.state = 'RUNNING'; c.status = 'Up 1 second'; return { docker: { start: c } }; },
  DockerStop: async ({ id }) => { await sleep(800); const c = find(containers, id); c.state = 'EXITED'; c.status = 'Exited (0) 1 second ago'; return { docker: { stop: c } }; },
  DockerRestart: async ({ id }) => { await sleep(900); const c = find(containers, id); c.state = 'RUNNING'; c.status = 'Up 1 second'; return { docker: { restart: c } }; },
  DockerPause: async ({ id }) => { await sleep(300); const c = find(containers, id); c.state = 'PAUSED'; c.status = 'Up (Paused)'; return { docker: { pause: c } }; },
  DockerUnpause: async ({ id }) => { await sleep(300); const c = find(containers, id); c.state = 'RUNNING'; c.status = 'Up'; return { docker: { unpause: c } }; },
  DockerUpdate: async ({ id }) => {
    const c = find(containers, id);
    await sleep(2500 + Math.random() * 2000);
    c.isUpdateAvailable = false; c.state = 'RUNNING'; c.status = 'Up 2 seconds';
    return { docker: { updateContainer: c } };
  },
  DockerRemove: async ({ id }) => { const i = containers.findIndex((c) => c.id === id); if (i >= 0) containers.splice(i, 1); return { docker: { removeContainer: true } }; },
  DockerAutostart: ({ entries }) => {
    for (const e of entries) { const c = containers.find((x) => x.id === e.id); if (c) c.autoStart = e.autoStart; }
    return { docker: { updateAutostartConfiguration: true } };
  },
  RefreshDigests: async () => { await sleep(1500); return { refreshDockerDigests: true }; },

  Vms: () => ({ vms: { domains: vms } }),
  VmStart: async ({ id }) => { await sleep(600); find(vms, id).state = 'RUNNING'; return { vm: { start: true } }; },
  VmStop: async ({ id }) => { await sleep(900); find(vms, id).state = 'SHUTOFF'; return { vm: { stop: true } }; },
  VmPause: async ({ id }) => { find(vms, id).state = 'PAUSED'; return { vm: { pause: true } }; },
  VmResume: async ({ id }) => { find(vms, id).state = 'RUNNING'; return { vm: { resume: true } }; },
  VmForceStop: async ({ id }) => { find(vms, id).state = 'SHUTOFF'; return { vm: { forceStop: true } }; },
  VmReboot: async ({ id }) => { await sleep(900); find(vms, id).state = 'RUNNING'; return { vm: { reboot: true } }; },
  VmReset: async ({ id }) => { find(vms, id).state = 'RUNNING'; return { vm: { reset: true } }; },

  Disks: () => ({ disks: [...arrayDisks.parities, ...arrayDisks.disks, ...arrayDisks.caches].map((d) => ({
    id: pid('pd-' + d.device), device: '/dev/' + d.device, name: d.rotational ? 'WDC WD180EDGZ-11B2DA0' : 'Samsung SSD 980 PRO 1TB', vendor: d.rotational ? 'Western Digital' : 'Samsung',
    size: d.size * 1024, serialNum: 'SN' + d.device.toUpperCase() + '0042', firmwareRevision: '85.00A85', interfaceType: d.rotational ? 'SATA' : 'PCIE', smartStatus: 'OK', temperature: d.temp, isSpinning: d.isSpinning,
  })) }),
  ParityHistory: () => ({ parityHistory: [
    { date: '2026-12-01T03:00:00Z', duration: 50531, speed: '158.4 MB/s', status: 'COMPLETED', errors: 0, correcting: false },
    { date: '2026-11-01T03:00:00Z', duration: 51122, speed: '156.6 MB/s', status: 'COMPLETED', errors: 0, correcting: false },
    { date: '2026-10-01T03:00:00Z', duration: 9120, speed: '147.0 MB/s', status: 'CANCELLED', errors: 0, correcting: false },
  ] }),
  ArrayStart: async () => { await sleep(1500); arrayState = 'STARTED'; return { array: { setState: { state: arrayState } } }; },
  ArrayStop: async () => { await sleep(1500); arrayState = 'STOPPED'; parity = { ...parity, running: false, paused: false, status: 'CANCELLED' }; return { array: { setState: { state: arrayState } } }; },
  ParityStart: ({ correct }) => { parity = { status: 'RUNNING', progress: 0, running: true, paused: false, correcting: correct, started: Date.now() }; return { parityCheck: { start: {} } }; },
  ParityPause: () => { parity.paused = true; parity.status = 'PAUSED'; return { parityCheck: { pause: {} } }; },
  ParityResume: () => { parity.paused = false; parity.status = 'RUNNING'; return { parityCheck: { resume: {} } }; },
  ParityCancel: () => { parity = { ...parity, running: false, paused: false, status: 'CANCELLED' }; return { parityCheck: { cancel: {} } }; },

  Shares: () => ({ shares: [
    ['appdata', 'Application data', true], ['media', 'Movies, TV and music', true], ['backups', 'Machine backups', false], ['isos', 'Install images', true], ['system', 'docker.img and libvirt', true],
  ].map(([name, comment, cache], i) => ({ id: pid('share-' + name), name, comment, free: String(20.05 * TB), used: String([0.18, 21.3, 3.2, 0.06, 0.1][i] * TB), size: null, cache, include: [], exclude: [], allocator: 'highwater', splitLevel: '', color: 'green-on', luksStatus: '0' })) }),

  Notifications: ({ type }) => ({ notifications: { overview: { unread: counts(notifications), archive: { total: archived.length } }, list: type === 'ARCHIVE' ? archived : notifications } }),
  NotifyArchive: ({ id }) => { const i = notifications.findIndex((n) => n.id === id); if (i >= 0) archived.unshift({ ...notifications.splice(i, 1)[0], type: 'ARCHIVE' }); return { archiveNotification: { id } }; },
  NotifyArchiveAll: () => { archived.unshift(...notifications.splice(0).map((n) => ({ ...n, type: 'ARCHIVE' }))); return { archiveAll: { unread: { total: 0 } } }; },
  NotifyDelete: ({ id }) => { for (const l of [notifications, archived]) { const i = l.findIndex((n) => n.id === id); if (i >= 0) l.splice(i, 1); } return { deleteNotification: { unread: { total: notifications.length } } }; },
  NotifyDeleteArchived: () => { archived.length = 0; return { deleteArchivedNotifications: { archive: { total: 0 } } }; },
  NotifyCreate: ({ input }) => { const n = { id: pid('n' + Date.now()), ...input, type: 'UNREAD', timestamp: new Date().toISOString(), formattedTimestamp: 'just now' }; notifications.unshift(n); return { createNotification: { id: n.id } }; },

  Plugins: () => ({ installedUnraidPlugins: ['community.applications.plg', 'unassigned.devices.plg', 'user.scripts.plg', 'dynamix.system.temp.plg', 'unraid.api.plg', 'appdata.backup.plg'], plugins: [{ name: 'unraid-api-plugin-connect', version: '4.36.0' }] }),
  LogFiles: () => ({ logFiles: [['syslog', 4211873], ['dmesg', 98211], ['docker.log', 120443], ['libvirt/libvirtd.log', 33120], ['nginx/error.log', 2210]].map(([n, s]) => ({ name: n.split('/').pop(), path: '/var/log/' + n, size: s, modifiedAt: new Date().toISOString() })) }),
  LogFile: ({ path, lines }) => ({ logFile: { path, totalLines: 48211, content: Array.from({ length: Math.min(lines || 300, 300) }, (_, i) => `Dec  8 0${i % 10}:${String(i % 60).padStart(2, '0')}:11 Tower ${['kernel', 'emhttpd', 'docker', 'nginx'][i % 4]}: ${path.split('/').pop()} sample line ${i}`).join('\n') } }),
  Probe: () => ({ online: true }),
  ApiKeys: () => ({ apiKeys: [
    { id: pid('key1'), name: 'Hub viewer', description: 'Shows the dashboard', roles: ['VIEWER'], createdAt: '2026-11-02T10:00:00Z', permissions: [] },
    { id: pid('key2'), name: 'Hub changes', description: '', roles: [], createdAt: '2026-11-02T10:05:00Z', permissions: [{ resource: 'DOCKER', actions: ['READ_ANY', 'UPDATE_ANY', 'DELETE_ANY'] }, { resource: 'ARRAY', actions: ['UPDATE_ANY'] }] },
    { id: pid('key3'), name: 'Old key', description: 'Made in 2025', roles: ['ADMIN'], createdAt: '2025-02-11T09:00:00Z', permissions: [] },
  ] }),
  PluginInstall: ({ url }) => { install = { url, at: Date.now() }; return { unraidPlugins: { installPlugin: { id: 'demo-install', ...installState() } } }; },
  PluginProgress: () => ({ pluginInstallOperation: install && installState() }),
  Ssh: () => ({ vars: { ...ssh, port: 80, portssl: 443, useTelnet: false, porttelnet: 23 } }),
  SshSet: async ({ enabled, port }) => { await sleep(800); ssh = { useSsh: enabled, portssh: port }; return { updateSshSettings: ssh }; },
  UpsConfig: () => ({ upsConfiguration: ups }),
  UpsSet: async ({ config }) => { await sleep(500); for (const [k, v] of Object.entries(config)) ups[k] = typeof v === 'string' && !['device', 'customUpsCable'].includes(k) ? v.toLowerCase() : v; return { configureUps: true }; },
  Folders: () => ({ docker: { organizer: { views: [{ id: 'default', rootId: 'root', flatEntries: flatFolders() }] } } }),
  FolderCreate: ({ name, items }) => { tree[name] = { name, children: [] }; tree.root.children.push(name); (items || []).forEach((id, i) => moveEntry(id, name, i)); return { createDockerFolderWithItems: { version: 1 } }; },
  FolderRename: ({ id, name }) => { tree[id].name = name; return { renameDockerFolder: { version: 1 } }; },
  FolderRemove: ({ id }) => { for (const f of Object.values(tree)) f.children = f.children.filter((x) => x !== id); delete tree[id]; return { deleteDockerEntries: { version: 1 } }; },
  FolderMove: ({ id, to, position }) => { moveEntry(id, to, position); return { moveDockerItemsToPosition: { version: 1 } }; },
  Server: () => ({ vars: { name: 'Tower', version: '7.2.2', comment: 'Media server' }, server: { name: 'Tower', lanip: '192.168.1.10', localurl: 'http://192.168.1.10', remoteurl: '', status: 'ONLINE' } }),
  Ping: () => ({ online: true, info: { os: { hostname: 'Tower' }, versions: { core: { unraid: '7.2.2', api: '4.36.0' } } } }),
};

// Installing a plugin, SSH, the UPS and the container folders of the demo.
let install = null, ssh = { useSsh: true, portssh: 22 };
const ups = { service: 'enable', upsCable: 'usb', customUpsCable: null, upsType: 'usb', device: '', overrideUpsCapacity: null, batteryLevel: 10, minutes: 5, timeout: 0, killUps: 'no' };
function installState() {
  const name = install.url.split('/').pop(), n = Math.floor((Date.now() - install.at) / 700);
  const lines = [`plugin: installing: ${name}`, `plugin: downloading: ${name} ... done`, 'Verifying package files ... done', 'Installing package ... done', `plugin: ${name} installed`, 'Updating the list of plugins ... done'];
  return { status: n >= lines.length ? 'SUCCEEDED' : 'RUNNING', output: lines.slice(0, n) };
}
const tree = { root: { name: 'root', children: ['Media', '/nginx-proxy-manager'] }, Media: { name: 'Media', children: ['/plex', '/sonarr', '/radarr'] } };
function moveEntry(id, to, position) {
  for (const f of Object.values(tree)) f.children = f.children.filter((x) => x !== id);
  tree[to].children.splice(position, 0, id);
}
function flatFolders() {
  const all = containers.map((c) => c.names[0]), placed = new Set(Object.values(tree).flatMap((f) => f.children));
  tree.root.children.push(...all.filter((id) => !placed.has(id)));
  const walk = (id, parentId, depth, position) => (tree[id]
    ? [{ id, type: 'folder', name: tree[id].name, parentId, depth, position }, ...tree[id].children.flatMap((x, i) => walk(x, id, depth + 1, i))]
    : all.includes(id) ? [{ id, type: 'container', name: id, parentId, depth, position }] : []);
  return walk('root', null, 0, 0);
}

function paritySnapshot() {
  if (parity.running && !parity.paused) parity.progress = Math.min(99, Math.floor((Date.now() - parity.started) / 2000));
  return {
    status: parity.status, progress: parity.running ? parity.progress : 0, speed: parity.running && !parity.paused ? '171.2 MB/s' : null,
    errors: 0, running: parity.running, paused: parity.paused, correcting: parity.correcting,
    date: parity.running ? new Date(parity.started).toISOString() : '2026-12-01T03:00:00Z', duration: parity.running ? Math.floor((Date.now() - parity.started) / 1000) : 50531,
  };
}

class MockClient {
  constructor(server) { this.server = server; }
  async request(op, vars = {}) {
    await sleep(60 + Math.random() * 120);
    if (!handlers[op]) throw Object.assign(new Error(`Demo has no ${op}`), { status: 500 });
    return JSON.parse(JSON.stringify(await handlers[op](vars)));
  }
  async features() { return Object.fromEntries(Object.keys(FEATURES).map((k) => [k, true])); }
  async subscribeFor() {
    await sleep(800);
    return containers.filter((c) => c.state === 'RUNNING').map((c) => ({ dockerContainerStats: {
      id: c.id, cpuPercent: rnd(0, 14), memUsage: `${Math.round(rnd(80, 2400))}MiB / 64GiB`, memPercent: rnd(0.1, 4), netIO: `${Math.round(rnd(1, 900))}MB / ${Math.round(rnd(1, 300))}MB`, blockIO: `${Math.round(rnd(1, 9))}GB / ${Math.round(rnd(1, 900))}MB`,
    } }));
  }
}

module.exports = { MockClient };
