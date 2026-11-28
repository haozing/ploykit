/**
 * Public surface of `explainer-pack`.
 *
 * All generic explainer node definitions live here. Core only exposes the
 * protocol-level definition registry; domain components are registered through
 * `explainerPack` (or the convenience `createExplainerDefinitionRegistry`).
 */
export {
  createExplainerDefinitionRegistry,
  createExplainerDefinitions,
} from './registry.js';
export { explainerPack } from './pack.js';
export * from './narrative.js';
export * from './media.js';
export * from './data.js';
export * from './diagram.js';
export * from './knowledge-pilot.js';
