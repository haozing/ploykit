/**
 * 场景文档库（IndexedDB）——多文档本地持久化的唯一存储收口（2026-11-08 多文档库设计 §一）。
 *
 * 职责边界：本模块是一层"诚实的薄封装"——只管 IDB 的开库/存取/错误翻译，不认识
 * ProjectDoc 内容（doc 字段原样透传 unknown），也不做业务语义（草稿门/自动保活/
 * lastDocId 的写入时机都在 main.ts）。为什么选 IDB 不选 localStorage：多文档必然
 * 带缩略图与更多记录，localStorage 5MB 会被 dataURL 吃爆且同步写卡主线程。
 *
 * 容错契约（设计 §六）：存储是 best-effort 增强，绝不阻断编辑。IDB 不可用
 * （隐私模式/被禁）时所有方法 reject PersistenceError('unavailable')，调用方
 * （main/boot）捕获后降级为"本会话内存可用、不持久"。坏记录（loadScene 拒载）
 * 是打开时的业务层失败，不在此层——本层只保证"存进去什么、读出来还是什么"。
 *
 * 测试注入：IDB 工厂从 globalThis.indexedDB 在**操作时**惰性读取（不模块加载期
 * 缓存）——vitest（node 环境）可用 fake-indexeddb 的 IDBFactory 每测试替换，
 * 各测试拿到全新空库。
 *
 * 实现注记：连接在实例首个操作时惰性 open 并缓存（openPersistence 每次调用
 * 独立实例，各持一条连接；unavailable 等不可恢复失败同样缓存——破库不会自愈，
 * 同实例重试无益）；写操作以**事务 complete** 为准 resolve（request.success 只
 * 代表请求被受理，quota 类失败要到提交才暴露）；开库路径的失败（indexedDB 缺失
 * /open 报错/同步抛出）一律 'unavailable'，事务与请求失败按 error.name 翻译
 * 'quota'|'unknown'，原错误挂 cause，message 带操作与 key 上下文。
 */
/* ==================== 记录类型 ==================== */

/** 来源（列表徽标 + 「重置为模板」波次 2 用） */
export interface SceneDocOrigin {
  kind: 'template' | 'import' | 'blank';
  /** template 来源的项目文档 URL（归一化绝对 URL） */
  url?: string;
  /** 展示用标签（如「demo」「房间 A」） */
  label?: string;
}

/** 文档库一条记录 = 一份可独立还原的场景文档（多文档库设计 §一）。
 *  doc 就是标准 ProjectDoc 原始 JSON（scene 字段为引擎 serializeScene 产物，
 *  schemaVersion 自带）——恢复 = normalizeProject → applyProject，与 ?project=
 *  启动完全同链路；将来引擎 schema 升级由 loadScene 迁移链自动吃掉旧档。 */
export interface SceneDocRecord {
  id: string;
  title: string;
  createdAt: number;
  updatedAt: number;
  origin: SceneDocOrigin;
  doc: unknown;
  /** 缩略图 dataURL（波次 2 产出；波次 1 记录上可缺省，列表显示占位色块） */
  thumb?: string;
  envelopeVersion: 1;
}

/* ==================== 常量 ==================== */

export const DB_NAME = 'layerscape-editor';
export const DB_VERSION = 1;

/** 信封自己的版本（scene 深层版本由引擎 SceneDocument.schemaVersion + 迁移链管，
 *  这里只管记录形状本身的演进） */
export const ENVELOPE_VERSION = 1;

/** meta 键：上次打开的文档 id（boot 无参启动恢复用） */
export const META_LAST_DOC_ID = 'lastDocId';

/** docs 存储 keyPath（每条 SceneDocRecord.id） */
const STORE_DOCS = 'docs';
/** meta 存储 keyPath（每条 { key, value }） */
const STORE_META = 'meta';

/* ==================== 错误 ==================== */

export type PersistenceErrorCode = 'unavailable' | 'quota' | 'unknown';

/** 存储层唯一错误类型：调用方按 code 分诊（unavailable=降级不重试 /
 *  quota=提示用户导出或清理 / unknown=best-effort 吞掉）。 */
export class PersistenceError extends Error {
  readonly code: PersistenceErrorCode;
  constructor(code: PersistenceErrorCode, message: string, cause?: unknown) {
    super(cause === undefined ? message : `${message}（原因：${cause instanceof Error ? cause.message : String(cause)}）`);
    this.name = 'PersistenceError';
    this.code = code;
  }
}

