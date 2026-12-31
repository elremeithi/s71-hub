'use strict';
// Client for the official Unraid API (GraphQL), reached by URL + API key.
// Every operation Dashboard sends is defined here, by name.

const OPS = {
  // ---------- dashboard (split so one failing section does not blank the rest) ----------
  Info: `query Info {
    info { os { hostname uptime kernel } cpu { brand cores threads } versions { core { unraid api } } system { manufacturer model } }
  }`,
  Metrics: `query Metrics {
    metrics {
      cpu { percentTotal cpus { percentTotal } }
      memory { total used available percentTotal swapTotal swapUsed }
      network { name operstate rxSec txSec }
    }
  }`,
  Temps: `query Temps {
    metrics { temperature { sensors { name type location current { value status } warning critical } summary { average } } }
  }`,
  ArraySummary: `query ArraySummary {
    array {
      state
      capacity { kilobytes { free used total } }
      parityCheckStatus { status progress speed errors running paused correcting date duration }
    }
  }`,
  // ---------- activity (what is keeping the server busy) ----------
  Activity: `query Activity {
    array {
      parityCheckStatus { status progress speed running paused correcting }
      parities { ...IO } disks { ...IO } caches { ...IO }
    }
    metrics { cpu { percentTotal } memory { used total percentTotal } network { name rxSec txSec } }
  }
  fragment IO on ArrayDisk { name device numReads numWrites isSpinning size status }`,
  // Separate, so an older Unraid API without these fields does not break the query above.
  ActivityVars: `query ActivityVars { vars { shareMoverActive mdResyncAction fsProgress } }`,
  // Keep the live driver counters independent of older APIs' optional activity vars.
  ActivitySync: `query ActivitySync {
    vars {
      mdResync
      mdResyncPos
      mdResyncSize
      mdResyncAction
      mdResyncCorr
    }
  }`,
  Counts: `query Counts { docker { containers { id names state isUpdateAvailable } } }`,
  VmCounts: `query VmCounts { vms { domains { id state } } }`,
  NotifyCounts: `query NotifyCounts { notifications { overview { unread { info warning alert total } } } }`,
  Ups: `query Ups { upsDevices { id name model status battery { chargeLevel estimatedRuntime health } power { loadPercentage currentPower } } }`,

  // ---------- docker ----------
  Containers: `query Containers {
    docker { containers {
      id names image state status created autoStart autoStartOrder autoStartWait
      iconUrl webUiUrl projectUrl supportUrl templatePath
      isUpdateAvailable isRebuildReady isOrphaned
      ports { privatePort publicPort type } lanIpPorts
      hostConfig { networkMode }
    } }
  }`,
  ContainerLogs: `query ContainerLogs($id: PrefixedID!, $tail: Int) {
    docker { logs(id: $id, tail: $tail) { lines { timestamp message } } }
  }`,
  DockerStart: `mutation DockerStart($id: PrefixedID!) { docker { start(id: $id) { id state status } } }`,
  DockerStop: `mutation DockerStop($id: PrefixedID!) { docker { stop(id: $id) { id state status } } }`,
  DockerRestart: `mutation DockerRestart($id: PrefixedID!) { docker { restart(id: $id) { id state status } } }`,
  DockerPause: `mutation DockerPause($id: PrefixedID!) { docker { pause(id: $id) { id state status } } }`,
  DockerUnpause: `mutation DockerUnpause($id: PrefixedID!) { docker { unpause(id: $id) { id state status } } }`,
  // Runs Unraid's update_container script: always re-pulls and re-creates.
  DockerUpdate: `mutation DockerUpdate($id: PrefixedID!) { docker { updateContainer(id: $id) { id names state status isUpdateAvailable } } }`,
  DockerRemove: `mutation DockerRemove($id: PrefixedID!, $withImage: Boolean) { docker { removeContainer(id: $id, withImage: $withImage) } }`,
  DockerAutostart: `mutation DockerAutostart($entries: [DockerAutostartEntryInput!]!) {
    docker { updateAutostartConfiguration(entries: $entries, persistUserPreferences: true) }
  }`,
  RefreshDigests: `mutation RefreshDigests { refreshDockerDigests }`,
  Stats: `subscription Stats { dockerContainerStats { id cpuPercent memUsage memPercent netIO blockIO } }`,

  // ---------- live updates (src/live.js) ----------
  LiveCpu: `subscription LiveCpu { systemMetricsCpu { percentTotal cpus { percentTotal } } }`,
  LiveMemory: `subscription LiveMemory { systemMetricsMemory { total used available percentTotal swapTotal swapUsed } }`,
  LiveNetwork: `subscription LiveNetwork { systemMetricsNetwork { name operstate rxSec txSec } }`,
  LiveNotify: `subscription LiveNotify { notificationsOverview { unread { info warning alert total } archive { total } } }`,
  LiveLog: `subscription LiveLog($path: String!) { logFile(path: $path) { content totalLines } }`,

  // ---------- VMs ----------
  Vms: `query Vms { vms { domains { id name state } } }`,
  VmStart: `mutation VmStart($id: PrefixedID!) { vm { start(id: $id) } }`,
  VmStop: `mutation VmStop($id: PrefixedID!) { vm { stop(id: $id) } }`,
  VmPause: `mutation VmPause($id: PrefixedID!) { vm { pause(id: $id) } }`,
  VmResume: `mutation VmResume($id: PrefixedID!) { vm { resume(id: $id) } }`,
  VmForceStop: `mutation VmForceStop($id: PrefixedID!) { vm { forceStop(id: $id) } }`,
  VmReboot: `mutation VmReboot($id: PrefixedID!) { vm { reboot(id: $id) } }`,
  VmReset: `mutation VmReset($id: PrefixedID!) { vm { reset(id: $id) } }`,

  // ---------- array, disks, parity ----------
  ArrayDetail: `query ArrayDetail {
    array {
      state
      capacity { kilobytes { free used total } disks { free used total } }
      parityCheckStatus { status progress speed errors running paused correcting date duration }
      parities { ...D } disks { ...D } caches { ...D } boot { ...D }
    }
  }
  fragment D on ArrayDisk { id idx name device size status rotational temp numErrors fsSize fsFree fsUsed type fsType color isSpinning warning critical transport }`,
  Disks: `query Disks { disks { id device name vendor size serialNum firmwareRevision interfaceType smartStatus temperature isSpinning } }`,
  ParityHistory: `query ParityHistory { parityHistory { date duration speed status errors correcting } }`,
  ArrayStart: `mutation ArrayStart($pw: String) { array { setState(input: { desiredState: START, decryptionPassword: $pw }) { state } } }`,
  ArrayStop: `mutation ArrayStop { array { setState(input: { desiredState: STOP }) { state } } }`,
  ParityStart: `mutation ParityStart($correct: Boolean!) { parityCheck { start(correct: $correct) } }`,
  ParityPause: `mutation ParityPause { parityCheck { pause } }`,
  ParityResume: `mutation ParityResume { parityCheck { resume } }`,
  ParityCancel: `mutation ParityCancel { parityCheck { cancel } }`,

  // ---------- shares ----------
  Shares: `query Shares { shares { id name comment free used size cache include exclude allocator splitLevel color luksStatus } }`,

  // ---------- notifications ----------
  Notifications: `query Notifications($type: NotificationType!) {
    notifications {
      overview { unread { info warning alert total } archive { total } }
      list(filter: { type: $type, offset: 0, limit: 200 }) { id title subject description importance link type timestamp formattedTimestamp }
    }
  }`,
  NotifyArchive: `mutation NotifyArchive($id: PrefixedID!) { archiveNotification(id: $id) { id } }`,
  NotifyArchiveAll: `mutation NotifyArchiveAll { archiveAll { unread { total } } }`,
  NotifyDelete: `mutation NotifyDelete($id: PrefixedID!, $type: NotificationType!) { deleteNotification(id: $id, type: $type) { unread { total } } }`,
  NotifyDeleteArchived: `mutation NotifyDeleteArchived { deleteArchivedNotifications { archive { total } } }`,
  NotifyCreate: `mutation NotifyCreate($input: NotificationData!) { createNotification(input: $input) { id } }`,

  // ---------- system ----------
  Plugins: `query Plugins { installedUnraidPlugins plugins { name version } }`,
  LogFiles: `query LogFiles { logFiles { name path size modifiedAt } }`,
  LogFile: `query LogFile($path: String!, $lines: Int) { logFile(path: $path, lines: $lines) { path content totalLines } }`,
  Server: `query Server { vars { name version comment } server { name lanip localurl remoteurl status } }`,
  // Without the keys themselves: the API would hand them out, and nothing here needs them.
  ApiKeys: `query ApiKeys { apiKeys { id name description roles createdAt permissions { resource actions } } }`,
  PluginInstall: `mutation PluginInstall($url: String!) { unraidPlugins { installPlugin(input: { url: $url }) { id status output } } }`,
  PluginProgress: `query PluginProgress($id: ID!) { pluginInstallOperation(operationId: $id) { status output } }`,
  Ssh: `query Ssh { vars { useSsh portssh port portssl useTelnet porttelnet } }`,
  SshSet: `mutation SshSet($enabled: Boolean!, $port: Int!) { updateSshSettings(input: { enabled: $enabled, port: $port }) { useSsh portssh } }`,
  UpsConfig: `query UpsConfig { upsConfiguration { service upsCable customUpsCable upsType device overrideUpsCapacity batteryLevel minutes timeout killUps } }`,
  UpsSet: `mutation UpsSet($config: UPSConfigInput!) { configureUps(config: $config) }`,

  // ---------- container folders ----------
  Folders: `query Folders { docker { organizer { views { id rootId flatEntries { id type name parentId depth position } } } } }`,
  FolderCreate: `mutation FolderCreate($name: String!, $items: [String!]) { createDockerFolderWithItems(name: $name, sourceEntryIds: $items) { version } }`,
  FolderRename: `mutation FolderRename($id: String!, $name: String!) { renameDockerFolder(folderId: $id, newName: $name) { version } }`,
  FolderRemove: `mutation FolderRemove($id: String!) { deleteDockerEntries(entryIds: [$id]) { version } }`,
  FolderMove: `mutation FolderMove($id: String!, $to: String!, $position: Float!) { moveDockerItemsToPosition(sourceEntryIds: [$id], destinationFolderId: $to, position: $position) { version } }`,

  Ping: `query Ping { online info { os { hostname } versions { core { unraid api } } } }`,
};

