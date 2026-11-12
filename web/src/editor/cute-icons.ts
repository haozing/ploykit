/**
 * 可爱风图标库（2026-11-08：取代 Lucide 细线 stroke 风——用户裁决"箭头类
 * 图标与整体可爱风不一致"）。
 *
 * 设计语言（Duolingo 式胖填充风，与 index.html 的厚底圆角按钮同族）：
 *  - **fill 制**粗胖图形，不用细线 stroke——同色 stroke-width 2.4~3 +
 *    round join 仅用于把三角头"墩圆"（胖圆角技巧）；
 *  - 每枚 1 个白色高光点/条（opacity .6~.85）——贴纸光泽感的来源；
 *  - 圆头/圆角到处都是（rect rx≥半短边、linecap round）；
 *  - 单色 currentColor 着色，颜色由消费方 CSS 决定（画布钮=粉/薄荷，
 *    摆放钮=白/主题色）；白色高光硬编码 #fff。
 *
 * 几何备注：三角头用"fill+同色粗描边"自动圆角（stroke-linejoin round）；
 * rot-ccw 的弧 = 圆心(12,12.6) r6.6、缺口在右上 40°，箭头按 ccw 切向手算
 * 摆放；scale-l/r = 竖直胖箭头 rotate ±45°（SVG y-down 顺时针正）。
 */

export type CuteIconName =
  | 'scale-l'
  | 'scale-r'
  | 'rot-ccw'
  | 'rot-cw'
  | 'pin-top'
  | 'pin-bottom'
  | 'flip'
  | 'copy'
  | 'trash'
  | 'library'
  | 'magnet'
  | 'yaw-l'
  | 'yaw-r';

/** 腿 = 双圆头雪佛龙（朝下），rotate ±45° 得 ↙↘。
 *  弃用单胖箭头：斜置三角头+斜杆的剪影与"点击光标"同形（用户读出光标感）；
 *  双雪佛龙只读"往外拉张开"，语义更贴缩放。粗圆头描边=可爱风圆角。 */
const CHEVRONS_DOWN = [
  '<path d="M6.2 10.2 L12 15.4 L17.8 10.2" fill="none" stroke="currentColor" stroke-width="3.6" stroke-linecap="round" stroke-linejoin="round"/>',
  '<path d="M8.4 4.4 L12 8.6 L15.6 4.4" fill="none" stroke="currentColor" stroke-width="3.6" stroke-linecap="round" stroke-linejoin="round"/>',
].join('');

/** ↶ 本体：270° 粗弧（缺口右上象限）+ 弧终点处朝上的胖三角头 + 中芯淡点。
 *  头与弧净分离（头在缺口里），读作"沿弧转"而非"圈上鼓包"。 */
const ROT_CCW = [
  '<path d="M11.4 5.7 A6.9 6.9 0 1 0 18.3 12.6" fill="none" stroke="currentColor" stroke-width="3.4" stroke-linecap="round"/>',
  '<path d="M18.3 8.4 L15 13 H21.6 Z" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"/>',
  '<circle cx="11.4" cy="12.6" r="1.5" opacity=".35"/>',
].join('');

