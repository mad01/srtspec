import fs from 'node:fs';

export function loadConfig(file) {
  return { kind: 'ok', config: JSON.parse(fs.readFileSync(file, 'utf8')) };
}
