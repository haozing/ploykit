/**
 * Deterministic test doubles for the Backend SPI. Kept out of `./spi` and the
 * root entry so a production build can prove it never depended on a fake.
 */

export {
  artifactAssetIds,
  createFakeAnimationBackend,
  createFakeAssetProvider,
  createFakeMeasurementProvider,
  createFakeRenderBackend,
  createIdentityAssetResolver,
  FAKE_MEASUREMENT_IDENTITY,
} from './spi/fakes.js';
export type {
  FakeAnimationBackend,
  FakeAnimationSession,
  FakeAssetDefinition,
  FakeAssetProvider,
  FakeAssetProviderOptions,
  FakeMeasurementProvider,
  FakeMeasurementProviderOptions,
  FakeRenderBackend,
} from './spi/fakes.js';
