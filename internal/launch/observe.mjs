// What srtspec observe becomes: run a command under the profile srt would
// confine it with, turned report-only, and log what the policy would deny.
// srtspec embeds this file, writes it beside the merged settings and execs
// bun or node on it, so it uses only what both have.
//
//   observe.mjs <srt package dir> <settings> <log> <label> <log binary> <command...>
//   observe.mjs --rewrite    a profile on stdin, report-only on stdout
//
// Nothing here writes to stdout outside --rewrite: the command may be an MCP
// server that owns it.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import { isIP } from 'node:net';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

// log stream prints a line once it runs; without one in this time it is
// taken for dead. It then needs a moment before it sees events, and delivers
// late ones after the command is gone.
const STREAM_READY_MS = 10000;
const STREAM_START_MS = 1500;
const STREAM_DRAIN_MS = 2000;
// The drain once a stop signal arrived: whoever sent it may send SIGKILL next.
const STOP_DRAIN_MS = 200;
// How long srt's own cleanup may hold up the exit.
const RESET_MS = 2000;
// How long the helper's own name lookup may hold up a connection.
const LOOKUP_MS = 5000;

const DENY_DEFAULT = '(deny default ';
const MESSAGE = '(with message ';

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// rewrite turns a profile report-only: each deny rule becomes an allow that
// the kernel reports, with srt's tag kept. Allow rules stay as they are, so
// only what the policy would deny is reported. It works on a profile inside
// srt's quoted shell string too, because no replaced text holds a quote. It
// throws when the text is not the shape srt 0.0.83 renders: a deny rule
// turned into an allow without a report would go unseen.
function rewrite(text) {
  let tag = '';
  let sawDefault = false;
  let open = false; // inside a deny rule whose message line is still to come
  const changed = () => new Error('a deny rule has no message line; srt changed its profile text');
  const lines = text.split('\n').map((line) => {
    if (!tag) tag = line.match(/^; LogTag: (\S+)/)?.[1] ?? '';
    if (line.startsWith('(')) {
      if (open) throw changed();
      if (line.startsWith(DENY_DEFAULT)) {
        sawDefault = true;
        return line.replace(DENY_DEFAULT, '(allow default (with report) ');
      }
      if (!line.startsWith('(deny ')) return line;
      open = true;
      line = line.replace('(deny ', '(allow ');
      if (!line.includes(MESSAGE)) return line;
    }
    if (open && (line.startsWith('(') || line.trimStart().startsWith(MESSAGE))) {
      open = false;
      return line.replace(MESSAGE, `(with report) ${MESSAGE}`);
    }
    return line;
  });
  if (open) throw changed();
  if (!sawDefault) throw new Error('no deny default rule; srt changed its profile text');
  if (!tag) throw new Error('no LogTag line; srt changed its profile text');
  return { text: lines.join('\n'), tag };
}