// What not every Unraid offers, and the operations each needs.
const FEATURES = {
  keys: ['ApiKeys'],
  plugins: ['PluginInstall', 'PluginProgress'],
  ssh: ['Ssh', 'SshSet'],
  ups: ['UpsConfig', 'UpsSet'],
  folders: ['Folders', 'FolderCreate', 'FolderRename', 'FolderRemove', 'FolderMove'],
};
// The API doesn't list what it can do, but it checks a text before it runs any of it and names each
// line it doesn't know. So: every operation above on a line of its own, and only the first one,
// which changes nothing, is run.
const PROBED = Object.values(FEATURES).flat();
OPS.Probe = ['query Probe { online }', ...PROBED.map((op) => OPS[op].replace(/\s+/g, ' '))].join('\n');
const FEATURES_MS = 10 * 60e3;

class GqlError extends Error {
  constructor(message, status, errors) { super(message); this.status = status || 502; this.errors = errors; }
}

function endpoint(server) {
  let u = String(server.url || '').trim().replace(/\/+$/, '');
  if (!/^https?:\/\//i.test(u)) u = 'https://' + u;
  if (!/\/graphql$/i.test(u)) u += '/graphql';
  return u;
}

// Reads that a key for showing things can't do: Unraid's role Viewer leaves out the API keys.
const ACTION_READS = new Set(['ApiKeys']);

class UnraidClient {
  constructor(server) { this.server = server; }

  // One key, or two: apiKey shows things, actionKey (if set) makes the changes.
  keyFor(op) {
    const changes = OPS[op].startsWith('mutation') || ACTION_READS.has(op);
    return (changes && this.server.actionKey) || this.server.apiKey;
  }

  async request(op, variables = {}, { timeout = 30000, partial = false } = {}) {
    const query = OPS[op];
    if (!query) throw new GqlError(`Unknown operation ${op}`, 500);
    const ctl = new AbortController();
    const t = setTimeout(() => ctl.abort(), timeout);
    let res;
    try {
      res = await fetch(endpoint(this.server), {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json',
          'x-api-key': this.keyFor(op),
          'User-Agent': 'RaidPilot/1.0',
        },
        body: JSON.stringify({ operationName: op, query, variables }),
        signal: ctl.signal,
      });
    } catch (e) {
      const why = e.cause?.code || e.cause?.errors?.[0]?.code || e.cause?.message || e.message;
      throw new GqlError(e.name === 'AbortError' ? `Timed out after ${timeout / 1000}s` : `Cannot reach ${endpoint(this.server)}: ${why}`, 504);
    } finally {
      clearTimeout(t);
    }
    const text = await res.text();
    let body;
    try { body = JSON.parse(text); } catch (_) {
      let hint = '';
      if (res.status >= 520 && res.status <= 527) hint = ' (Cloudflare gave up waiting for the server)';
      else if (/cloudflare/i.test(text)) hint = ' (blocked by Cloudflare: allow this client, or use the LAN address)';
      else if (res.status === 404) hint = ' (no /graphql here: is the Unraid API / Connect plugin installed?)';
      const err = new GqlError(`HTTP ${res.status} from server, not a GraphQL response${hint}`, 502);
      err.upstream = res.status;
      throw err;
    }
    if (body.errors && body.errors.length) {
      const msg = body.errors.map((e) => e.message).join('; ');
      if (partial && body.data) return { ...body.data, _errors: msg };
      const auth = /api key|unauthor|forbidden|permission/i.test(msg);
      throw new GqlError(auth ? `API key rejected or missing permission: ${msg}` : msg, 502, body.errors);
    }
    if (!res.ok) throw new GqlError(`HTTP ${res.status}`, res.status);
    return body.data;
  }

  // { keys: true, plugins: false, … }: what this Unraid's API offers.
  async features() {
    if (this.known && Date.now() - this.known.at < FEATURES_MS) return this.known.features;
    const lacks = new Set();
    try { await this.request('Probe', {}, { timeout: 15000 }); } catch (e) {
      for (const x of e.errors || [{}]) {
        const op = PROBED[x.locations?.[0]?.line - 2];
        if (!op) throw e; // not about one of them: a bad key, say
        lacks.add(op);
      }
    }
    const features = Object.fromEntries(Object.entries(FEATURES).map(([k, ops]) => [k, !ops.some((op) => lacks.has(op))]));
    this.known = { at: Date.now(), features };
    return features;
  }

  // Collect events from a graphql-ws subscription for a short window.
  subscribeFor(op, ms = 3000) {
    const url = endpoint(this.server).replace(/^http/i, 'ws');
    return new Promise((resolve, reject) => {
      const events = [];
      let ws;
      try { ws = new WebSocket(url, 'graphql-transport-ws'); } catch (e) { return reject(new GqlError(e.message)); }
      const done = (err) => {
        clearTimeout(timer);
        try { ws.close(); } catch (_) {}
        err && !events.length ? reject(err) : resolve(events);
      };
      const timer = setTimeout(() => done(), ms);
      ws.onopen = () => ws.send(JSON.stringify({ type: 'connection_init', payload: { 'x-api-key': this.keyFor(op) } }));
      ws.onerror = () => done(new GqlError('Live stats need a WebSocket connection to /graphql, which failed'));
      ws.onmessage = (ev) => {
        let m; try { m = JSON.parse(ev.data); } catch (_) { return; }
        if (m.type === 'connection_ack') ws.send(JSON.stringify({ id: '1', type: 'subscribe', payload: { operationName: op, query: OPS[op] } }));
        else if (m.type === 'next' && m.payload?.data) events.push(m.payload.data);
        else if (m.type === 'error') done(new GqlError((m.payload || []).map((e) => e.message).join('; ') || 'Subscription error'));
        else if (m.type === 'ping') ws.send(JSON.stringify({ type: 'pong' }));
      };
    });
  }
}

module.exports = { UnraidClient, GqlError, OPS, FEATURES, endpoint };
