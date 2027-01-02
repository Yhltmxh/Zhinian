/** 版本、保存预览和导出共用的行校验。展示需要的出处不进入整表上传。 */
import { count, invalid, nonempty, record } from "../api.ts";
import { digest } from "../permissions.ts";

/** 原建议由后台核准，功能内编辑或复制只能更改当前行。 */
export interface Origin {
  /** 未保存时为当前进程签发的临时凭据，已保存时为原行号。 */ reference: string;
  /** 处理步骤号。 */ id: string;
  /** 本批序号，从 1 起。 */ item: number;
  /** 各展示位置都要区分正式建议、本机试用与本地挑选。 */ mode:
    "local" | "sample" | "offline" | "live";
  /** 允许查看的完整出处。 */ source: string;
  /** 初始原文。 */ text: string;
  /** 最初建议的拼音或短码，缺码时为空。 */ code: string;
}

/** 编辑状态只保留在本页，ID 不随筛选、修改或排除改变。 */
export interface Entry {
  /** 临时新增时由本页随机生成。 */ id: string;
  /** 决定适用的编码规则。 */ kind: "word" | "phrase";
  /** 保留原始字符，校验失败不自动修剪。 */ text: string;
  /** 分音节小写拼音或连续短码。 */ code: string;
  /** 附加展示信息仅存于本页，预览只提交 reference。 */ origin?: Origin;
  /** 排除行仍要接受校验。 */ selected: boolean;
}

/** 校验行的基本类型和标识，词表拼写与字节生成由后台负责。 */
export function parseRow(v: unknown): Entry {
  const row = parseEditableRow(v);
  if (!row.text || !row.code) return invalid();
  return row;
}

/** 待更正行仍按原值展示，允许缺码或空词面。不可替代已保存行的完整校验。 */
export function parseEditableRow(v: unknown): Entry {
  if (
    !record(v) ||
    typeof v.id !== "string" ||
    !/^[0-9a-f]{32}$/.test(v.id) ||
    (v.kind !== "word" && v.kind !== "phrase") ||
    typeof v.selected !== "boolean" ||
    typeof v.text !== "string" ||
    typeof v.code !== "string" ||
    /[\t\r\n\u0000]/u.test(v.text + v.code)
  )
    return invalid();
  const { id, kind, selected, text, code } = v;
  return { id, kind, selected, text, code };
}

/** 行号必须对应本版中唯一的行。来源原文按原建议校验，允许用户已改写当前行。 */
export function withOrigins(rows: Entry[], traces: unknown) {
  if (!Array.isArray(traces) || !traces.length || traces.length > rows.length)
    return invalid();
  const refs = new Map<string, Origin>();
  for (const t of traces) {
    if (!record(t)) return invalid();
    const { row, id, item, mode, source, text, code } = t;
    if (
      typeof row !== "string" ||
      refs.has(row) ||
      !digest(id) ||
      !count(item) ||
      item < 1 ||
      item > 32 ||
      (mode !== "local" &&
        mode !== "sample" &&
        mode !== "offline" &&
        mode !== "live") ||
      !nonempty(source) ||
      !nonempty(text) ||
      !source.includes(text) ||
      typeof code !== "string" ||
      !/^[a-z ]{0,256}$/u.test(code) ||
      (mode === "local" && (code !== "" || item !== 1))
    )
      return invalid();
    refs.set(row, { reference: row, id, item, mode, source, text, code });
  }
  const result = rows.map((r) => {
    const origin = refs.get(r.id);
    if (!origin) return r;
    refs.delete(r.id);
    return { ...r, origin };
  });
  if (refs.size) return invalid();
  return result;
}

/** 构造临时接收的最小输入，不携带原始出处、原建议或额外界面状态。 */
export function wireRows(rows: Entry[]) {
  return rows.map(({ id, kind, text, code, selected, origin }) => {
    if (
      (id.startsWith("s") &&
        (!origin || id.slice(1, 33) !== origin.reference.slice(0, 32))) ||
      (!id.startsWith("s") && origin && id !== origin.reference)
    )
      return invalid();
    return {
      id,
      kind,
      text,
      code,
      selected,
      ...(origin ? { origin: origin.reference } : {}),
    };
  });
}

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

// 已存行号不得改换，新增行由后台另编稳定号。每组的行序、文字和编码必须属于本页。
function match(row: Entry | undefined, expected: Entry, keepID = true) {
  if (
    !row ||
    (keepID && row.id !== expected.id) ||
    row.kind !== expected.kind ||
    row.text !== expected.text ||
    row.code !== expected.code
  )
    return invalid();
}

/** 本页知道编辑起点，不允许响应将别的版本的差异拼到本次核对中。 */
export function draftChanges(raw: unknown, original: Entry[], rows: Entry[]) {
  const before = original.filter((r) => r.selected),
    after = rows.filter((r) => r.selected);
  const changes = difference(raw, before.length, after.length);
  const saved = new Set(original.map((r) => r.id));
  const prior = new Map(before.map((r) => [r.id, r]));
  let a = 0,
    c = 0,
    u = 0,
    d = 0;
  for (const row of after) {
    const old = prior.get(row.id);
    if (!old) {
      const added = changes.added[a++];
      if (added && !saved.has(row.id) && saved.has(added.id)) return invalid();
      match(added, row, saved.has(row.id));
    } else if (
      row.kind === old.kind &&
      row.code === old.code &&
      row.text === old.text
    ) {
      match(changes.unchanged[u++], row);
    } else {
      const change = changes.changed[c++];
      match(change?.before, old);
      match(change?.after, row);
    }
    prior.delete(row.id);
  }
  for (const row of prior.values()) match(changes.removed[d++], row);
  return changes;
}
