export function canonicalizeHost(host) {
  return host.toLowerCase().replace(/\.$/, '');
}

// The real one also reads HTTP_PROXY; the stub's tests must not.
export function resolveParentProxy(cfg) {
  return cfg;
}

export function shouldBypassParentProxy(resolved, host) {
  return (resolved.noProxy ?? '').split(',').includes(host);
}
