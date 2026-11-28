import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

import {
  ArtifactError,
  artifactHash,
  createFileArtifactStore,
  createMemoryArtifactStore,
} from '../src/artifacts.js';
import type { NodeArtifact } from '../src/index.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function demoArtifact(): Promise<NodeArtifact> {
  const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
  return result.artifact;
}

const temporaryDirectories: string[] = [];

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })));
});

async function temporaryDirectory(): Promise<string> {
  const directory = await mkdtemp(join(tmpdir(), 'node-compiler-store-'));
  temporaryDirectories.push(directory);
  return directory;
}

describe('artifact store: memory', () => {
  it('内容寻址保存与加载，二次保存幂等', async () => {
    const artifact = await demoArtifact();
    const store = createMemoryArtifactStore();
    const id = await store.save(artifact);
    expect(id).toBe(artifactHash(artifact));
    expect(await store.has(id)).toBe(true);
    expect(await store.load(id)).toEqual(artifact);
    expect(await store.save(artifact)).toBe(id);
  });

  it('未知 id、非法 id 与哈希不匹配都有明确错误', async () => {
    const store = createMemoryArtifactStore();
    await expect(store.load('0'.repeat(64))).rejects.toThrow(ArtifactError);
    await expect(store.load('../escape')).rejects.toThrow(/64-character/);
  });
});

describe('artifact store: filesystem', () => {
  it('写入不可变的 <hash>.json 并可重新加载', async () => {
    const artifact = await demoArtifact();
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });
    const id = await store.save(artifact);
    expect(await store.has(id)).toBe(true);

    const text = await readFile(join(directory, `${id}.json`), 'utf8');
    expect(JSON.parse(text)).toEqual(artifact);
    expect(await store.load(id)).toEqual(artifact);
    expect(await store.save(artifact)).toBe(id);
  });

  it('被篡改的文件在加载时被哈希校验拒绝', async () => {
    const artifact = await demoArtifact();
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });
    const id = await store.save(artifact);

    const tampered: NodeArtifact = {
      ...artifact,
      nodeId: 'tampered',
    };
    await writeFile(join(directory, `${id}.json`), JSON.stringify(tampered), 'utf8');
    await expect(store.load(id)).rejects.toMatchObject({ code: 'ARTIFACT_HASH_MISMATCH' });
  });

  it('不存在与路径穿越都被拒绝', async () => {
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });
    await expect(store.load('a'.repeat(64))).rejects.toMatchObject({ code: 'ARTIFACT_NOT_FOUND' });
    await expect(store.load('../../etc/passwd')).rejects.toMatchObject({ code: 'ARTIFACT_ID_INVALID' });
    expect(await store.has('a'.repeat(64))).toBe(false);
  });
});
