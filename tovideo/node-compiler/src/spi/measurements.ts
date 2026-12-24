import type { Outcome } from '../contract/diagnostics.js';
import type {
  MeasurementProviderIdentity,
  MeasurementRequest,
  MeasurementSnapshot,
} from '../contract/measurements.js';

export interface MeasurementProvider {
  measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>>;
  /**
   * Stable identity of the implementation and the fonts it measures with.
   * Called once per compile; the returned identity is recorded in provenance
   * and must be echoed by every snapshot.
   */
  identity(): MeasurementProviderIdentity;
}
