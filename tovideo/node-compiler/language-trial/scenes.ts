/**
 * Three realistic scenes written with the v4 semantic vocabulary:
 * nested groups, `place.between`, relation labels, semantic size scales and a
 * chart component. They are the closure check for the P1/P2/P3 gaps found by
 * the v2 language trial.
 */

export interface TrialScene {
  id: string;
  title: string;
  /** What a human would say the scene should look like. */
  intendedLayout: string;
  /** Hypotheses to check against the compile/render result. */
  expectedGaps: string[];
  intent: Record<string, unknown>;
}

const STEPS: TrialScene = {
  id: 'steps',
  title: '三步骤流程（标题 + 横向卡片组）',
  intendedLayout: '标题在上方，三张步骤卡片在下方横排，卡片之间有连接线。',
  expectedGaps: [
    'v4 group：标题与卡片行是两层布局，不再牺牲标题',
    '卡片在组内 fill 平分，文本按最终槽宽换行',
    '连接线仍无标签（本场景不需要）',
  ],
  intent: {
    specVersion: '5',
    nodeId: 'trial-steps',
    layout: { mode: 'flow', direction: 'column', align: 'stretch', gap: 24, padding: 32 },
    children: [
      { id: 'title', type: 'text', text: '三步骤语义流水线', textStyle: 'title', role: 'title' },
      {
        id: 'cards',
        type: 'group',
        size: { width: 'fill' },
        role: 'decoration',
        layout: { mode: 'flow', direction: 'row', align: 'start', gap: 24, padding: 0 },
        children: [
          { id: 'step-1', type: 'rect', fill: 'accent', size: { width: 'fill' }, radius: 'card', role: 'data' },
          {
            id: 'step-1-label',
            type: 'text',
            text: '1 收集语义意图与素材',
            textStyle: 'body',
            role: 'label',
            place: { within: 'step-1', at: 'top-left', inset: 16 },
          },
          { id: 'step-2', type: 'rect', fill: 'surface', size: { width: 'fill' }, radius: 'card', role: 'data' },
          {
            id: 'step-2-label',
            type: 'text',
            text: '2 编译确定性与 ABI',
            textStyle: 'body',
            role: 'label',
            place: { within: 'step-2', at: 'top-left', inset: 16 },
          },
          { id: 'step-3', type: 'rect', fill: 'surface', size: { width: 'fill' }, radius: 'card', role: 'data' },
          {
            id: 'step-3-label',
            type: 'text',
            text: '3 渲染并发布视频',
            textStyle: 'body',
            role: 'label',
            place: { within: 'step-3', at: 'top-left', inset: 16 },
          },
        ],
      },
    ],
    relations: [
      { id: 'step-1-2', type: 'connect', from: { ref: 'step-1' }, to: { ref: 'step-2' }, avoid: 'none' },
      { id: 'step-2-3', type: 'connect', from: { ref: 'step-2' }, to: { ref: 'step-3' }, avoid: 'none' },
    ],
    motions: [
      { id: 'cards-in', preset: 'fade-in', target: ['step-1', 'step-2', 'step-3'] },
      { id: 'labels-in', preset: 'fade-in', target: ['step-1-label', 'step-2-label', 'step-3-label'] },
      { id: 'draw', preset: 'draw', target: ['step-1-2', 'step-2-3'], after: ['step-1.enter.end', 'step-2.enter.end', 'step-3.enter.end'] },
    ],
    timeline: { end: 90 },
  },
};

