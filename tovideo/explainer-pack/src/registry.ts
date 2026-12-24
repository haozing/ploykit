import {
  createDefaultDefinitionRegistry,
  type NodeDefinition,
  type NodeDefinitionRegistry,
} from 'semantic-node-compiler/algorithms';
import {
  bulletListDefinition,
  codeBlockDefinition,
  heroTitleDefinition,
  keyMessageDefinition,
  lowerThirdDefinition,
  numberedStepsDefinition,
  sectionTitleDefinition,
  summaryDefinition,
} from './narrative.js';
import {
  cameraRigDefinition,
  deviceFrameDefinition,
  imageWithCaptionDefinition,
  pictureInPictureDefinition,
  screenshotDefinition,
  videoClipDefinition,
} from './media.js';
import {
  comparisonTableDefinition,
  lineChartDefinition,
  metricCardDefinition,
  timelineDefinition,
} from './data.js';
import {
  claimEvidenceDefinition,
  conceptCardDefinition,
  questionHookDefinition,
} from './knowledge-pilot.js';
import {
  annotatedImageDefinition,
  comparisonDefinition,
  flowDiagramDefinition,
  processStepsDefinition,
} from './diagram.js';

/**
 * The 22 domain definitions owned by this pack. The core default registry
 * already provides `bar-chart` and `sparkline`, so they are intentionally not
 * repeated here.
 */
export function createExplainerDefinitions(): NodeDefinition[] {
  return [
    heroTitleDefinition(),
    sectionTitleDefinition(),
    keyMessageDefinition(),
    summaryDefinition(),
    lowerThirdDefinition(),
    bulletListDefinition(),
    numberedStepsDefinition(),
    codeBlockDefinition(),
    imageWithCaptionDefinition(),
    screenshotDefinition(),
    videoClipDefinition(),
    deviceFrameDefinition(),
    pictureInPictureDefinition(),
    cameraRigDefinition(),
    metricCardDefinition(),
    lineChartDefinition(),
    comparisonTableDefinition(),
    timelineDefinition(),
    processStepsDefinition(),
    flowDiagramDefinition(),
    comparisonDefinition(),
    annotatedImageDefinition(),
    questionHookDefinition(),
    conceptCardDefinition(),
    claimEvidenceDefinition(),
  ];
}

/**
 * Explainer component registry: the default open definitions plus this pack's
 * narrative, media, data and diagram components. Callers inject it before
 * constructing a compiler; the compiler then seals it like every other
 * definition registry.
 */
export function createExplainerDefinitionRegistry(): NodeDefinitionRegistry {
  const definitions = createDefaultDefinitionRegistry();
  for (const definition of createExplainerDefinitions()) {
    definitions.register(definition);
  }
  return definitions;
}