/* ==================== 输入 ==================== */

/** createDoc 输入（id/createdAt/updatedAt/envelopeVersion 由本层生成；
 *  now 仅供测试注入时钟——省略即 Date.now()） */
export interface CreateDocInput {
  title?: string;
  origin: SceneDocOrigin;
  /** 原始 ProjectDoc（含 background/assets/scene）——原样透传，本层不校验 */
  doc: unknown;
  thumb?: string;
  now?: number;
}

/* ==================== API ==================== */

export interface PersistenceApi {
  /** 新建记录：生成 id（crypto.randomUUID，异常环境回退时间+随机）、缺省标题
   *  「未命名场景」、envelopeVersion=ENVELOPE_VERSION；返回完整记录。 */
  createDoc(input: CreateDocInput): Promise<SceneDocRecord>;
  /** 整条覆盖写（updatedAt 由调用方维护——时间语义归业务层，本层不做手续）。
   *  rec.id 必须已存在（不存在照样写入 = upsert，语义从简）。 */
  putDoc(rec: SceneDocRecord): Promise<void>;
  /** 读单条；不存在返回 null（不报错——"没存过"是正常态）。 */
  readDoc(id: string): Promise<SceneDocRecord | null>;
  /** 全量列表，updatedAt 降序（新在前）。 */
  listDocs(): Promise<SceneDocRecord[]>;
  /** 删除单条（幂等：删不存在的 id 不报错）。 */
  deleteDoc(id: string): Promise<void>;
  /** 读 meta；缺省返回 null。 */
  getMeta<T = unknown>(key: string): Promise<T | null>;
  /** 写 meta（upsert）。 */
  setMeta(key: string, value: unknown): Promise<void>;
}

/**
 * 打开文档库 API（每次调用返回独立实例；IDB 连接惰性建立、复用于后续操作）。
 * indexedDB 在 globalThis 上缺失（隐私模式/被禁/node）时返回的 API 所有方法
 * reject PersistenceError('unavailable')——调用方据此降级，本层不静默假装成功。
 */
export function openPersistence(): PersistenceApi {
  return new IdbPersistence();
}

/* ==================== 实现（模块内私有，不在契约面） ==================== */

/** 读 globalThis.indexedDB：**操作时**读取、绝不缓存到模块级——lib.dom 把
 *  indexedDB 声明成必有，而 node/隐私模式运行时是 undefined，契约要求缺失 →
 *  unavailable，所以按真实形状（可选）读；测试每例换新 IDBFactory 也即时生效。 */
function currentFactory(): IDBFactory | undefined {
  return (globalThis as { indexedDB?: IDBFactory }).indexedDB;
}

/** id 生成：优先 crypto.randomUUID（现代浏览器安全上下文 / Node ≥14.17 皆有）；
 *  不可用（非安全上下文/被剥除）回退 时间戳36进制-随机10位。为什么不把 crypto
 *  升级成硬依赖：降级环境也要能建文档，id 唯一性靠「熵 + 时间单调」兜底即可。 */
function generateId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** 从失败事件取原始错误：DOM 约定 event.target 即发起者（request 或事务——二者
 *  都有 .error: DOMException|null）。取不到时回退事件本身，保证 cause 总有东西
 *  可挂（至少能从 message 看出是哪一路失败）。 */
function eventCause(event: Event): unknown {
  const target = event.target as { error?: unknown } | null;
  return target?.error ?? event;
}

/** 统一错误翻译：QuotaExceededError → 'quota'（用户可操作：导出/清理腾空间），
 *  其余 → 'unknown'（best-effort 吞掉）。为什么不细分更多错误名：调用方分诊只有
 *  三态（见 PersistenceError 注释），更细的 DOMException 名对 UI 不可操作。
 *  message 带操作名与 key 上下文（哪个操作、哪条记录炸了），原错误挂 cause。 */
function toPersistenceError(op: string, key: string | undefined, cause: unknown): PersistenceError {
  const name = (cause as { name?: unknown } | null | undefined)?.name;
  const code: PersistenceErrorCode = name === 'QuotaExceededError' ? 'quota' : 'unknown';
  const where = key === undefined ? '' : `（key: '${key}'）`;
  return new PersistenceError(code, `${op} 失败${where}`, cause);
}