const COMPARISON: TrialScene = {
  id: 'comparison',
  title: '方案前后对比（组内两栏 + VS + 关系标签）',
  intendedLayout: '标题在上方，两张大卡片左右对比，VS 在两卡之间，连接线带“改进点”标签。',
  expectedGaps: [
    'v4 group：标题/结论可以放在对比行上方',
    'place.between：VS 落在两卡之间的间隙，而不是根内容中心',
    'relation label：连接线可以带短标注，无需绝对定位文本',
    '两栏宽度由组内 row/fill 分配，文本按最终槽宽换行',
  ],
  intent: {
    specVersion: '5',
    nodeId: 'trial-comparison',
    layout: { mode: 'flow', direction: 'column', align: 'stretch', gap: 24, padding: 32 },
    children: [
      { id: 'title', type: 'text', text: '方案前后对比', textStyle: 'title', role: 'title' },
      {
        id: 'compare-row',
        type: 'group',
        size: { width: 'fill' },
        role: 'decoration',
        layout: { mode: 'flow', direction: 'row', align: 'stretch', gap: 80, padding: 0 },
        children: [
          { id: 'before', type: 'rect', fill: 'surface', stroke: 'stroke', strokeWidth: 2, size: { width: 'fill', height: 200 }, radius: 'card', role: 'data' },
          {
            id: 'before-label',
            type: 'text',
            text: 'Before：手工拼时间线，导出后再修',
            textStyle: 'body',
            role: 'label',
            place: { within: 'before', at: 'top-left', inset: 20 },
          },
          { id: 'after', type: 'rect', fill: 'accent', size: { width: 'fill', height: 200 }, radius: 'card', role: 'data' },
          {
            id: 'after-label',
            type: 'text',
            text: 'After：Intent 一次编译，Artifact 可重放',
            textStyle: 'body',
            role: 'label',
            place: { within: 'after', at: 'top-left', inset: 20 },
          },
          {
            id: 'vs',
            type: 'text',
            text: 'VS',
            textStyle: 'display',
            role: 'title',
            place: { between: ['before', 'after'], at: 'center' },
          },
        ],
      },
    ],
    relations: [
      {
        id: 'compare',
        type: 'connect',
        from: { ref: 'before' },
        to: { ref: 'after' },
        // The narrow gap has no legal detour; the label still avoids VS.
        avoid: 'none',
        label: { text: '改进点', align: 'center', side: 'above' },
      },
    ],
    motions: [
      { id: 'cards', preset: 'fade-in', target: ['before', 'after'] },
      { id: 'labels', preset: 'fade-in', target: ['before-label', 'after-label', 'vs'] },
      { id: 'draw', preset: 'draw', target: 'compare', after: ['before.enter.end', 'after.enter.end'] },
    ],
    timeline: { end: 90 },
  },
};

const DASHBOARD: TrialScene = {
  id: 'dashboard',
  title: '数据讲解面板（组 + 图表组件）',
  intendedLayout: '一张大面板，左上标题、右上状态，中间柱状图，底部三块统计卡片。',
  expectedGaps: [
    '图表走 node-instance 组件（bar-chart），不进核心语言',
    '底部统计卡用 group + row 布局，不再手工锚点',
    '尺寸档位/间距 token 可替换部分数值',
  ],
  intent: {
    specVersion: '5',
    nodeId: 'trial-dashboard',
    layout: { mode: 'overlay' },
    children: [
      { id: 'panel', type: 'rect', fill: 'surface', size: 'fill', radius: 'card', role: 'background' },
      {
        id: 'title',
        type: 'text',
        text: '本周编译质量',
        textStyle: 'title',
        role: 'title',
        place: { within: 'panel', at: 'top-left', inset: 28 },
      },
      {
        id: 'status',
        type: 'text',
        text: 'LIVE',
        textStyle: 'label',
        role: 'label',
        place: { within: 'panel', at: 'top-right', inset: 28 },
      },
      {
        id: 'trend',
        type: 'node-instance',
        definition: 'bar-chart',
        inputs: {
          values: [12, 30, 18, 44],
          labels: ['Q1', 'Q2', 'Q3', 'Q4'],
          accent: 'accent',
          showValues: true,
        },
        size: { width: 'fill', height: 220 },
        place: { within: 'panel', at: 'center', inset: 40 },
        role: 'data',
      },
      {
        id: 'stats',
        type: 'group',
        size: { width: 'fill' },
        role: 'decoration',
        place: { within: 'panel', at: 'bottom', inset: 28 },
        layout: { mode: 'flow', direction: 'row', align: 'stretch', gap: 'normal', padding: 0 },
        children: [
          { id: 'stat-1', type: 'rect', fill: 'accent', size: { width: 'fill', height: 110 }, radius: 'card', role: 'data' },
          { id: 'stat-1-label', type: 'text', text: '90 帧', textStyle: 'title', role: 'label', place: { within: 'stat-1', at: 'center' } },
          { id: 'stat-2', type: 'rect', fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', size: { width: 'fill', height: 110 }, radius: 'card', role: 'data' },
          { id: 'stat-2-label', type: 'text', text: '0 漂移', textStyle: 'title', role: 'label', place: { within: 'stat-2', at: 'center' } },
          { id: 'stat-3', type: 'rect', fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', size: { width: 'fill', height: 110 }, radius: 'card', role: 'data' },
          { id: 'stat-3-label', type: 'text', text: '2 后端', textStyle: 'title', role: 'label', place: { within: 'stat-3', at: 'center' } },
        ],
      },
    ],
    motions: [
      { id: 'panel-in', preset: 'fade-in', target: 'panel' },
      // Group fade-in expands to every leaf (cards + labels); no separate label motion.
      { id: 'content-in', preset: 'fade-in', target: ['title', 'status', 'trend', 'stats'] },
    ],
    timeline: { end: 60 },
  },
};

export const TRIAL_SCENES: TrialScene[] = [STEPS, COMPARISON, DASHBOARD];
