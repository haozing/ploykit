import type { TemporalResolver } from './contracts.js';
import { RegistryError } from './contracts.js';
import { VersionedRegistry, type RegistrationMetadata } from './versioned.js';

export class TemporalResolverRegistry extends VersionedRegistry<TemporalResolver> {
  constructor() {
    super('temporal');
  }

  override register(name: string, version: string, resolver: TemporalResolver, metadata?: RegistrationMetadata): void {
    if (typeof resolver !== 'function') {
      throw new RegistryError('INVALID_ALGORITHM', 'A temporal resolver must be a function.');
    }
    super.register(name, version, resolver, metadata);
  }

  resolve(name: string, version: string): TemporalResolver {
    return this.get(name, version);
  }
}
