import { createRequire } from 'node:module';
import path from 'node:path';

import { transformFileSync } from '@babel/core';
import { describe, expect, it } from 'vitest';

// The app's Babel preset turns `'worklet'` functions into constants that
// capture what they call when they are defined (no hoisting). A worklet that
// calls a function declared further down then fails at run time ("travelled
// is not a function", task 11.3), which Vitest on the plain source never
// sees. This runs src/core/vehicles.ts as Metro compiles it.
const root = process.cwd();
const require = createRequire(path.join(root, 'package.json'));

function compiledVehicles(): typeof import('../../src/core/vehicles') {
  const file = path.join(root, 'src/core/vehicles.ts');
  const result = transformFileSync(file, {
    cwd: root,
    root,
    filename: file,
    babelrc: false,
    configFile: false,
    presets: [require.resolve('babel-preset-expo')],
    caller: { name: 'metro', platform: 'ios', bundler: 'metro' } as never,
  });
  const code = result?.code ?? '';
  expect(code).toContain('__closure'); // the worklets plugin did run
  const mod = { exports: {} as Record<string, unknown> };
  const load = (id: string) =>
    id === './time' ? { parseTimestamp: Date.parse, SECOND: 1000 } : require(id);
  new Function('module', 'exports', 'require', code)(mod, mod.exports, load);
  return mod.exports as never;
}

describe('core worklets as Metro compiles them', () => {
  it('positionAt runs on the JS thread', () => {
    const { positionAt } = compiledVehicles();
    const path = [
      { lat: 52.52, lng: 13.4, arrive: 0, depart: 60_000 },
      { lat: 52.52, lng: 13.41, arrive: 120_000, depart: 150_000 },
    ];
    expect(positionAt(path, 90_000)).toMatchObject({ kind: 'moving', progress: 0.5, heading: 90 });
    expect(positionAt(path, 30_000)).toMatchObject({ kind: 'at', index: 0 });
  });
}, 60_000);
