import type { RelationResolver } from './contracts.js';
import { RegistryError } from './contracts.js';
import { VersionedRegistry, type RegistrationMetadata } from './versioned.js';

export class RelationResolverRegistry extends VersionedRegistry<RelationResolver> {
  constructor() {
    super('relation');
  }

  override register(name: string, version: string, resolver: RelationResolver, metadata?: RegistrationMetadata): void {
    if (typeof resolver !== 'function') {
      throw new RegistryError('INVALID_ALGORITHM', 'A relation resolver must be a function.');
    }
    super.register(name, version, resolver, metadata);
  }

  resolve(name: string, version: string): RelationResolver {
    return this.get(name, version);
  }
}
