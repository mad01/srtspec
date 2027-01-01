// A stand-in for srt's check of the address a name resolves to, with its
// exemption for an address that is itself on the allow list. It asks no DNS:
// answers holds what each name resolves to.
import { isIP } from 'node:net';
import { ipLiteralRules } from './domain-pattern.js';

// name to {resolved: [address], failures: lookups that fail before one works}
export const answers = new Map();

export class ResolvedAddressDeniedError extends Error {
  constructor(hostname, reason, addresses) {
    super(`Connection to ${hostname} blocked: ${reason}`);
    this.reason = reason;
    this.addresses = addresses;
  }
}

export function isResolvedAddressDenied(err) {
  return err instanceof ResolvedAddressDeniedError;
}

export function localInterfaceAddresses() {
  return [];
}

export function createResolvedAddressGuard(opts = {}) {
  const asRule = (rule) => (typeof rule === 'string' ? { range: rule } : rule);
  const holds = (rules, address, port) =>
    rules.some((rule) => rule.range === address && (rule.port ?? port) === port);
  const refused = ipLiteralRules(opts.deniedDomains ?? []);
  const allowed = ipLiteralRules(opts.allowedDomains ?? []);
  const listed = (opts.deniedResolvedAddresses ?? []).map(asRule);
  const denial = (hostname, address, port) => {
    if (isIP(hostname)) return undefined;
    if (holds(refused, address, port)) return 'a deny-listed address';
    if (holds(allowed, address, port)) return undefined;
    if (address === '::1' || address.startsWith('127.')) return 'a loopback address';
    if (address.startsWith('169.254.')) return 'a link-local address';
    return holds(listed, address, port) ? 'a listed address' : undefined;
  };
  const lookupFor = (port) => (hostname, _options, callback) => {
    const answer = answers.get(hostname);
    if (answer.failures-- > 0) {
      callback(new Error(`getaddrinfo ENOTFOUND ${hostname}`), []);
      return;
    }
    const kept = answer.resolved.filter((address) => !denial(hostname, address, port));
    if (kept.length) {
      callback(null, kept.map((address) => ({ address, family: isIP(address) })));
      return;
    }
    const why = denial(hostname, answer.resolved[0], port);
    callback(new ResolvedAddressDeniedError(hostname, `resolved to ${why}`, answer.resolved), []);
  };
  return {
    permits: (hostname, address, port) => denial(hostname, address, port) === undefined,
    lookupFor,
  };
}
