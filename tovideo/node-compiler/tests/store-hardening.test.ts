import { mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { afterEach, describe, expect, it } from 'vitest';

import {
  artifactHash,
  createFileArtifactStore,
  serializeArtifact,
} from '../src/artifacts.js';
import type { NodeArtifact } from '../src/index.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

/**
 * Hardening evidence for the file store: concurrent writers, leftover
 * temporary files after a crash, and reads racing a write. The store is
 * content-addressed, so every write of the same artifact must converge on the
 * same immutable `<hash>.json` file.
 */

async function demoArtifact(nodeId = 'comparison-demo'): Promise<NodeArtifact> {
  const result = await makeCompiler().compile({ ...DEMO_INTENT, nodeId }, BASE_CONTEXT);
  if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
  return result.artifact;
}

const temporaryDirectories: string[] = [];

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })));
});

async function temporaryDirectory(): Promise<string> {
  const directory = await mkdtemp(join(tmpdir(), 'node-compiler-store-hardening-'));
  temporaryDirectories.push(directory);
  return directory;
}

async function temporaryFiles(directory: string): Promise<string[]> {
  return (await readdir(directory)).filter((name) => name.includes('.tmp-'));
}

describe('artifact store hardening: concurrent writers', () => {
  it('同一 artifact 并发 save 收敛到同一内容地址且留下完整文件', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });

    const ids = await Promise.all(Array.from({ length: 8 }, () => store.save(artifact)));
    expect(new Set(ids)).toEqual(new Set([id]));
    expect(await store.load(id)).toEqual(artifact);
    expect(await temporaryFiles(directory)).toEqual([]);
    expect(await readdir(directory)).toEqual([`${id}.json`]);
  });

  it('同一 artifact 由两个 store 实例并发 save 不会互相踩临时文件', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const first = createFileArtifactStore({ directory });
    const second = createFileArtifactStore({ directory });

    // Two independent stores would previously derive the same
    // `.<hash>.tmp-<pid>-1` name and race on write/rename.
    const ids = await Promise.all([first.save(artifact), second.save(artifact)]);
    expect(ids).toEqual([id, id]);
    expect(await first.load(id)).toEqual(artifact);
    expect(await second.load(id)).toEqual(artifact);
    expect(await temporaryFiles(directory)).toEqual([]);
  });

  it('不同 artifact 并发 save 各自独立且全部可回读', async () => {
    const one = await demoArtifact('comparison-one');
    const two = await demoArtifact('comparison-two');
    expect(artifactHash(one)).not.toBe(artifactHash(two));
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });

    const ids = await Promise.all([
      store.save(one),
      store.save(two),
      store.save(one),
      store.save(two),
    ]);
    expect(new Set(ids)).toEqual(new Set([artifactHash(one), artifactHash(two)]));
    expect(await store.load(artifactHash(one))).toEqual(one);
    expect(await store.load(artifactHash(two))).toEqual(two);
    expect(await temporaryFiles(directory)).toEqual([]);
  });

  it('has 与 save 并发调用不崩，且不把不完整文件认作已发布', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });

    const observed: boolean[] = [];
    await Promise.all(Array.from({ length: 24 }, (_, index) => (index % 2 === 0
      ? store.save(artifact).then((saved) => {
        expect(saved).toBe(id);
      })
      : store.has(id).then((present) => {
        observed.push(present);
      }))));
    expect(observed.every((present) => typeof present === 'boolean')).toBe(true);
    expect(await store.has(id)).toBe(true);
    expect(await store.load(id)).toEqual(artifact);
  });

  it('save 与 load 交错时 load 要么 NOT_FOUND 要么读到完整 artifact', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });

    const reads = Array.from({ length: 16 }, async () => {
      try {
        return { kind: 'artifact' as const, value: await store.load(id) };
      } catch (error) {
        return { kind: 'missing' as const, error };
      }
    });
    const saved = store.save(artifact);
    const results = await Promise.all(reads);
    expect(await saved).toBe(id);
    for (const result of results) {
      if (result.kind === 'artifact') {
        expect(result.value).toEqual(artifact);
      } else {
        expect(result.error).toMatchObject({ code: 'ARTIFACT_NOT_FOUND' });
      }
    }
  });
});

describe('artifact store hardening: crash leftovers', () => {
  it('load/has 忽略残留的 .tmp-* 文件，save 仍能正常发布', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const leftover = join(directory, `.${id}.tmp-dead-process-7`);
    // A crash after write but before rename leaves a complete-looking temp file.
    await writeFile(leftover, serializeArtifact(artifact), 'utf8');
    const store = createFileArtifactStore({ directory });

    await expect(store.load(id)).rejects.toMatchObject({ code: 'ARTIFACT_NOT_FOUND' });
    expect(await store.has(id)).toBe(false);

    expect(await store.save(artifact)).toBe(id);
    expect(await store.load(id)).toEqual(artifact);
    expect(await readFile(leftover, 'utf8')).toBe(serializeArtifact(artifact));
  });

  it('残留临时文件存在时，第二次 save 仍是幂等的', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });
    await store.save(artifact);
    await writeFile(join(directory, `.${id}.tmp-orphan`), 'partial', 'utf8');

    expect(await store.save(artifact)).toBe(id);
    expect(await store.load(id)).toEqual(artifact);
  });

  it('发布后的文件被篡改仍然在 load 时被哈希校验拒绝', async () => {
    const artifact = await demoArtifact();
    const id = artifactHash(artifact);
    const directory = await temporaryDirectory();
    const store = createFileArtifactStore({ directory });
    await store.save(artifact);

    const tampered: NodeArtifact = { ...artifact, nodeId: 'tampered' };
    await writeFile(join(directory, `${id}.json`), JSON.stringify(tampered), 'utf8');
    await expect(store.load(id)).rejects.toMatchObject({ code: 'ARTIFACT_HASH_MISMATCH' });
  });
});
