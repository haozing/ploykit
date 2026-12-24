/**
 * Public surface of `editorial-diagram-pack`.
 *
 * Cross-scene editorial primitives only: layout helpers, node/card/label/icon
 * definitions, loop-back and curved connectors, and three editorial styles.
 * Domain packs compose `editorialDiagramPack` and reference these names.
 */
export {
  EDITORIAL_DEFINITION_NAMES,
  EDITORIAL_DIAGRAM_PACK_NAME,
  EDITORIAL_DIAGRAM_PACK_VERSION,
  EDITORIAL_RELATION_ALGORITHMS,
  EDITORIAL_STYLE_VERSIONS,
  editorialDefinitions,
  editorialDiagramPack,
  editorialProvides,
} from './pack.js';

export {
  componentError,
  EditorialComponentError,
  splitColumns,
  standardBoundary,
  STANDARD_BOUNDARY,
  comparisonSplitDefinition,
  type ColumnViewport,
  type ComparisonSplitInputs,
  type SplitColumns,
  type SplitColumnsOptions,
} from './components/layout.js';

export {
  FLOW_NODE_TONES,
  PROTOCOL_NODE_TONES,
  flowNodeDefinition,
  protocolNodeDefinition,
  type FlowNodeTone,
  type ProtocolNodeTone,
} from './components/nodes.js';

export { capabilityCardDefinition } from './components/capability-card.js';
export {
  VERTICAL_LABEL_ALIGNS,
  VERTICAL_LABEL_MAX_CHARACTERS,
  verticalLabelDefinition,
  type VerticalLabelAlign,
} from './components/vertical-label.js';
export {
  ICON_TONES,
  iconDefinition,
  type IconTone,
} from './components/icon.js';

export {
  CURVED_CONNECT_SEGMENTS,
  createCurvedConnectResolver,
} from './relations/curved-connect.js';
export {
  createLoopBackResolver,
  type LoopBackSide,
} from './relations/loop-back.js';

export {
  EDITORIAL_MCP_COLORS,
  EDITORIAL_MCP_RECIPE,
  EDITORIAL_MUSTARD_COLORS,
  EDITORIAL_MUSTARD_RECIPE,
  EDITORIAL_PRODUCT_COLORS,
  EDITORIAL_PRODUCT_RECIPE,
  createEditorialMcpStyleExpander,
  createEditorialMustardStyleExpander,
  createEditorialProductStyleExpander,
} from './styles.js';
