/** 挂载白名单（docs/07 §4.3）。owner: A3 —— 契约 stub（isMountAllowed 脚手架已实现）
 *  【精简 2026-11-05·刀2】clampHeightBand/DEFAULT_HEIGHT_BAND 已删（刀1 管线摘除
 *  高度带后无调用方；摆放高度归用户品味，用户裁决）。 */
import type { FaceKind, MountType } from '../types';

/** 挂载白名单纯查表（'any' 恒过；wall↔wall、floor↔floor；§4.3/管线阶段②）。已实现 */
export function isMountAllowed(mountType: MountType, faceKind: FaceKind): boolean {
  if (mountType === 'any') return true;
  return (mountType === 'wall') === (faceKind === 'wall');
}
