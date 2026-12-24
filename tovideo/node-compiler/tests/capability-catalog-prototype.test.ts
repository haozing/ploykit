import { describe, expect, it } from 'vitest';

import { AlgorithmRegistrySet } from '../src/registry/algorithm-set.js';
import { RegistryError } from '../src/registry/contracts.js';
import { buildSemanticCatalogs, describeSealedCapabilities } from '../src/registry/semantic-catalog.js';
import { NodeDefinitionRegistry } from '../src/scene/definitions.js';
import { makeCompiler } from './helpers.js';

const PROTOTYPE_KEYS = [
  'constructor',
  'toString',
  'valueOf',
  'hasOwnProperty',
  '__proto__',
  'prototype',
  '__defineGetter__',
] as const;

function expectAlgorithmSetNotFound(run: () => unknown, label: string): void {
  let caught: unknown;
  try {
    run();
  } catch (error) {
    caught = error;
  }
  expect(caught, label).toBeInstanceOf(RegistryError);
  expect((caught as RegistryError).code, label).toBe('ALGORITHM_SET_NOT_FOUND');
}

function emptySelections() {
  return { layout: {}, relation: {}, temporal: {}, motion: {}, style: {} };
}

describe('semantic capability catalog: prototype-key lookups', () => {
  it('rejects inherited Object.prototype names without freezing global prototypes', () => {
    expect(Object.isFrozen(Object)).toBe(false);
    expect(Object.isFrozen(Object.prototype)).toBe(false);

    const compiler = makeCompiler();
    for (const key of PROTOTYPE_KEYS) {
      expectAlgorithmSetNotFound(() => compiler.describeCapabilities(key), key);
    }

    expect(Object.isFrozen(Object)).toBe(false);
    expect(Object.isFrozen(Object.prototype)).toBe(false);
    expect(Object.isFrozen(Object.prototype.toString)).toBe(false);
    expect(Object.isFrozen(Object.assign)).toBe(false);
  });

  it('describeSealedCapabilities only resolves own catalog entries', () => {
    const lookup = describeSealedCapabilities({});
    for (const key of PROTOTYPE_KEYS) {
      expectAlgorithmSetNotFound(() => lookup(key), key);
    }
    expect(Object.isFrozen(Object)).toBe(false);
    expect(Object.isFrozen(Object.prototype)).toBe(false);

    // Even an own key whose value is not a catalog object must never reach
    // cloneAndFreeze (which would freeze the referenced built-in function).
    const hostile = { constructor: Object } as unknown as Parameters<typeof describeSealedCapabilities>[0];
    expectAlgorithmSetNotFound(() => describeSealedCapabilities(hostile)('constructor'), 'own constructor');
    expect(Object.isFrozen(Object)).toBe(false);
    expect(Object.isFrozen(Object.prototype)).toBe(false);
  });

  it('rejects unsafe Algorithm Set version names at defineSet time', () => {
    const algorithms = new AlgorithmRegistrySet();
    const unsafe = ['__proto__', 'constructor', 'toString', 'prototype', 'valueOf', 'bad version', 'a/b'];
    for (const version of unsafe) {
      let caught: unknown;
      try {
        algorithms.defineSet({ version, selections: emptySelections() });
      } catch (error) {
        caught = error;
      }
      expect(caught, version).toBeInstanceOf(RegistryError);
      expect((caught as RegistryError).code, version).toBe('INVALID_ALGORITHM_SET');
    }
    expect(algorithms.setVersions()).toEqual([]);
  });

  it('keeps catalogs addressable only by exact own set versions', () => {
    const algorithms = new AlgorithmRegistrySet();
    algorithms.defineSet({ version: 'safe-set@1', selections: emptySelections() });
    const definitions = new NodeDefinitionRegistry();
    const catalogs = buildSemanticCatalogs({ algorithms, definitions });

    expect(Object.getPrototypeOf(catalogs)).toBeNull();
    expect(Object.hasOwn(catalogs, 'safe-set@1')).toBe(true);
    expect(Object.hasOwn(catalogs, 'constructor')).toBe(false);

    const lookup = describeSealedCapabilities(catalogs);
    expect(lookup('safe-set@1').algorithmSetVersion).toBe('safe-set@1');
    for (const key of PROTOTYPE_KEYS) {
      expectAlgorithmSetNotFound(() => lookup(key), key);
    }
  });
});