const ICONS: Record<CuteIconName, string> = {
  // ↙：雪佛龙组顺时针转 45°（SVG y-down，正角=顺时针 → 指向左下）
  'scale-l': `<g transform="rotate(45 12 12)" fill="none" stroke="currentColor">${CHEVRONS_DOWN}</g>`,
  // ↘：逆时针转 45° → 指向右下
  'scale-r': `<g transform="rotate(-45 12 12)" fill="none" stroke="currentColor">${CHEVRONS_DOWN}</g>`,
  // ↶：本体
  'rot-ccw': `<g fill="currentColor">${ROT_CCW}</g>`,
  // ↷：↶ 镜像（关于 x=12 翻转）
  'rot-cw': `<g fill="currentColor" transform="scale(-1 1) translate(-24 0)">${ROT_CCW}</g>`,
  // 置顶：顶栏 + 朝上胖箭头（头窄于栏、尾长——"下载漏斗"反例的修正比例）
  'pin-top': `<g fill="currentColor">
      <rect x="4.6" y="3" width="14.8" height="3.2" rx="1.6"/>
      <rect x="9.8" y="12" width="4.4" height="8.4" rx="2.2"/>
      <path d="M12 7.2 L7.2 12.4 H16.8 Z" stroke="currentColor" stroke-width="2.4" stroke-linejoin="round"/>
      <circle cx="12" cy="17" r="1" fill="#fff" opacity=".85"/>
    </g>`,
  // 置底：底栏 + 朝下胖箭头
  'pin-bottom': `<g fill="currentColor">
      <rect x="4.6" y="17.8" width="14.8" height="3.2" rx="1.6"/>
      <rect x="9.8" y="5.6" width="4.4" height="6.6" rx="2.2"/>
      <path d="M12 16.8 L7.2 11.6 H16.8 Z" stroke="currentColor" stroke-width="2.4" stroke-linejoin="round"/>
      <circle cx="12" cy="7.2" r="1" fill="#fff" opacity=".85"/>
    </g>`,
  // 翻转：中轴淡线 + 左右双头胖箭头（◄▬►）
  flip: `<g fill="currentColor">
      <rect x="11.1" y="4.2" width="1.8" height="15.6" rx="0.9" opacity=".45"/>
      <rect x="8.8" y="10.4" width="6.4" height="3.2" rx="1.6"/>
      <path d="M3.2 12 L9.4 8 V16 Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/>
      <path d="M20.8 12 L14.6 8 V16 Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/>
    </g>`,
  // 复制：错位叠卡（后卡半透明、前卡实底带高光点）——经典双卡语义，圆角胖描
  copy: `<g fill="currentColor">
      <rect x="8.6" y="3.4" width="11" height="14.2" rx="2.4" opacity=".38"/>
      <rect x="4.4" y="6.4" width="11" height="14.2" rx="2.4"/>
      <circle cx="7.6" cy="9.6" r="1" fill="#fff" opacity=".85"/>
    </g>`,
  // 删除：歪 6° 的胖垃圾桶（把玩感）+ 桶身白色高光条
  trash: `<g transform="rotate(-6 12 12)" fill="currentColor">
      <rect x="9.4" y="3.2" width="5.2" height="2.4" rx="1.2"/>
      <rect x="4.4" y="6.4" width="15.2" height="3" rx="1.5"/>
      <path d="M6.2 10.4 L7 18.6 A2.6 2.6 0 0 0 9.6 21 H14.4 A2.6 2.6 0 0 0 17 18.6 L17.8 10.4 Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/>
      <rect x="10.9" y="12.6" width="2.2" height="5.2" rx="1.1" fill="#fff" opacity=".6"/>
    </g>`,
  // 我的场景：胖文件夹（带tab）+ 高光点
  library: `<g fill="currentColor">
      <path d="M3.4 6.8 A2.2 2.2 0 0 1 5.6 4.6 H9.8 L11.8 7 H18.4 A2.2 2.2 0 0 1 20.6 9.2 V17.6 A2.2 2.2 0 0 1 18.4 19.8 H5.6 A2.2 2.2 0 0 1 3.4 17.6 Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/>
      <circle cx="8" cy="11" r="1.2" fill="#fff" opacity=".7"/>
    </g>`,
  // 【2026-11-09 P1 浮动工具条】磁铁吸附：U 形马蹄磁铁（开口朝下）+ 双极靴白点
  magnet: `<g fill="currentColor">
      <path d="M5.2 4.6 A2 2 0 0 1 7.2 6.6 V11.4 A4.8 4.8 0 0 0 16.8 11.4 V6.6 A2 2 0 0 1 18.8 4.6 A2 2 0 0 1 20.8 6.6 V11.4 A8.8 8.8 0 0 1 3.2 11.4 V6.6 A2 2 0 0 1 5.2 4.6 Z"/>
      <rect x="3.2" y="4.6" width="6" height="4.4" rx="1.4" opacity=".55"/>
      <rect x="14.8" y="4.6" width="6" height="4.4" rx="1.4" opacity=".55"/>
      <circle cx="6.2" cy="6.8" r="1" fill="#fff" opacity=".85"/>
      <circle cx="17.8" cy="6.8" r="1" fill="#fff" opacity=".85"/>
    </g>`,
  // 【2026-11-12 yaw】伪 3D 视角微调：歪置等距立方体（三面亮度差 = 立体感）
  // + 转向侧的暗面/亮面差强化方向读向。yaw-l 左歪（左面亮）、yaw-r 右歪镜像。
  'yaw-l': `<g transform="rotate(-10 12 12)" fill="currentColor">
      <path d="M12 4 L17.6 6.8 L12 9.6 L6.4 6.8 Z"/>
      <path d="M6.4 6.8 L12 9.6 L12 16.8 L6.4 14 Z" opacity=".8"/>
      <path d="M12 9.6 L17.6 6.8 L17.6 14 L12 16.8 Z" opacity=".45"/>
      <circle cx="9.6" cy="6.6" r="1" fill="#fff" opacity=".85"/>
    </g>`,
  'yaw-r': `<g transform="rotate(10 12 12)" fill="currentColor">
      <path d="M12 4 L17.6 6.8 L12 9.6 L6.4 6.8 Z"/>
      <path d="M6.4 6.8 L12 9.6 L12 16.8 L6.4 14 Z" opacity=".45"/>
      <path d="M12 9.6 L17.6 6.8 L17.6 14 L12 16.8 Z" opacity=".8"/>
      <circle cx="14.4" cy="6.6" r="1" fill="#fff" opacity=".85"/>
    </g>`,
};

/** 包一层 svg 外壳（viewBox 24；颜色走 currentColor，消费方 CSS 控制） */
export function cuteIcon(name: CuteIconName, cls = ''): string {
  const c = cls ? ` class="${cls}"` : '';
  return `<svg viewBox="0 0 24 24"${c} aria-hidden="true">${ICONS[name]}</svg>`;
}