// quote makes one shell word of arg. An argument with a line break becomes a
// $'...' word, which srt's bash reads, so the command stays on one line and
// none of it can look like a line of the profile to rewrite.
function quote(arg) {
  if (!/[\n\r]/.test(arg)) return `'${arg.replaceAll("'", `'\\''`)}'`;
  const escaped = arg
    .replaceAll('\\', '\\\\')
    .replaceAll("'", "\\'")
    .replaceAll('\n', '\\n')
    .replaceAll('\r', '\\r');
  return `$'${escaped}'`;
}

// openLog returns the function that appends one record to the log. Each
// write is synchronous, so a record is on disk before the process can exit.
// A write that fails, as on a full disk, is reported once and never thrown:
// the command keeps running without its log.
function openLog(file, label, warn) {
  const dir = path.dirname(file);
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  fs.chmodSync(dir, 0o700);
  const fd = fs.openSync(file, 'a', 0o600);
  fs.fchmodSync(fd, 0o600);
  let failed = false;
  return ({ src, proc = '', pid = 0, op, target }) => {
    const row = { t: new Date().toISOString(), label, src, proc, pid, op, target };
    try {
      fs.writeSync(fd, `${JSON.stringify(row)}\n`);
    } catch (err) {
      if (!failed) warn(`cannot write ${file}: ${err.message}; the log is incomplete`);
      failed = true;
    }
  };
}

// kernelRecord reads one line of `log stream --style ndjson`. The message is
// "Sandbox: <proc>(<pid>) allow <op> <target>" with the tag on a second
// line. A repeat count ("2 duplicate reports for Sandbox: ...") does not
// start with Sandbox and is skipped, as is anything that is not an event.
function kernelRecord(row) {
  let message;
  try {
    message = JSON.parse(row).eventMessage;
  } catch {
    return undefined;
  }
  const m = /^Sandbox: (.+?)\((\d+)\) (?:allow|deny)(?:\(\d+\))? (\S+) ?(.*)/.exec(message ?? '');
  return m ? { src: 'kernel', proc: m[1], pid: Number(m[2]), op: m[3], target: m[4] } : undefined;
}

// watchKernel starts the live log stream: the kernel's reports are not
// stored, so log show never finds them. The tag ends in
// _<random>_SBX, and only the random part tells this srt session from the
// confined ones running beside it. onLost is called once, with the reason,
// when the stream ends before stop is called. ready resolves to whether the
// stream printed anything before it ended or ran out of time.
function watchKernel(logBinary, tag, record, onLost) {
  const session = /_([a-z0-9]+_SBX)$/.exec(tag)?.[1];
  if (!session) throw new Error(`LogTag ${tag} has no session suffix; srt changed its tag`);
  // Detached: in the terminal's process group, Ctrl-C would stop the stream
  // while a command that handles SIGINT keeps running.
  const stream = spawn(
    logBinary,
    [
      'stream',
      '--style',
      'ndjson',
      '--predicate',
      `sender == "Sandbox" AND eventMessage CONTAINS "${session}"`,
    ],
    { stdio: ['ignore', 'pipe', 'ignore'], detached: true },
  );
  let over = false;
  const end = (why) => {
    if (!over) onLost(why);
    over = true;
  };
  stream.on('error', (err) => end(`failed: ${err.message}`));
  stream.on('exit', (code, signal) => end(`ended with ${signal ?? `status ${code}`}`));
  let rest = '';
  stream.stdout.setEncoding('utf8');
  stream.stdout.on('data', (chunk) => {
    const rows = (rest + chunk).split('\n');
    rest = rows.pop();
    for (const row of rows) {
      const found = kernelRecord(row);
      if (found) record(found);
    }
  });
  const ready = Promise.race([
    new Promise((resolve) => {
      stream.stdout.once('data', () => resolve(true));
      stream.once('error', () => resolve(false));
      stream.once('exit', () => resolve(false));
    }),
    sleep(STREAM_READY_MS).then(() => false),
  ]);
  const watchdog = stream.pid ? killWithHelper(stream) : undefined;
  const stop = () => {
    over = true;
    // The watchdog first: once the stream is gone its pid can be reused.
    watchdog?.kill('SIGKILL');
    stream.kill('SIGTERM');
  };
  return { ready, stop };
}

// killWithHelper starts a shell that stops the stream when this process is
// gone, SIGKILL included: its stdin is a pipe only this process holds, so
// read returns when the process ends, however it ends.
function killWithHelper(stream) {
  const script = 'read -r _; kill "$1"';
  const watchdog = spawn('/bin/sh', ['-c', script, 'observe-watchdog', String(stream.pid)], {
    stdio: ['pipe', 'ignore', 'ignore'],
    detached: true,
  });
  watchdog.on('error', () => {}); // without it only a SIGKILL leaves the stream behind
  watchdog.stdin.on('error', () => {});
  stream.on('exit', () => watchdog.kill('SIGKILL'));
  return watchdog;
}

// loadRules imports srt's own host matcher and address check, so observe and
// run agree on which host an entry covers and which address a name may have.
async function loadRules(load) {
  const domain = await load('sandbox/domain-pattern.js');
  const proxy = await load('sandbox/parent-proxy.js');
  const address = await load('sandbox/resolved-address-guard.js');
  const rules = {
    matchesDomainPattern: domain.matchesDomainPattern,
    matchesDomainPatternWithPort: domain.matchesDomainPatternWithPort,
    splitDomainPatternPort: domain.splitDomainPatternPort,
    ipLiteralRules: domain.ipLiteralRules,
    canonicalizeHost: proxy.canonicalizeHost,
    resolveParentProxy: proxy.resolveParentProxy,
    shouldBypassParentProxy: proxy.shouldBypassParentProxy,
    createResolvedAddressGuard: address.createResolvedAddressGuard,
    isResolvedAddressDenied: address.isResolvedAddressDenied,
  };
  for (const [name, rule] of Object.entries(rules)) {
    if (typeof rule !== 'function') throw new Error(`srt has no ${name}; this srt version moved it`);
  }
  return rules;
}

// authority spells host:port the way an allow list entry does.
const authority = (host, port) => (isIP(host) === 6 ? `[${host}]:${port}` : `${host}:${port}`);

// refusesHost returns whether run would refuse a canonical host name on port:
// srt's order, the deny list and then the allow list.
function refusesHost({ allowedDomains = [], deniedDomains = [] }, rules) {
  return (name, port) => {
    const on = (list) => list.some((entry) => rules.matchesDomainPatternWithPort(name, port, entry));
    return on(deniedDomains) || !on(allowedDomains);
  };
}

// reportOnlyConfig empties the host lists, so srt's proxy asks the callback
// about every host and refuses none itself. Two things stay for srt's check
// of the address a name resolves to, which runs after the callback and reads
// the lists' IP addresses: an allowed address no deny entry covers, and the
// denied ones, as addresses no name may resolve to. So a name with several
// addresses is dialed at one run would dial; addressOpener lifts the rest.
function reportOnlyConfig(config, rules) {
  const { allowedDomains = [], deniedDomains = [], deniedResolvedAddresses = [] } = config.network;
  const hostOf = (entry) => rules.splitDomainPatternPort(entry).hostPattern;
  const keptAddress = (entry) =>
    isIP(hostOf(entry)) !== 0 &&
    !deniedDomains.some((denied) => rules.matchesDomainPattern(hostOf(entry), hostOf(denied)));
  const network = {
    ...config.network,
    allowedDomains: allowedDomains.filter(keptAddress),
    deniedDomains: [],
    deniedResolvedAddresses: [...deniedResolvedAddresses, ...rules.ipLiteralRules(deniedDomains)],
    strictAllowlist: false,
  };
  return { ...config, network };
}

// directHosts returns whether srt dials a host itself. Behind a parent or
// MITM proxy that proxy resolves the name, and srt checks no address.
function directHosts({ parentProxy, mitmProxy }, rules) {
  const parent = rules.resolveParentProxy(parentProxy);
  return (name) =>
    !mitmProxy?.domains.some((entry) => rules.matchesDomainPattern(name, entry)) &&
    (!parent || rules.shouldBypassParentProxy(parent, name));
}

// addressChecker returns the function that resolves a name the way run would:
// to its addresses, and the reason run would refuse them for, if any. A lookup
// that fails or takes too long gives no reason and no addresses.
function addressChecker(network, rules) {
  const real = rules.createResolvedAddressGuard(network);
  const direct = directHosts(network, rules);
  const lookup = (name, port) =>
    new Promise((resolve) => {
      real.lookupFor(port)(name, { all: true }, (err, found) => {
        if (rules.isResolvedAddressDenied(err)) resolve(err);
        else resolve({ addresses: err ? [] : found.map(({ address }) => address) });
      });
    });
  return async (name, port) => {
    if (isIP(name) || !direct(name)) return { addresses: [] };
    const late = sleep(LOOKUP_MS).then(() => ({ addresses: [] }));
    return Promise.race([lookup(name, port), late]);
  };
}

// addressOpener returns the function that gets a name's addresses through
// srt's own check. srt exempts an address that is itself on the allow list, so
// each refused one goes there, for this port only, and stays until the helper
// exits: in a tunnel whose TLS srt terminates, it asks the callback once and
// checks the address again for every request. The cost is that srt asks about
// no later dial of a listed address itself, so that dial is not logged. When
// srt does not take the new list, it still refuses the connection.
function addressOpener(config, manager, rules, warn) {
  const own = rules.createResolvedAddressGuard(config.network);
  const opened = new Set(); // allow list entries
  let failed = false;
  return (name, port, addresses) => {
    const added = addresses
      .filter((address) => !own.permits(name, address, port))
      .map((address) => authority(address, port))
      .filter((entry) => !opened.has(entry));
    if (!added.length) return;
    const allowedDomains = [...config.network.allowedDomains, ...opened, ...added];
    try {
      manager.updateConfig({ ...config, network: { ...config.network, allowedDomains } });
    } catch (err) {
      if (!failed) warn(`cannot open ${added.join(', ')}: ${err.message}; srt blocks such connections`);
      failed = true;
      return;
    }
    for (const entry of added) opened.add(entry);
  };
}

// recordRefusals logs each connection srt's proxy refuses although the
// callback allows every host, such as a name whose address changed between
// the helper's lookup and srt's own. srt keeps them in its violation store
// and calls a subscriber after each one.
function recordRefusals(store, record) {
  let seen = store.getTotalCount();
  store.subscribe((violations) => {
    if (store.getTotalCount() === seen) return;
    seen = store.getTotalCount();
    const line = violations.at(-1).line;
    record({ src: 'proxy', op: 'network-blocked', target: line.replace(/^deny network-outbound /, '') });
  });
}

async function observe([pkg, settings, logFile, label, logBinary, ...command]) {
  const warn = (text) => console.error(`srt-run: ${label} observe: ${text}`);
  let child;
  let stopStream = () => {};
  let manager;
  let stopping = false;
  let stopSignal;
  const stopped = new Promise((resolve) => {
    stopSignal = resolve;
  });

  const finish = async (status) => {
    stopStream();
    await Promise.race([Promise.resolve(manager?.reset?.()).catch(() => {}), sleep(RESET_MS)]);
    process.exit(status);
  };
  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.on(signal, () => {
      stopping = true;
      stopSignal();
      if (child) child.kill(signal);
      else void finish(0);
    });
  }

  try {
    const load = (file) => import(pathToFileURL(path.join(pkg, 'dist', file)).href);
    const { SandboxManager } = await load('index.js');
    const { loadConfig } = await load('utils/config-loader.js');
    const rules = await loadRules(load);
    const loaded = loadConfig(settings);
    if (loaded.kind !== 'ok') {
      throw new Error(`cannot load ${settings}: ${loaded.reason ?? loaded.kind}`);
    }
    const { network } = loaded.config;
    const record = openLog(logFile, label, warn);
    const refuses = refusesHost(network, rules);
    manager = SandboxManager;
    recordRefusals(manager.getSandboxViolationStore(), record);
    const config = reportOnlyConfig(loaded.config, rules);
    const checkAddress = addressChecker(network, rules);
    const openAddresses = addressOpener(config, manager, rules, warn);
    await manager.initialize(config, async ({ host, port }) => {
      const name = rules.canonicalizeHost(host) ?? host;
      const target = authority(name, port);
      if (refuses(name, port)) record({ src: 'proxy', op: 'network-host', target });
      try {
        const { reason, addresses } = await checkAddress(name, port);
        // The row first: a failure to open must not lose it.
        if (reason) record({ src: 'proxy', op: 'network-address', target: `${target} (${reason})` });
        openAddresses(name, port, addresses);
      } catch (err) {
        // srt reads a callback that throws as a refusal.
        warn(`cannot check the address of ${target}: ${err.message}`);
      }
      return true;
    });
    // The real allow list goes along: srt takes the hosts a masked
    // credential is sent to from it.
    const wrapped = await manager.wrapWithSandbox(command.map(quote).join(' '), undefined, {
      network: { allowedDomains: network.allowedDomains },
    });
    const profile = rewrite(wrapped);
    let lost = '';
    const kernel = watchKernel(logBinary, profile.tag, record, (why) => {
      lost = why;
      if (!child) return;
      warn(`log stream ${why}; kernel denials are no longer recorded`);
      record({ src: 'observe', pid: process.pid, op: 'stream-lost', target: why });
    });
    stopStream = kernel.stop;
    const ready = await kernel.ready;
    if (ready) await sleep(STREAM_START_MS);
    if (stopping) return;
    if (!ready || lost) {
      const why = lost || 'printed nothing';
      throw new Error(`log stream ${why}, so no kernel denial would be recorded`);
    }

    // The program only: an argument can hold a secret.
    const program = command[0] === 'env' ? command[2] : command[0];
    record({ src: 'observe', pid: process.pid, op: 'start', target: program });
    child = spawn(profile.text, { shell: true, stdio: 'inherit' });
    child.on('error', (err) => {
      warn(`cannot start the command: ${err.message}`);
      void finish(1);
    });
    child.on('exit', async (code, signal) => {
      await Promise.race([sleep(STREAM_DRAIN_MS), stopped.then(() => sleep(STOP_DRAIN_MS))]);
      const how = signal ? `signal ${signal}` : `status ${code}`;
      record({ src: 'observe', pid: process.pid, op: 'exit', target: how });
      // srt's own statuses: a command stopped by SIGINT or SIGTERM is a
      // clean stop, any other signal is a failure.
      const clean = signal === 'SIGINT' || signal === 'SIGTERM';
      await finish(signal ? Number(!clean) : code);
    });
  } catch (err) {
    if (stopping) return;
    warn(`refusing to start: ${err.message}`);
    await finish(1);
  }
}

const args = process.argv.slice(2);
if (args[0] === '--rewrite') {
  try {
    fs.writeFileSync(1, rewrite(fs.readFileSync(0, 'utf8')).text);
  } catch (err) {
    console.error(`observe: ${err.message}`);
    process.exit(1);
  }
} else {
  await observe(args);
}
