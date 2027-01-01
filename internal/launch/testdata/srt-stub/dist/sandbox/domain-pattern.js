import { isIP } from 'node:net';

export function splitDomainPatternPort(pattern) {
  const bracketed = /^\[(.*)\](?::(\d+))?$/.exec(pattern);
  if (bracketed) return { hostPattern: bracketed[1], port: bracketed[2] && Number(bracketed[2]) };
  const m = /^(.*):(\d+)$/.exec(pattern);
  return m ? { hostPattern: m[1], port: Number(m[2]) } : { hostPattern: pattern, port: undefined };
}

export function matchesDomainPattern(host, pattern) {
  return pattern === '*' || (pattern.startsWith('*.') ? host.endsWith(pattern.slice(1)) : host === pattern);
}

export function matchesDomainPatternWithPort(host, port, pattern) {
  const split = splitDomainPatternPort(pattern);
  return (split.port ?? port) === port && matchesDomainPattern(host, split.hostPattern);
}

export function ipLiteralRules(entries) {
  return entries.flatMap((entry) => {
    const { hostPattern, port } = splitDomainPatternPort(entry);
    return isIP(hostPattern) ? [{ range: hostPattern, port }] : [];
  });
}