/** 单实例持久化实现：一条长连接 + 惰性开库。openPersistence 每次调用 new 一个
 *  ——「每次调用返回独立实例」落地为各实例互不共享 dbPromise（连接独立）。 */
class IdbPersistence implements PersistenceApi {
  /** 开库缓存：首个操作建立后复用同一连接——IDB open 是带升级协议的异步操作，
   *  每个操作都开库既慢、又会在多标签页下放大 blocked 机会。含失败缓存：
   *  unavailable 等不可恢复态也留在缓存里，同一实例的后续操作沿用同一结论。 */
  private dbPromise: Promise<IDBDatabase> | null = null;

  /** 惰性开库：onupgradeneeded 里建 docs(keyPath 'id') 与 meta(keyPath 'key')
   *  两个 store（只在建库/版本升级时跑；contains 守护是将来 DB_VERSION 升档时
   *  防重建的惯用护栏）。开库失败（缺失/open 报错/同步抛出）一律 'unavailable'
   *  ——连接都没有，quota/unknown 的分诊无从谈起。 */
  private open(): Promise<IDBDatabase> {
    if (this.dbPromise) return this.dbPromise;
    const factory = currentFactory();
    if (!factory) {
      this.dbPromise = Promise.reject(
        new PersistenceError(
          'unavailable',
          `open 失败（db: '${DB_NAME}'）：globalThis.indexedDB 不可用（隐私模式/被禁用/node）`,
        ),
      );
      return this.dbPromise;
    }
    this.dbPromise = new Promise<IDBDatabase>((resolve, reject) => {
      let req: IDBOpenDBRequest;
      try {
        req = factory.open(DB_NAME, DB_VERSION);
      } catch (err) {
        reject(new PersistenceError('unavailable', `open 失败（db: '${DB_NAME}'）：indexedDB.open 同步抛出`, err));
        return;
      }
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(STORE_DOCS)) {
          db.createObjectStore(STORE_DOCS, { keyPath: 'id' });
        }
        if (!db.objectStoreNames.contains(STORE_META)) {
          db.createObjectStore(STORE_META, { keyPath: 'key' });
        }
      };
      req.onsuccess = () => {
        // 为什么不挂 onversionchange/onblocked 收尾：DB_VERSION 是编译期常量、
        // 本应用无多版本共存场景；blocked 只会挂起 promise 直到解锁（从简基调）。
        resolve(req.result);
      };
      req.onerror = (event) => {
        reject(new PersistenceError('unavailable', `open 失败（db: '${DB_NAME}'）`, eventCause(event)));
      };
    });
    return this.dbPromise;
  }

  /** 读路径：readonly 事务 + 单请求，request.success 即 resolve——读一致性由
   *  IDB 的快照语义保证，不必等事务 complete（契约只对写路径要求提交确认）。
   *  事务创建/发起请求的同步抛出（连接已关闭、DataCloneError 类）也翻译成
   *  PersistenceError——「所有方法只 reject PersistenceError」无例外。
   *  事务级兜底（2026-11-08 P2 修复）：请求 success 后事务仍可能 abort（连接
   *  中途被杀等）——没有事务级监听时 promise 永挂，调用方（抽屉按钮在途锁）
   *  会被卡死。请求级与事务级都挂：谁先到谁 settle，重复 reject 是 no-op。 */
  private async readOne<T>(
    op: string,
    key: string | undefined,
    storeName: string,
    run: (store: IDBObjectStore) => IDBRequest<T>,
  ): Promise<T> {
    const db = await this.open();
    let tx: IDBTransaction;
    try {
      tx = db.transaction(storeName, 'readonly');
    } catch (err) {
      throw toPersistenceError(op, key, err);
    }
    let req: IDBRequest<T>;
    try {
      req = run(tx.objectStore(storeName));
    } catch (err) {
      throw toPersistenceError(op, key, err);
    }
    return new Promise<T>((resolve, reject) => {
      tx.onabort = () => reject(toPersistenceError(op, key, tx.error ?? undefined));
      tx.onerror = (event) => reject(toPersistenceError(op, key, eventCause(event)));
      req.onsuccess = () => resolve(req.result);
      req.onerror = (event) => reject(toPersistenceError(op, key, eventCause(event)));
    });
  }

  /** 写路径：readwrite 事务，**等事务 complete 才 resolve**——request.success
   *  只代表请求被受理，quota 冲突等失败要到提交时才暴露。错误监听挂事务而非
   *  逐请求：请求失败的 error 事件会冒泡到事务并触发 abort，tx.error 保留原始
   *  DOMException（name 供 quota 分诊），一套 handler 覆盖单/多请求两种形态。 */
  private async write(
    op: string,
    key: string | undefined,
    storeName: string,
    run: (store: IDBObjectStore) => void,
  ): Promise<void> {
    const db = await this.open();
    let tx: IDBTransaction;
    try {
      tx = db.transaction(storeName, 'readwrite');
    } catch (err) {
      throw toPersistenceError(op, key, err);
    }
    const store = tx.objectStore(storeName);
    return new Promise<void>((resolve, reject) => {
      tx.oncomplete = () => resolve();
      tx.onerror = (event) => reject(toPersistenceError(op, key, eventCause(event)));
      tx.onabort = () => reject(toPersistenceError(op, key, tx.error ?? undefined));
      try {
        run(store); // 同步发起请求（put 遇不可克隆值在此抛 DataCloneError）
      } catch (err) {
        reject(toPersistenceError(op, key, err)); // 空事务随后自然 commit/abort，均已无影响
      }
    });
  }

  async createDoc(input: CreateDocInput): Promise<SceneDocRecord> {
    const now = input.now ?? Date.now();
    const rec: SceneDocRecord = {
      id: generateId(),
      title: input.title ?? '未命名场景',
      createdAt: now,
      updatedAt: now, // 新建即更新：createdAt === updatedAt（时钟可注入，归测试/调用方）
      origin: input.origin,
      doc: input.doc, // 原样透传——structured clone 天然支持任意普通 JSON，本层零加工
      ...(input.thumb !== undefined ? { thumb: input.thumb } : {}),
      envelopeVersion: ENVELOPE_VERSION,
    };
    await this.putRecord('createDoc', rec);
    return rec;
  }

  /** put 收口（createDoc / putDoc 共用，差别只在报错上下文的操作名） */
  private putRecord(op: string, rec: SceneDocRecord): Promise<void> {
    return this.write(op, rec.id, STORE_DOCS, (store) => {
      store.put(rec); // 整条覆盖：keyPath 主键即 rec.id，upsert 语义从简
    });
  }

  async putDoc(rec: SceneDocRecord): Promise<void> {
    await this.putRecord('putDoc', rec);
  }

  async readDoc(id: string): Promise<SceneDocRecord | null> {
    // 受控断言（get 返回 any）：库内记录只由本层写入、形状即 SceneDocRecord，
    // 本层不做读时校验——「存进去什么、读出来还是什么」；坏记录的业务拒载在
    // loadScene（模块头职责边界）。
    const rec = await this.readOne<SceneDocRecord | undefined>('readDoc', id, STORE_DOCS, (store) => store.get(id));
    return rec ?? null; // 「没存过」是正常态：null 不报错
  }

  async listDocs(): Promise<SceneDocRecord[]> {
    const all = await this.readOne<SceneDocRecord[]>('listDocs', undefined, STORE_DOCS, (store) => store.getAll());
    // 内存排序（百级记录量不值一个 IDBIndex，契约从简）；sort 稳定——updatedAt
    // 相同时保持键序，「新在前」不受同刻新建的成批文档扰动。
    return all.sort((a, b) => b.updatedAt - a.updatedAt);
  }

  async deleteDoc(id: string): Promise<void> {
    // delete 不存在的 key 是原生 no-op 成功——幂等性由 IDB 语义直接给出，
    // 无需「先查后删」（先查后删反而引入竞态）。
    await this.write('deleteDoc', id, STORE_DOCS, (store) => {
      store.delete(id);
    });
  }

  async getMeta<T = unknown>(key: string): Promise<T | null> {
    const row = await this.readOne<{ key: string; value?: T }>('getMeta', key, STORE_META, (store) => store.get(key));
    return row?.value ?? null;
  }

  async setMeta(key: string, value: unknown): Promise<void> {
    await this.write('setMeta', key, STORE_META, (store) => {
      store.put({ key, value }); // value 原样透传（含 undefined——getMeta 侧 ?? 归一为 null）
    });
  }
}
