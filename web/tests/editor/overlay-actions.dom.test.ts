// @vitest-environment jsdom
/**
 * 浮动工具条按钮层分发契约（2026-11-13 复制钮上线：磁铁开关钮退役换复制；
 * 2026-11-12 yaw 双钮插 flip 与 top 之间——姿态类操作相邻分组）。
 * 本套件默认 node 环境（vitest.config），本文件按文件级注解切 jsdom——
 * overlay-actions.ts 是纯 DOM 模块（cute-icons 字符串 + 零引擎依赖），jsdom
 * 直建即可。jsdom 无 PointerEvent 构造器：按钮 handler 只调
 * preventDefault/stopPropagation，裸 Event('pointerdown', {cancelable:true})
 * 就能驱动分发。
 * 断言对外契约：按钮集合与顺序（copy 首 / delete 尾）+ data-kind → 回调一一对应。
 */
import { describe, expect, it } from 'vitest';
import { createOverlayActions } from '../../src/editor/overlay-actions';

describe('createOverlayActions 按钮分发（copy 换 snap；yaw 双钮姿态组）', () => {
  const setup = () => {
    const host = document.createElement('div');
    const calls: string[] = [];
    createOverlayActions(host, {
      onDelete: () => calls.push('delete'),
      onFlip: () => calls.push('flip'),
      onTop: () => calls.push('top'),
      onBottom: () => calls.push('bottom'),
      onCopy: () => calls.push('copy'),
      onYawLeft: () => calls.push('yaw-l'),
      onYawRight: () => calls.push('yaw-r'),
    });
    const buttons = [...host.querySelectorAll('button.oa')] as HTMLButtonElement[];
    return { host, calls, buttons };
  };

  it('按钮集合与顺序：copy 首、delete 尾、yaw 双钮紧贴 flip；磁铁开关钮（oa-snap/aria-pressed）已退役', () => {
    const { buttons } = setup();
    expect(buttons.map((b) => b.dataset.kind)).toEqual([
      'copy', 'flip', 'yaw-l', 'yaw-r', 'top', 'bottom', 'delete',
    ]);
    expect(buttons.some((b) => b.classList.contains('oa-snap'))).toBe(false);
    expect(buttons.some((b) => b.hasAttribute('aria-pressed'))).toBe(false);
  });

  it('复制钮 pointerdown 分发 onCopy（点按即命令，无拖拽语义）', () => {
    const { buttons, calls } = setup();
    buttons[0]!.dispatchEvent(new Event('pointerdown', { bubbles: true, cancelable: true }));
    expect(calls).toEqual(['copy']);
  });

  it('全部按钮 data-kind → 回调一一对应（顺序即分发序）', () => {
    const { buttons, calls } = setup();
    for (const b of buttons) {
      b.dispatchEvent(new Event('pointerdown', { bubbles: true, cancelable: true }));
    }
    expect(calls).toEqual(['copy', 'flip', 'yaw-l', 'yaw-r', 'top', 'bottom', 'delete']);
  });
});
