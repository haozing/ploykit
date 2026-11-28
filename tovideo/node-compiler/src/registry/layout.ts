import type { LayoutResolver } from './contracts.js';
import { RegistryError } from './contracts.js';
import { VersionedRegistry, type RegistrationMetadata } from './versioned.js';

/**
 * Layout is its own versioned family. It owns size distribution, placement,
 * safe-area rules and layout diagnostics; it never draws shapes or compiles
 * motion. Keeping it separate from relations prevents a connector algorithm
 * from silently becoming the whole-container layout algorithm.
 */
export class LayoutResolverRegistry extends VersionedRegistry<LayoutResolver> {
  constructor() {
    super('layout');
  }

  override register(name: string, version: string, resolver: LayoutResolver, metadata?: RegistrationMetadata): void {
    if (typeof resolver !== 'function') {
      throw new RegistryError('INVALID_ALGORITHM', 'A layout resolver must be a function.');
    }
    super.register(name, version, resolver, metadata);
  }

  resolve(name: string, version: string): LayoutResolver {
    return this.get(name, version);
  }
}
