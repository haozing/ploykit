import type { MotionPreset } from './contracts.js';
import { RegistryError } from './contracts.js';
import { VersionedRegistry, type RegistrationMetadata } from './versioned.js';

export class MotionPresetRegistry extends VersionedRegistry<MotionPreset> {
  constructor() {
    super('motion');
  }

  override register(name: string, version: string, preset: MotionPreset, metadata?: RegistrationMetadata): void {
    if (typeof preset.estimate !== 'function' || typeof preset.compile !== 'function' || typeof preset.capabilities !== 'function') {
      throw new RegistryError('INVALID_ALGORITHM', 'A motion preset must provide estimate, compile and capabilities.');
    }
    super.register(name, version, preset, metadata);
  }

  resolve(name: string, version: string): MotionPreset {
    return this.get(name, version);
  }
}
