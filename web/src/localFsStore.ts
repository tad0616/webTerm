// IndexedDB persistence for File System Access API DirectoryHandles.

export interface FSPermissionDescriptor {
  mode?: 'read' | 'readwrite';
}

export interface FSHandleBase {
  kind: 'file' | 'directory';
  name: string;
}

export interface FSFileHandle extends FSHandleBase {
  kind: 'file';
  getFile(): Promise<File>;
  createWritable(): Promise<
    WritableStream & { write(data: unknown): Promise<void>; close(): Promise<void> }
  >;
}

export interface FSDirectoryHandle extends FSHandleBase {
  kind: 'directory';
  values(): AsyncIterableIterator<FSFileHandle | FSDirectoryHandle>;
  getDirectoryHandle(
    name: string,
    options?: { create?: boolean }
  ): Promise<FSDirectoryHandle>;
  getFileHandle(name: string, options?: { create?: boolean }): Promise<FSFileHandle>;
  queryPermission?: (desc?: FSPermissionDescriptor) => Promise<'granted' | 'denied' | 'prompt'>;
  requestPermission?: (desc?: FSPermissionDescriptor) => Promise<'granted' | 'denied' | 'prompt'>;
}

export interface SharedRootRecord {
  handle: FSDirectoryHandle;
  basePath: string;
}

const DB_NAME = 'webterm_local_fs';
const STORE_NAME = 'handles';

function openDB(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, 1);
    req.onupgradeneeded = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains(STORE_NAME)) {
        db.createObjectStore(STORE_NAME);
      }
    };
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function idbGet<T>(key: string): Promise<T | null> {
  try {
    const db = await openDB();
    return await new Promise<T | null>((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, 'readonly');
      const req = tx.objectStore(STORE_NAME).get(key);
      req.onsuccess = () => resolve((req.result as T) ?? null);
      req.onerror = () => reject(req.error);
    });
  } catch {
    return null;
  }
}

async function idbSet(key: string, value: unknown): Promise<void> {
  try {
    const db = await openDB();
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, 'readwrite');
      tx.objectStore(STORE_NAME).put(value, key);
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
  } catch {
    // ignore storage errors
  }
}

export async function saveHostDirHandle(
  hostId: number,
  handle: FSDirectoryHandle
): Promise<void> {
  await idbSet(`host:${hostId}`, { handle });
}

export async function loadHostDirHandle(
  hostId: number
): Promise<FSDirectoryHandle | null> {
  const rec = await idbGet<{ handle: FSDirectoryHandle }>(`host:${hostId}`);
  return rec?.handle ?? null;
}

export async function saveSharedRoot(
  basePath: string,
  handle: FSDirectoryHandle
): Promise<void> {
  await idbSet('root:shared', { basePath: normalizePath(basePath), handle });
}

export async function loadSharedRoot(): Promise<SharedRootRecord | null> {
  return idbGet<SharedRootRecord>('root:shared');
}

export function normalizePath(p: string): string {
  return p.trim().replace(/\\/g, '/').replace(/\/+$/, '');
}

/**
 * Computes relative path segments if `targetPath` is inside `basePath` (case-insensitive for Windows).
 * Returns `null` if not under `basePath`, or `[]` if exact match.
 */
export function getRelativeSegments(basePath: string, targetPath: string): string[] | null {
  const base = normalizePath(basePath);
  const target = normalizePath(targetPath);
  if (!base || !target) return null;

  const baseLower = base.toLowerCase();
  const targetLower = target.toLowerCase();

  if (targetLower === baseLower) {
    return [];
  }
  if (!targetLower.startsWith(baseLower + '/')) {
    return null;
  }
  const rel = target.slice(base.length + 1);
  return rel.split('/').filter(Boolean);
}

/**
 * Walks down from `rootHandle` along `segments` and returns the directory stack `[root, ...children]`.
 * Returns `null` if any segment does not exist.
 */
export async function resolveSubdirStack(
  rootHandle: FSDirectoryHandle,
  segments: string[]
): Promise<FSDirectoryHandle[] | null> {
  const stack: FSDirectoryHandle[] = [rootHandle];
  let cur = rootHandle;
  for (const seg of segments) {
    try {
      cur = await cur.getDirectoryHandle(seg, { create: false });
      stack.push(cur);
    } catch {
      return null;
    }
  }
  return stack;
}

/**
 * Suggests a sensible parent root path from a host's defaultLocalDir
 * (e.g. "C:\Users\tad\tn\UniServerZ\www\modules" -> "C:\Users\tad\tn\UniServerZ\www").
 */
export function suggestParentPath(localDir?: string): string {
  if (!localDir) return '';
  const trimmed = localDir.trim().replace(/[\\/]+$/, '');
  const idx = Math.max(trimmed.lastIndexOf('\\'), trimmed.lastIndexOf('/'));
  if (idx <= 2) return trimmed;
  return trimmed.slice(0, idx);
}
