# assets-local-svg

本地文件 `AssetProvider` + 同步 data-URI resolver。支持 SVG、PNG、JPEG、WebP。

- `createLocalFileAssets({ files })`：按文件头的 magic bytes 识别格式（扩展名不参与判断），发布 MIME、
  内容 hash 与 intrinsic size；Artifact 里不出现字节或 URL。
- `createLocalSvgAssets({ files })`：兼容入口，仅接受 SVG；SVG 的 hash、尺寸回退和 data URI
  与旧版一致。位图请用 `createLocalFileAssets`。
- `resolveAsset(assetId)`：SVG 返回 `data:image/svg+xml;base64,...`（UTF-8 源码）；位图返回
  `data:image/png|jpeg|webp;base64,<原始字节>`。
- 缺失文件、未映射 id、未知格式或损坏的图片头不会抛错，而是 `status: 'failed'` +
  `failureReason`，由编译器转成诊断。
- 只读本地文件：`http:` / `https:` / `data:` 等 URL 直接判失败。
- SVG 是受信输入：provider 只负责 hash 和内联，不做消毒（脚本、`foreignObject`、外部引用原样保留）。

```ts
import { resolve } from 'node:path';

import { createLocalFileAssets } from 'assets-local-svg';

const here = import.meta.dirname;

const assets = createLocalFileAssets({
  files: {
    'settings-sketch.png': resolve(here, '../../product-demo-pack/assets/settings-sketch.png'),
    'globe.svg': resolve(here, '../../agent-explainer-pack/assets/icons/globe.svg'),
  },
  // 可选：覆盖从文件中解析出的尺寸（对所有格式生效）。
  intrinsicSize: {
    'settings-sketch.png': { width: 1440, height: 810 },
  },
});

// 编译期只发布元数据。
const prepared = await assets.provider.prepare({ assetIds: ['settings-sketch.png', 'globe.svg'] });

// 渲染期按需取 data URI。
const pngUri = assets.resolveAsset('settings-sketch.png'); // data:image/png;base64,...
```

支持的格式与 intrinsic size 来源：

| 格式 | MIME | 尺寸来源 |
| --- | --- | --- |
| SVG | `image/svg+xml` | `width`/`height` 或 `viewBox`，缺省 24×24 |
| PNG | `image/png` | IHDR |
| JPEG | `image/jpeg` | SOF0/SOF2 等 SOF 段 |
| WebP | `image/webp` | 首个 VP8X / VP8L / VP8 码流块 |

其他 WebP 变体、零尺寸头、截断文件一律 `failed`，不会用错误的 MIME 或猜测尺寸放行。

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```
