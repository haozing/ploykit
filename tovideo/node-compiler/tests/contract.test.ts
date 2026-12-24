import { describe, expect, it } from 'vitest';

import {
  assertJsonSafe,
  canonicalizeJson,
  deepCloneJson,
  framesToSeconds,
  isRational,
  JsonSafetyError,
  rational,
  RationalError,
  secondsToFrames,
  stableStringify,
} from '../src/index.js';

describe('contract: rational', () => {
  it('把有理数约分并规范化符号', () => {
    expect(rational(2, 4)).toEqual({ numerator: 1, denominator: 2 });
    expect(rational(-2, -4)).toEqual({ numerator: 1, denominator: 2 });
    expect(rational(2, -4)).toEqual({ numerator: -1, denominator: 2 });
    expect(rational(0, 5)).toEqual({ numerator: 0, denominator: 1 });
  });

  it('拒绝零分母和非安全整数', () => {
    expect(() => rational(1, 0)).toThrow(/zero/i);
    expect(() => rational(Number.MAX_SAFE_INTEGER + 2, 1)).toThrow(/safe/i);
    expect(isRational({ numerator: 1, denominator: 0 })).toBe(false);
  });

  it('秒到帧支持精确、四舍五入、上下取整和报错四种量化', () => {
    const fps = rational(30, 1);
    expect(secondsToFrames(rational(1, 2), fps)).toBe(15);
    expect(secondsToFrames(rational(1, 7), fps)).toBe(4);
    expect(secondsToFrames(rational(1, 7), fps, 'floor')).toBe(4);
    expect(secondsToFrames(rational(1, 7), fps, 'ceil')).toBe(5);
    expect(() => secondsToFrames(rational(1, 7), fps, 'error')).toThrow(RationalError);
    expect(secondsToFrames(rational(1, 3), fps, 'error')).toBe(10);
  });

  it('帧到秒保持精确', () => {
    expect(framesToSeconds(15, rational(30, 1))).toEqual({ numerator: 1, denominator: 2 });
  });
});

describe('contract: JSON safety', () => {
  it('接受普通可序列化对象并允许共享（非环）引用', () => {
    const shared = { x: 1 };
    expect(() => assertJsonSafe({ a: shared, b: shared })).not.toThrow();
    expect(() => assertJsonSafe({ a: [1, 'two', null, true] })).not.toThrow();
    expect(() => assertJsonSafe({ nested: { value: 0.5 } })).not.toThrow();
  });

  it('拒绝 undefined、NaN、Infinity、函数、bigint、类实例与环', () => {
    expect(() => assertJsonSafe({ a: undefined })).toThrow(JsonSafetyError);
    expect(() => assertJsonSafe({ a: Number.NaN })).toThrow(/finite/);
    expect(() => assertJsonSafe({ a: Number.POSITIVE_INFINITY })).toThrow(/finite/);
    expect(() => assertJsonSafe({ a: () => 1 })).toThrow(/functions/);
    expect(() => assertJsonSafe({ a: 1n })).toThrow(/bigint/);
    expect(() => assertJsonSafe(new Date())).toThrow(/plain objects/);

    const circular: Record<string, unknown> = {};
    circular.self = circular;
    expect(() => assertJsonSafe(circular)).toThrow(/circular/);
  });

  it('稳定序列化忽略键顺序，并在非法值上抛错', () => {
    expect(stableStringify({ b: 1, a: 2 })).toBe(stableStringify({ a: 2, b: 1 }));
    expect(stableStringify({ a: [3, 1] })).toBe('{"a":[3,1]}');
    expect(() => stableStringify({ a: Number.NaN })).toThrow(JsonSafetyError);
  });

  it('deepCloneJson 通过真实 JSON 往返', () => {
    const value = { a: [1, 2], b: { text: '中文' } };
    const clone = deepCloneJson(value);
    expect(clone).toEqual(value);
    expect(clone).not.toBe(value);
  });

  it('canonicalizeJson 排序键、规范化 -0，并拒绝不可移植值', () => {
    const canonical = canonicalizeJson({ b: 1, a: { d: 2, c: -0 } });
    expect(JSON.stringify(canonical)).toBe('{"a":{"c":0,"d":2},"b":1}');
    expect(() => canonicalizeJson({ a: undefined })).toThrow(JsonSafetyError);
    expect(() => canonicalizeJson({ a: () => 1 })).toThrow(JsonSafetyError);
  });
});
