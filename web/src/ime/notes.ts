/** 笔记清单只帮助用户找到一篇原件。选材命令仅提交后台颁发的选择号与许可编号。 */
import {
  grantID,
  invalid,
  nonempty,
  record,
  request,
  Rejected,
} from "../api.ts";
import { sameHead } from "./versions.ts";
import { path } from "../archive/directories.ts";
import {
  decision,
  digest,
  permissions,
  receipt,
  type Head,
  type Permissions,
} from "../permissions.ts";

/** 选择号只在原目录读权下有效。 */
export interface NoteRef {
  /** 本篇的位置和版本选择号。 */ note: string;
  /** 主库阅读许可。 */ read: string;
}

/** 获准的单个属性，不能用文本或行号代替。 */
export interface FieldRef {
  /** 后台据原件、位置和字节颁发。 */ id: string;
  /** 仅用于这个属性的许可。 */ grant: string;
}

/** 用户勾选的是一篇笔记内有序的非空子集。 */
export interface Materials extends NoteRef {
  /** 保留原顺序，不含未勾选项。 */ fields: FieldRef[];
}

/** 可选择的单个显式属性，已有用途时避免重复授权。 */
export interface Available {
  /** 标签可有多条，标题至多一条。 */ kind: "title" | "tag";
  /** 原件位置不同的同值标签不合并。 */ id: string;
  /** 只按普通文字呈现。 */ text: string;
  /** 需与当前许可清单核对。 */ grant?: string;
}

/** 跳过项既没有文字也没有选择号。 */
export type Field =
  | Available
  | {
      /** 不可用的属性。 */ kind: "title" | "tag";
      /** 整项不可选的原因。 */ reason:
        "missing" | "limit" | "complex" | "link";
    };

/** 只在点击列出时调用。禁止在刷新或轮询时扫描整个主库。 */
export function noteList(value: unknown, h: Head) {
  if (
    !record(value) ||
    !sameHead(value.head, h) ||
    !Array.isArray(value.items) ||
    value.items.length > 20000
  )
    return invalid();
  const ids = new Set<string>();
  return value.items.map((item: unknown) => {
    if (
      !record(item) ||
      !digest(item.id) ||
      ids.has(item.id) ||
      !path(item.path)
    )
      return invalid();
    ids.add(item.id);
    return { id: item.id, path: item.path };
  });
}

/** 原件或任一已批准字段失权时整次撤下，不能只过滤掉该项。 */
export function allowed(q: NoteRef | Materials, status: Permissions) {
  return (
    status.grants.some(
      (g) =>
        g.id === q.read && g.source === "markdown" && g.collection === "vault",
    ) &&
    (!("fields" in q) ||
      (q.fields.length > 0 &&
        q.fields.every((f) =>
          status.grants.some(
            (g) => g.id === f.grant && g.source === "ime-note",
          ),
        )))
  );
}

/** 预览还要核对选择集合、顺序和每个字段对应的独立许可，不能被迟到的全量选项覆盖。 */
export function noteFields(
  value: unknown,
  q: NoteRef | Materials,
  status: Permissions,
): Field[] {
  if (
    !record(value) ||
    !sameHead(value.head, status.head) ||
    value.note !== q.note ||
    !allowed(q, status) ||
    !Array.isArray(value.fields) ||
    !value.fields.length ||
    value.fields.length > 65
  )
    return invalid();
  const selected = "fields" in q ? q.fields : undefined;
  if (selected && selected.length !== value.fields.length) return invalid();
  if (
    "simulation" in value &&
    (value.simulation !== true || selected?.length !== 2)
  )
    return invalid();
  const ids = new Set<string>();
  const grants = new Set<string>();
  return value.fields.map((v: unknown, i: number): Field => {
    if (!record(v)) return invalid();
    const { kind, id, text, reason, grant } = v;
    if (kind !== "tag" && (i > 0 || kind !== "title")) return invalid();
    if ("reason" in v) {
      if (
        selected ||
        "text" in v ||
        "id" in v ||
        "grant" in v ||
        (reason !== "complex" &&
          reason !== "link" &&
          reason !== "limit" &&
          reason !== "missing")
      )
        return invalid();
      return { kind, reason };
    }
    if (
      !digest(id) ||
      ids.has(id) ||
      !nonempty(text) ||
      text.trim() !== text ||
      /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(text) ||
      new TextEncoder().encode(text).length > (kind === "tag" ? 128 : 512)
    )
      return invalid();
    ids.add(id);
    if (selected && (selected[i]?.id !== id || selected[i]?.grant !== grant))
      return invalid();
    if (grant === undefined) return { kind, id, text };
    if (
      !grantID(grant) ||
      grants.has(grant) ||
      !status.grants.some(
        (g) =>
          g.id === grant && g.source === "ime-note" && g.collection === kind,
      )
    )
      return invalid();
    grants.add(grant);
    return { kind, id, text, grant };
  });
}

/** 确认一组明确勾选的单项用途。每项独立留据，前一授权之后有其他修订就停下。 */
export async function previewNote(
  token: string,
  status: Permissions,
  q: NoteRef,
  choices: Available[],
  valid: (checked: Permissions, id: string) => boolean,
  signal: AbortSignal,
) {
  let head = status.head;
  const fields: FieldRef[] = [];
  for (const f of choices) {
    let grant = f.grant;
    if (!grant) {
      if (!valid({ ...status, head }, q.read))
        throw new Rejected("主库权限已变化。");
      const cmd = { ...decision(head), ...q, field: f.id };
      const r = await receipt(
        await request("/api/ime/allow-field", token, cmd, signal),
        cmd,
      );
      if (r.current !== r.revision || r.revoked)
        throw new Rejected("词条用途已变化。");
      grant = r.id;
      head = { identity: head.identity, revision: r.revision };
    }
    fields.push({ id: f.id, grant });
  }
  const selection = { ...q, fields };
  const checked = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  if (
    !sameHead(checked.head, head) ||
    !allowed(selection, checked) ||
    !valid(checked, q.read)
  )
    throw new Rejected("许可已变化。");
  const response = await request(
    "/api/ime/materials",
    token,
    selection,
    signal,
  );
  const result = noteFields(response, selection, checked);
  const items = result.map((v, i) => {
    if (
      !("id" in v) ||
      v.text !== choices[i]?.text ||
      v.kind !== choices[i]?.kind ||
      !v.grant
    )
      return invalid();
    return { ...v, grant: v.grant };
  });
  return {
    selection,
    items,
    checked,
    simulation: record(response) && response.simulation === true,
  };
}
