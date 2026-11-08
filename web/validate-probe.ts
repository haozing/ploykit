// 探针 ProjectDoc 校验：normalizeProject（表层契约）+ loadScene（引擎深校验）。
// 跑在 example/web 下以复用工作区依赖（@layerscape/constraints dist）。
import { readFileSync } from 'node:fs';
import { normalizeProject } from './src/editor/project';
import { loadScene } from '@layerscape/constraints';

const doc = JSON.parse(readFileSync('D:/code/tool-site/probe-out/sheet1/project-probe.json', 'utf8'));
const resolved = normalizeProject(doc);
console.log('normalizeProject OK: assets =', resolved.assets.length);
const scene = loadScene(resolved.scene as never);
console.log('loadScene OK: items =', scene.items.length);
for (const it of scene.items) {
  console.log(`  ${it.id} asset=${(it as { assetId: string }).assetId} mode=${(it as { renderMode?: string }).renderMode}`);
}
console.log('VALIDATE_OK');
