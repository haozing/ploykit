import type { StyleExpander } from './contracts.js';
import { RegistryError } from './contracts.js';
import { VersionedRegistry, type RegistrationMetadata } from './versioned.js';

export class StyleRegistry extends VersionedRegistry<StyleExpander> {
  constructor() {
    super('style');
  }

  override register(name: string, version: string, expander: StyleExpander, metadata?: RegistrationMetadata): void {
    if (typeof expander !== 'function') {
      throw new RegistryError('INVALID_ALGORITHM', 'A style expander must be a function.');
    }
    super.register(name, version, expander, metadata);
  }

  resolve(name: string, version: string): StyleExpander {
    return this.get(name, version);
  }
}
