import { randomBytes } from 'node:crypto';
import { access, mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';

import type { NodeArtifact } from '../contract/artifact.js';
import { ArtifactError, artifactHash, parseArtifact, serializeArtifact } from './snapshot.js';

/**
 * Content-addressed artifact storage. The id is the artifact hash, so saving
 * twice is idempotent and an old artifact can never be overwritten by a new
 * algorithm version.
 */
export interface ArtifactStore {
  save(artifact: NodeArtifact): Promise<string>;
  load(id: string): Promise<NodeArtifact>;
  has(id: string): Promise<boolean>;
}

const HASH_PATTERN = /^[0-9a-f]{64}$/u;

function assertId(id: string): void {
  if (!HASH_PATTERN.test(id)) {
    throw new ArtifactError('ARTIFACT_ID_INVALID', `Artifact id "${id}" must be a 64-character sha256 hex string.`);
  }
}

function assertContentAddressed(id: string, artifact: NodeArtifact): void {
  if (artifactHash(artifact) !== id) {
    throw new ArtifactError('ARTIFACT_HASH_MISMATCH', `Stored artifact does not match its content hash ${id}.`);
  }
}

export function createMemoryArtifactStore(): ArtifactStore {
  const entries = new Map<string, string>();
  return {
    async save(artifact: NodeArtifact): Promise<string> {
      const id = artifactHash(artifact);
      entries.set(id, serializeArtifact(artifact));
      return id;
    },
    async load(id: string): Promise<NodeArtifact> {
      assertId(id);
      const text = entries.get(id);
      if (text === undefined) throw new ArtifactError('ARTIFACT_NOT_FOUND', `Artifact ${id} is not in the store.`);
      const artifact = parseArtifact(text);
      assertContentAddressed(id, artifact);
      return artifact;
    },
    async has(id: string): Promise<boolean> {
      assertId(id);
      return entries.has(id);
    },
  };
}

export interface FileArtifactStoreOptions {
  directory: string;
}

/**
 * Filesystem store: one immutable `<hash>.json` per artifact, written through a
 * uniquely named temporary file and renamed into place.
 *
 * The id is the content hash, so concurrent writers of the same artifact (in
 * one process, across store instances, or across processes) are expected: the
 * temporary name must never collide, and losing the rename race means another
 * writer already published the same bytes. Leftover `.tmp-*` files from a
 * crash are ignored by `load`/`has` and never renamed into place by later saves.
 */
export function createFileArtifactStore(options: FileArtifactStoreOptions): ArtifactStore {
  const directory = options.directory;
  const pathFor = (id: string): string => join(directory, `${id}.json`);

  const exists = async (path: string): Promise<boolean> => {
    try {
      await access(path);
      return true;
    } catch {
      return false;
    }
  };

  return {
    async save(artifact: NodeArtifact): Promise<string> {
      const id = artifactHash(artifact);
      const text = serializeArtifact(artifact);
      await mkdir(directory, { recursive: true });
      const target = pathFor(id);
      if (await exists(target)) {
        // A content-addressed file must hold exactly these bytes. A corrupted
        // or foreign file under the right name (e.g. from a partial manual
        // edit or a crashed external writer) is replaced, not reported saved.
        let existing: string | undefined;
        try {
          existing = await readFile(target, 'utf8');
        } catch {
          existing = undefined;
        }
        if (existing === text) return id;
        try {
          await rm(target, { force: true });
        } catch (error) {
          throw new ArtifactError(
            'ARTIFACT_WRITE_FAILED',
            `Cannot replace invalid artifact file ${target}: ${error instanceof Error ? error.message : String(error)}`,
          );
        }
      }

      // Uniqueness must not depend on process-local counters: two store
      // instances in one process share the pid, and two processes can share a
      // recycled pid. Random bytes plus `wx` make every temporary exclusive.
      const temporary = join(directory, `.${id}.tmp-${process.pid}-${randomBytes(12).toString('hex')}`);
      let ownsTemporary = false;
      try {
        await writeFile(temporary, text, { encoding: 'utf8', flag: 'wx' });
        ownsTemporary = true;
        await rename(temporary, target);
        ownsTemporary = false;
      } catch (error) {
        // A concurrent writer may have published the same content-addressed
        // file between our `exists` check and the rename; only identical
        // bytes count as success, never an unrelated file that happens to
        // occupy the path.
        const published = await readFile(target, 'utf8').catch(() => undefined);
        if (published !== text) throw error;
      } finally {
        // Only remove our own temporary; never a file we failed to create.
        if (ownsTemporary) await rm(temporary, { force: true }).catch(() => undefined);
      }
      return id;
    },
    async load(id: string): Promise<NodeArtifact> {
      assertId(id);
      let text: string;
      try {
        text = await readFile(pathFor(id), 'utf8');
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code === 'ENOENT') {
          throw new ArtifactError('ARTIFACT_NOT_FOUND', `Artifact ${id} is not in ${directory}.`);
        }
        throw new ArtifactError(
          'ARTIFACT_READ_FAILED',
          `Artifact ${id} could not be read from ${directory}: ${error instanceof Error ? error.message : String(error)}`,
        );
      }
      const artifact = parseArtifact(text);
      assertContentAddressed(id, artifact);
      return artifact;
    },
    async has(id: string): Promise<boolean> {
      assertId(id);
      return exists(pathFor(id));
    },
  };
}
