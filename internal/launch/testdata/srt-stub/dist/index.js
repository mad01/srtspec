// A stand-in for the parts of @anthropic-ai/sandbox-runtime the observe helper
// uses. It confines nothing. The settings file carries a "stub" key that says
// what its proxy sees: hosts the command asks for, one after the other, as
// {host, port, resolved, failures, again}. resolved lists the name's addresses
// and failures is how many lookups of it fail first. again is a pause in ms
// before a second request on the same connection, as in a tunnel whose TLS srt
// terminates: its address is checked again, without asking the callback.
// "stubUpdates" is how many updateConfig calls work before one throws.
import { setTimeout as sleep } from 'node:timers/promises';
import { matchesDomainPattern, matchesDomainPatternWithPort } from './sandbox/domain-pattern.js';
import { canonicalizeHost, resolveParentProxy, shouldBypassParentProxy } from './sandbox/parent-proxy.js';
import {
  answers,
  createResolvedAddressGuard,
  isResolvedAddressDenied,
} from './sandbox/resolved-address-guard.js';

const PROFILE = `(version 1)
(deny default (with message "CMD64_x_END_stub_abc123_SBX"))
; LogTag: CMD64_x_END_stub_abc123_SBX
(allow process-exec)
(deny file-read*
  (subpath "/private")
  (with message "CMD64_x_END_stub_abc123_SBX"))`;

const store = {
  violations: [],
  listeners: new Set(),
  getTotalCount: () => store.violations.length,
  subscribe(listener) {
    store.listeners.add(listener);
    listener([...store.violations]);
  },
  add(line) {
    store.violations.push({ line });
    for (const listener of store.listeners) listener([...store.violations]);
  },
};

let config;
let guard;
let ask;
let updates = 0;

function install(next) {
  config = next;
  guard = createResolvedAddressGuard(config.network);
}

function direct(name) {
  const { mitmProxy, parentProxy } = config.network;
  if (mitmProxy?.domains.some((entry) => matchesDomainPattern(name, entry))) return false;
  const parent = resolveParentProxy(parentProxy);
  return !parent || shouldBypassParentProxy(parent, name);
}

// connect follows srt's order: deny list, allow list, callback, and then, for
// a name it dials itself, the address the name resolves to.
async function connect({ host, port, resolved = ['203.0.113.1'], failures = 0, again }) {
  const name = canonicalizeHost(host);
  answers.set(name, { resolved, failures });
  const on = (list) => list.some((entry) => matchesDomainPatternWithPort(name, port, entry));
  const deny = (reason) => store.add(`deny network-outbound ${name}:${port} (${reason})`);
  const { allowedDomains, deniedDomains } = config.network;
  if (on(deniedDomains)) return deny('host is on the deny list');
  if (!on(allowedDomains) && (await ask({ host, port })) !== true) return deny('user denied');
  if (!direct(name)) return undefined;
  const dial = () =>
    new Promise((resolve) => {
      guard.lookupFor(port)(name, {}, (err) => {
        if (isResolvedAddressDenied(err)) deny(err.reason);
        resolve();
      });
    });
  await dial();
  if (!again) return undefined;
  await sleep(again);
  return dial();
}

const quote = (text) => `'${text.replaceAll("'", `'\\''`)}'`;

export const SandboxManager = {
  async initialize(runtimeConfig, callback) {
    install(runtimeConfig);
    ask = callback;
  },
  updateConfig(next) {
    if (updates++ >= (config.stubUpdates ?? Infinity)) throw new Error('stub refuses the update');
    install(structuredClone(next));
  },
  getSandboxViolationStore: () => store,
  async wrapWithSandbox(command) {
    for (const request of config.stub ?? []) await connect(request);
    // The profile is the shell's $0, so its text is carried and not used.
    return `/bin/bash -c ${quote(command)} ${quote(PROFILE)}`;
  },
  async reset() {},
};
