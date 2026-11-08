/**
 * ZIP 打包器（store-only / 不压缩；零依赖，全 Uint8Array 拼装）。
 *
 * 【导出专项 2026-11-05】素材包 ZIP 用：PNG 本身已是 Deflate 压缩格式，二次
 * 压缩收益趋零，故实现 store-only（method=0）——结构最简、无压缩库依赖。
 *
 * 结构（PKWARE APPNOTE.TXT）：
 *   [Local File Header + 文件数据] × N
 *   [Central Directory Header] × N
 *   [End Of Central Directory（EOCD）]
 * 要点：
 *  - CRC-32 查表法（IEEE 反射多项式 0xEDB88320）；
 *  - 通用标志 bit 11（0x0800）= 文件名 UTF-8（素材包文件名含中文 label）；
 *  - 时间戳为 DOS 时间（本地时区，秒按 2s 粒度取整；年份钳 ≥1980）；
 *  - 32 字节内偏移字段足够（素材包远小于 4GB，不产 ZIP64）；
 *  - 条目名统一 '/' 分隔、去前导 '/'（zip 无绝对路径语义）。
 */

/** ZIP 条目（name 用 '/' 路径分隔；bytes 为文件原始内容） */
export interface ZipEntry {
  readonly name: string;
  readonly bytes: Uint8Array;
}

/* ==================== CRC-32（查表法） ==================== */

/** 256 项查表：table[n] = 反射多项式 0xEDB88320 的 n 阶余式 */
const CRC_TABLE: readonly number[] = (() => {
  const table = new Array<number>(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    table[n] = c >>> 0;
  }
  return table;
})();

/** CRC-32（ZIP/PNG 同款 IEEE CRC；已知向量：'123456789' → 0xCBF43926） */
export function crc32(bytes: Uint8Array): number {
  let c = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) {
    c = CRC_TABLE[(c ^ bytes[i]!) & 0xff]! ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

/* ==================== DOS 时间戳 ==================== */

/** ZIP 的 DOS 日期：((年−1980)<<9) | (月<<5) | 日（年钳 ≥1980） */
function dosDateOf(t: Date): number {
  const year = Math.max(1980, t.getFullYear());
  return (((year - 1980) & 0x7f) << 9) | (((t.getMonth() + 1) & 0x0f) << 5) | (t.getDate() & 0x1f);
}

/** ZIP 的 DOS 时间：(时<<11) | (分<<5) | (秒/2)（DOS 秒粒度 2s） */
function dosTimeOf(t: Date): number {
  return ((t.getHours() & 0x1f) << 11) | ((t.getMinutes() & 0x3f) << 5) | ((t.getSeconds() >> 1) & 0x1f);
}

/* ==================== 打包 ==================== */

/** 条目名规范化：'\\'→'/'、去前导 '/'（zip 条目无绝对路径）；再编 UTF-8 字节 */
function nameBytesOf(name: string): Uint8Array {
  const cleaned = name.replace(/\\/g, '/').replace(/^\/+/, '');
  return new TextEncoder().encode(cleaned);
}

/** 计算全部条目字节数并一次性拼装 ZIP（store-only；本地头 30B + 名 + 数据，
 *  中央头 46B + 名，EOCD 22B） */
export function buildZip(entries: readonly ZipEntry[], timestamp: Date = new Date()): Uint8Array {
  const items = entries.map((e) => {
    const name = nameBytesOf(e.name);
    const bytes = e.bytes;
    return { name, bytes, crc: crc32(bytes), size: bytes.length };
  });
  const dosTime = dosTimeOf(timestamp);
  const dosDate = dosDateOf(timestamp);

  let localSize = 0;
  for (const it of items) localSize += 30 + it.name.length + it.size;
  let cdSize = 0;
  for (const it of items) cdSize += 46 + it.name.length;
  const total = localSize + cdSize + 22;

  const out = new Uint8Array(total);
  const view = new DataView(out.buffer);
  let off = 0;

  /* --- Local File Header × N + 数据（sig 'PK\x03\x04'） --- */
  const localOffsets: number[] = [];
  for (const it of items) {
    localOffsets.push(off);
    view.setUint32(off, 0x04034b50, true); // 签名
    view.setUint16(off + 4, 20, true); // version needed（2.0：store 目录支持）
    view.setUint16(off + 6, 0x0800, true); // 通用标志：bit 11 = 文件名 UTF-8
    view.setUint16(off + 8, 0, true); // 压缩方法 0 = store
    view.setUint16(off + 10, dosTime, true);
    view.setUint16(off + 12, dosDate, true);
    view.setUint32(off + 14, it.crc, true);
    view.setUint32(off + 18, it.size, true); // 压缩后大小（store = 原大小）
    view.setUint32(off + 22, it.size, true); // 未压缩大小
    view.setUint16(off + 26, it.name.length, true);
    view.setUint16(off + 28, 0, true); // extra 长度
    off += 30;
    out.set(it.name, off);
    off += it.name.length;
    out.set(it.bytes, off);
    off += it.size;
  }

  /* --- Central Directory × N（sig 'PK\x01\x02'） --- */
  const cdStart = off;
  for (let i = 0; i < items.length; i++) {
    const it = items[i]!;
    view.setUint32(off, 0x02014b50, true); // 签名
    view.setUint16(off + 4, 20, true); // version made by（DOS / 2.0）
    view.setUint16(off + 6, 20, true); // version needed
    view.setUint16(off + 8, 0x0800, true); // 通用标志：UTF-8 名（与本地头一致）
    view.setUint16(off + 10, 0, true); // 压缩方法 0 = store
    view.setUint16(off + 12, dosTime, true);
    view.setUint16(off + 14, dosDate, true);
    view.setUint32(off + 16, it.crc, true);
    view.setUint32(off + 20, it.size, true);
    view.setUint32(off + 24, it.size, true);
    view.setUint16(off + 28, it.name.length, true);
    view.setUint16(off + 30, 0, true); // extra 长度
    view.setUint16(off + 32, 0, true); // 注释长度
    view.setUint16(off + 34, 0, true); // 起始盘号
    view.setUint16(off + 36, 0, true); // 内部属性
    view.setUint32(off + 38, 0, true); // 外部属性
    view.setUint32(off + 42, localOffsets[i]!, true); // 对应本地头偏移
    off += 46;
    out.set(it.name, off);
    off += it.name.length;
  }
  const cdSizeActual = off - cdStart;

  /* --- EOCD（sig 'PK\x05\x06'） --- */
  view.setUint32(off, 0x06054b50, true);
  view.setUint16(off + 4, 0, true); // 本盘号
  view.setUint16(off + 6, 0, true); // 中央目录起始盘号
  view.setUint16(off + 8, items.length, true); // 本盘条目数
  view.setUint16(off + 10, items.length, true); // 总条目数
  view.setUint32(off + 12, cdSizeActual, true);
  view.setUint32(off + 16, cdStart, true);
  view.setUint16(off + 20, 0, true); // 注释长度
  off += 22;

  if (off !== total) throw new Error(`ZIP 拼装长度不符：${off} ≠ ${total}`); // 防御（理论不可达）
  return out;
}
