/** 对照结果只含两版实际选用行。先核对双方读权、稳定编号和条数，再展示原文。 */
import { count, invalid, record } from "../api.ts";
import type { Permissions } from "../permissions.ts";
import type { Entry } from "./preview.ts";
import { parseRow, readable, sameHead, type VersionRef } from "./versions.ts";

/** 新增、修改和未变按本次顺序，移除按原版顺序。 */
export interface Changes {
  /** 新行或重新选用项。 */ added: Entry[];
  /** 保持编号的原文和编码变化。 */ changed: {
    /** 起点的选用行。 */ before: Entry;
    /** 本次同编号的选用行。 */ after: Entry;
  }[];
  /** 原来选用且本次不再输出的行。 */ removed: Entry[];
  /** 仍按原内容输出的行。 */ unchanged: Entry[];
}

/** 核验分类、编号和两端总数。未知部署基准不得调用此函数构造空差异。 */
export function difference(
  value: unknown,
  beforeCount: unknown,
  afterCount: unknown,
): Changes {
  if (
    !record(value) ||
    !count(beforeCount) ||
    beforeCount > 1000 ||
    !count(afterCount) ||
    afterCount > 1000
  )
    return invalid();
  const seen = new Set<string>();
  function next(v: unknown) {
    const row = parseRow(v);
    if (!row.selected || seen.has(row.id)) return invalid();
    seen.add(row.id);
    return row;
  }
  function rows(v: unknown) {
    if (!Array.isArray(v) || v.length > 1000) return invalid();
    return v.map(next);
  }
  if (!Array.isArray(value.changed) || value.changed.length > 1000)
    return invalid();
  const changed = value.changed.map((v: unknown) => {
    if (!record(v)) return invalid();
    const before = next(v.before);
    const after = parseRow(v.after);
    if (
      !after.selected ||
      before.id !== after.id ||
      before.kind !== after.kind ||
      (before.text === after.text && before.code === after.code)
    )
      return invalid();
    return { before, after };
  });
  const added = rows(value.added),
    removed = rows(value.removed),
    unchanged = rows(value.unchanged);
  const retained = changed.length + unchanged.length;
  if (
    retained + added.length !== afterCount ||
    retained + removed.length !== beforeCount
  )
    return invalid();
  return { added, changed, removed, unchanged };
}

/** 选择与结果逐端核对，防止将较早一对版本的比较错放到当前页。 */
export function comparison(
  v: unknown,
  status: Permissions,
  revision: number,
  from: VersionRef,
  to: VersionRef,
): Changes {
  if (
    !record(v) ||
    !sameHead(v.head, status.head) ||
    v.revision !== revision ||
    from.version === to.version ||
    !readable(status, from) ||
    !readable(status, to) ||
    !record(v.from) ||
    v.from.version !== from.version ||
    v.from.read !== from.read ||
    !record(v.to) ||
    v.to.version !== to.version ||
    v.to.read !== to.read
  )
    return invalid();
  return difference(v.changes, v.beforeCount, v.afterCount);
}
