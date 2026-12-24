import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createExplainerDefinitionRegistry } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function component(definition: string, inputs: Record<string, unknown>): NodeIntent {
  return { specVersion: '5', nodeId: definition, definition, inputs } as unknown as NodeIntent;
}

async function panelStroke(definition: string, inputs: Record<string, unknown>, panelId: string): Promise<string | undefined> {
  const result = await compiler().compile(component(definition, inputs), BASE_CONTEXT);
  if (!result.ok) {
    throw new Error(`compile failed: ${result.errors.map((error) => `${error.code}@${error.path}`).join(', ')}`);
  }
  const panel = result.artifact.scene.elements.find((element) => element.id === panelId);
  return panel?.style.stroke;
}

describe('explainer tone knob', () => {
  it('metric-card tone switches the panel stroke token', async () => {
    const accent = await panelStroke('metric-card', { label: '转化率', value: '34%' }, 'panel');
    const muted = await panelStroke('metric-card', { label: '转化率', value: '34%', tone: 'muted' }, 'panel');
    // Default studio palette: accent #3e7bfa, muted #9aa5b1.
    expect(accent).toBe('#3e7bfa');
    expect(muted).toBe('#9aa5b1');
    expect(muted).not.toBe(accent);
  });

  it('process-steps tone switches the card strokes; unknown tones are rejected', async () => {
    const fallback = await panelStroke('process-steps', { steps: ['采集', '清洗', '入库'] }, 'step-1-card');
    const neutral = await panelStroke('process-steps', { steps: ['采集', '清洗', '入库'], tone: 'default' }, 'step-1-card');
    // Default studio palette: accent #3e7bfa, stroke #52606d.
    expect(fallback).toBe('#3e7bfa');
    expect(neutral).toBe('#52606d');

    // Unknown enum values are a hard input error, not a silent fallback.
    const invalid = await compiler().compile(
      component('process-steps', { steps: ['采集', '清洗', '入库'], tone: 'loud' }),
      BASE_CONTEXT,
    );
    expect(invalid.ok).toBe(false);
    if (!invalid.ok) {
      expect(invalid.errors.map((error) => error.code)).toContain('DEFINITION_INPUT_ENUM');
    }
  });

  it('flow-diagram keeps the neutral stroke as its default tone', async () => {
    const plain = await panelStroke('flow-diagram', { steps: ['输入', '处理', '输出'] }, 'node-1');
    const accent = await panelStroke('flow-diagram', { steps: ['输入', '处理', '输出'], tone: 'accent' }, 'node-1');
    expect(plain).toBe('#52606d');
    expect(accent).toBe('#3e7bfa');
  });
});
