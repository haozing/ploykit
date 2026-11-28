import { createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import type { MeasurementProvider, MeasurementProviderIdentity } from 'semantic-node-compiler/spi';

/**
 * The one place this package decides which measurement provider compiles the
 * node. It is here, and only here, because the choice changes the identity of
 * the output, and a reader of `bundleHash` is entitled to know what went into
 * it.
 *
 * It is the FAKE provider, on purpose. A frozen node is one image and
 * contains no text, so text measurement is never used: the compiler still
 * calls `measure()` once with zero texts, but nothing can come of it. What
 * the choice DOES change is the package's identity: the compiler records the
 * provider identity in `artifact.provenance.measurement`, which is inside the
 * bundle hash.
 *
 *   fake          id "fake-measurement", fontFingerprint "fake-font-metrics-v1"
 *                 — constants. The same drawing freezes to the same package
 *                 on every machine.
 *   resvg-system  fontFingerprint is a hash of the OS font directory (file
 *                 names and sizes). The same drawing froze to DIFFERENT
 *                 packages on machines with different fonts installed.
 *
 * Measured on this package's own single-image node, 2026-11-25: changing only
 * `fontFingerprint` changes `bundleHash`, `bundleBytesSha256` and
 * `manifestText`, while `scene`, `assets`, `motion` and `temporal` stay
 * identical; the two providers differ in exactly two serialized paths
 * (`provenance.measurement.id` and `.fontFingerprint`).
 *
 * So "freeze" means what it says: a frozen scene's identity is a function of
 * the drawing alone, never of the machine that froze it. This is the one
 * place in the repository where the fake profile is the RIGHT answer rather
 * than a fallback — a node with text must use a real measurement provider,
 * and a frozen scene cannot contain a node with text.
 */
export function createFreeSceneMeasurementProvider(): MeasurementProvider {
  return createFakeMeasurementProvider();
}

/**
 * The identity that will be recorded in a package's provenance. Reads it
 * from the provider itself rather than restating it here, so it cannot drift
 * from what the compiler is actually given.
 */
export function freeSceneMeasurementIdentity(): MeasurementProviderIdentity {
  return createFreeSceneMeasurementProvider().identity();
}
