/**
 * persistence.ts 单测（多文档库设计 §一/§六 + 模块头容错契约）。
 *
 * 环境：node + fake-indexeddb——beforeEach 每例换**全新 IDBFactory**（实现契约
 * 「globalThis.indexedDB 操作时读取」，换工厂即时生效），各测试拿到全新空库互
 * 不污染。断言绑定 API 契约行为（往返深相等 / 降序 / 幂等 / 缺省派生 /
 * unavailable 降级），不 Spy 实现内部方法——存储层是纯行为面（存什么读什么），
 * 行为等价即实现等价。
 */
import { IDBFactory } from 'fake-indexeddb';
import { beforeEach, describe, expect, it } from 'vitest';
import {
  type CreateDocInput,
  type SceneDocRecord,
  openPersistence,
} from '../../src/editor/persistence';

beforeEach(() => {
  // 每例全新空库：清掉上一例的工厂（含数据），测试间零串扰
  (globalThis as { indexedDB?: unknown }).indexedDB = new IDBFactory();
});

/** 标准输入：origin 嵌套对象 + 贴近真实 ProjectDoc 的任意 JSON doc（含嵌套
 *  数组/对象/null/中文），深相等断言才有分辨力。 */
const makeInput = (over: Partial<CreateDocInput> = {}): CreateDocInput => ({
  origin: { kind: 'template', url: 'http://localhost/projects/roomA.json', label: 'demo' },
  doc: {
    background: { src: '/bg/room.png', x: 0, y: 0, w: 1280, h: 720 },
    assets: [{ id: 'chair', label: '椅子', color: '#cc6644' }],
    scene: {
      schemaVersion: 3,
      items: [{ id: 'i1', assetId: 'chair', renderMode: 'billboard', x: 10, y: 20, wPx: 80 }],
      extra: null,
    },
  },
  ...over,
});

describe('persistence', () => {
  it('create→read 往返：origin 嵌套与 doc 任意 JSON 深相等（存什么读什么）', async () => {
    const p = openPersistence();
    const input = makeInput({ title: '房间 A', thumb: 'data:image/png;base64,QUJD', now: 1700000000000 });
    const created = await p.createDoc(input);

    const back = await p.readDoc(created.id);
    expect(back).not.toBeNull();
    // 结构化克隆往返：普通 JSON 深相等，本层不做任何序列化加工
    expect(back).toEqual(created);
    expect(back!.doc).toEqual(input.doc);
    expect(back!.origin).toEqual(input.origin);
    expect(back!.thumb).toBe('data:image/png;base64,QUJD');
  });

  it('create 缺省派生：title=未命名场景 / envelopeVersion=1 / now 注入 createdAt=updatedAt', async () => {
    const p = openPersistence();
    const rec = await p.createDoc(makeInput({ now: 1720000000000 }));
    expect(rec.title).toBe('未命名场景');
    expect(rec.envelopeVersion).toBe(1);
    expect(rec.createdAt).toBe(1720000000000);
    expect(rec.updatedAt).toBe(1720000000000);
    expect(typeof rec.id).toBe('string');
    expect(rec.id.length).toBeGreaterThan(0);
  });

  it('putDoc 整条覆盖后 readDoc 反映新值；listDocs 按 updatedAt 降序（新在前）', async () => {
    const p = openPersistence();
    const a = await p.createDoc(makeInput({ title: 'A', now: 100 }));
    await p.createDoc(makeInput({ title: 'B', now: 300 }));
    await p.createDoc(makeInput({ title: 'C', now: 200 }));
    expect((await p.listDocs()).map((r) => r.title)).toEqual(['B', 'C', 'A']);

    // 整条覆盖：title/doc/updatedAt 全换（时间语义归调用方），createdAt 随整条覆盖保持原值
    await p.putDoc({ ...a, title: 'A2', updatedAt: 400, doc: { v: 2 } });
    const back = await p.readDoc(a.id);
    expect(back!.title).toBe('A2');
    expect(back!.updatedAt).toBe(400);
    expect(back!.doc).toEqual({ v: 2 });
    expect(back!.createdAt).toBe(100);

    expect((await p.listDocs()).map((r) => r.title)).toEqual(['A2', 'B', 'C']);
  });

  it('readDoc 不存在 → null；deleteDoc 幂等；删除后 listDocs 不含', async () => {
    const p = openPersistence();
    expect(await p.readDoc('no-such-id')).toBeNull();
    await p.deleteDoc('never-existed'); // 删不存在的 id：正常完成（幂等）

    const rec = await p.createDoc(makeInput({ now: 1 }));
    await p.deleteDoc(rec.id);
    await p.deleteDoc(rec.id); // 再删一次同样正常完成
    expect(await p.readDoc(rec.id)).toBeNull();
    expect(await p.listDocs()).toEqual([]);
  });

  it('meta：set→get 往返、覆盖（upsert）、缺失 → null', async () => {
    const p = openPersistence();
    expect(await p.getMeta('lastDocId')).toBeNull(); // 没写过 → null
    await p.setMeta('lastDocId', 'doc-1');
    expect(await p.getMeta('lastDocId')).toBe('doc-1');
    await p.setMeta('lastDocId', 'doc-2'); // 同 key 覆盖
    expect(await p.getMeta('lastDocId')).toBe('doc-2');
    await p.setMeta('counts', [1, { a: true }]); // 值是任意 JSON（原样透传）
    expect(await p.getMeta('counts')).toEqual([1, { a: true }]);
  });

  it('indexedDB 缺失 → 各操作 reject PersistenceError 且 code=unavailable', async () => {
    delete (globalThis as { indexedDB?: unknown }).indexedDB;
    const p = openPersistence();
    const rec: SceneDocRecord = {
      id: 'r1',
      title: 't',
      createdAt: 1,
      updatedAt: 1,
      origin: { kind: 'blank' },
      doc: {},
      envelopeVersion: 1,
    };
    await expect(p.createDoc(makeInput())).rejects.toMatchObject({ name: 'PersistenceError', code: 'unavailable' });
    await expect(p.readDoc('x')).rejects.toMatchObject({ code: 'unavailable' });
    await expect(p.putDoc(rec)).rejects.toMatchObject({ code: 'unavailable' });
    await expect(p.listDocs()).rejects.toMatchObject({ code: 'unavailable' });
    await expect(p.deleteDoc('x')).rejects.toMatchObject({ code: 'unavailable' });
    await expect(p.getMeta('k')).rejects.toMatchObject({ code: 'unavailable' });
    await expect(p.setMeta('k', 1)).rejects.toMatchObject({ code: 'unavailable' });
  });

  it('两次 create 的 id 互不相同', async () => {
    const p = openPersistence();
    const a = await p.createDoc(makeInput());
    const b = await p.createDoc(makeInput());
    expect(a.id).not.toBe(b.id);
  });

  it('openPersistence 两次调用是独立实例，但共享同一底层库（跨实例读写可见）', async () => {
    const p1 = openPersistence();
    const p2 = openPersistence();
    const rec = await p1.createDoc(makeInput({ title: '跨实例', now: 5 }));
    expect((await p2.listDocs()).map((r) => r.title)).toEqual(['跨实例']);
    await p2.deleteDoc(rec.id);
    expect(await p1.readDoc(rec.id)).toBeNull();
  });
});
