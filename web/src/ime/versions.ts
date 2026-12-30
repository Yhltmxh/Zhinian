/** 版本清单不含正文。读版前后分别核对同一次阅读许可与当前修订。 */
import {
  count,
  grantID,
  instant,
  invalid,
  record,
  Rejected,
  request,
} from "../api.ts";
import {
  decision,
  expectedID,
  permissions,
  receipt,
  type Head,
  type Permissions,
} from "../permissions.ts";
import { parseTables, type Entry, type Preview } from "./preview.ts";

/** 只标识版本与读权。缺少读权也可浏览版本号。 */
export interface VersionRef {
  /** 不可变的保存版本。 */ version: number;
  /** 空字符串表示本版未获准阅读。 */ read: string;
}

/** 当前数据根下已经提交成功的版本。 */
export interface Version extends VersionRef {
  /** 本机保存时刻，排序只按版本号。 */ saved: string;
  /** 重建另存时单独提示，输出需要独立空目录。 */ rebuilt?: true;
}

/** 版本清单与权限列表必须能在同一时点核实。 */
export interface History {
  /** 获取版本清单时的策略修订。 */ head: Head;
  /** 编辑起始版本与此数不同就不能再保存。 */ revision: number;
  /** 最新版本在前。 */ versions: Version[];
}

/** 仅为本页获准阅读的原始版本，关闭后不恢复。 */
export interface Opened extends VersionRef, Omit<Preview, "grant" | "expires"> {
  /** 读取时的权限修订。 */ head: Head;
  /** 操作开始时的词表当前版本。 */ revision: number;
  /** 编辑保留原行 ID，含排除项。 */ rows: Entry[];
}

/** 后台结果必须绑定本页最近核对过的权限修订。 */
export function sameHead(value: unknown, head: Head) {
  return (
    record(value) &&
    value.identity === head.identity &&
    value.revision === head.revision
  );
}

/** 重新授权会换号，不能按相同版本恢复上一次已失效的正文。 */
export function readable(status: Permissions, ref: VersionRef) {
  return status.grants.some(
    (g) =>
      g.source === "ime" &&
      g.action === "read" &&
      g.imeVersion === ref.version &&
      g.id === ref.read,
  );
}

/** 不把缺项、乱序或权限不一致的清单当作空白词表。 */
export function history(value: unknown, status: Permissions): History {
  if (
    !record(value) ||
    !sameHead(value.head, status.head) ||
    !count(value.revision) ||
    !Array.isArray(value.versions) ||
    value.versions.length !== value.revision
  )
    return invalid();
  const revision = value.revision;
  const grants = new Map(
    status.grants
      .filter((g) => g.source === "ime" && g.action === "read")
      .map((g) => [g.imeVersion, g.id]),
  );
  const versions = value.versions.map((v: unknown, i: number): Version => {
    const version = revision - i;
    if (
      !record(v) ||
      v.version !== version ||
      ("rebuilt" in v && (v.rebuilt !== true || version === 1)) ||
      !instant(v.saved) ||
      typeof v.read !== "string" ||
      v.read !== (grants.get(version) ?? "")
    )
      return invalid();
    return {
      version,
      read: v.read,
      saved: v.saved,
      ...(v.rebuilt === true ? { rebuilt: true } : {}),
    };
  });
  return { head: status.head, revision, versions };
}

/** 校验行的基本类型和标识，词表拼写与字节生成由后台负责。 */
export function parseRow(v: unknown): Entry {
  if (
    !record(v) ||
    typeof v.id !== "string" ||
    !/^[0-9a-f]{32}$/.test(v.id) ||
    (v.kind !== "word" && v.kind !== "phrase") ||
    typeof v.selected !== "boolean" ||
    typeof v.text !== "string" ||
    typeof v.code !== "string" ||
    !v.text ||
    !v.code ||
    /[\t\r\n\u0000]/u.test(v.text + v.code)
  )
    return invalid();
  const { id, kind, selected, text, code } = v;
  return { id, kind, selected, text, code };
}

/** 核对所选版、读权、行号及独立文件，后台不能借打开版本交付别人的回执。 */
export function opened(
  v: unknown,
  status: Permissions,
  ref: VersionRef,
  revision: number,
): Opened {
  if (
    !record(v) ||
    !sameHead(v.head, status.head) ||
    v.version !== ref.version ||
    v.read !== ref.read ||
    !readable(status, ref) ||
    !count(v.revision) ||
    v.revision < ref.version ||
    v.revision !== revision ||
    !Array.isArray(v.rows) ||
    v.rows.length > 1000
  )
    return invalid();
  const rows = v.rows.map(parseRow);
  if (new Set(rows.map((row) => row.id)).size !== rows.length) return invalid();
  const tables = parseTables(v, rows);
  if (tables.errors.length) return invalid();
  return {
    head: status.head,
    revision: v.revision,
    rows,
    read: ref.read,
    ...tables,
  };
}

/** 为打开或比较单独核准一版。不读取正文，也不改变当前编辑。 */
export async function ensureReadable(
  token: string,
  status: Permissions,
  choice: VersionRef,
  current: (s: Permissions, id: string) => boolean,
  signal: AbortSignal,
) {
  let { read } = choice;
  const { version } = choice;
  let checked = status;
  const stale = () => new Rejected("本版权限已变化，请重新选择并打开。");
  if (!read) {
    const cmd = { ...decision(status.head), version };
    const r = await receipt(
      await request("/api/ime/read", token, cmd, signal),
      cmd,
    );
    if (r.revoked || r.revision !== r.current) throw stale();
    checked = permissions(
      await request("/api/permissions", token, undefined, signal),
    );
    if (
      checked.head.revision !== r.revision ||
      checked.head.identity !== status.head.identity
    )
      throw stale();
    read = r.id;
  }
  const ref = { read, version };
  if (!readable(checked, ref) || !current(checked, read) || signal.aborted)
    throw stale();
  return { checked, ref };
}

/** 再按复核后的许可另发只读请求。跨页刷新使在途读取失效。 */
export async function readVersion(
  token: string,
  status: Permissions,
  choice: VersionRef,
  revision: number,
  current: (s: Permissions, id: string) => boolean,
  signal: AbortSignal,
  replacing?: ReadonlySet<string>,
) {
  const { checked, ref } = await ensureReadable(
    token,
    status,
    choice,
    current,
    signal,
  );
  let latest = checked;
  if (replacing?.size) {
    // 撤回上次接收也会改变权限修订。此时另一页仍能撤销新来源。
    // 等待结束后再以原读权打开目标，核对失败则保留用户当前输入。
    await abandonRebuild(token, checked, replacing, signal);
    latest = permissions(
      await request("/api/permissions", token, undefined, signal),
    );
    if (
      latest.head.identity !== checked.head.identity ||
      latest.head.revision < checked.head.revision ||
      !readable(latest, ref) ||
      !current(latest, ref.read) ||
      signal.aborted
    )
      throw new Rejected("新来源的许可已变化，请重新选择并打开。");
  }
  const data = await request("/api/ime/open", token, ref, signal);
  if (!current(latest, ref.read) || signal.aborted)
    throw new Rejected("本版权限已变化，请重新选择并打开。");
  return opened(data, latest, ref, revision);
}

/** 保存只引用已核对的预览。结果不明时按历史核对，不自动发送第二次。 */
export async function saveVersion(
  token: string,
  status: Permissions,
  preview: Preview,
  keep: boolean,
  rebuild: boolean,
  signal: AbortSignal,
) {
  const cmd = {
    ...decision(status.head),
    grant: preview.grant,
    keep,
    ...(rebuild ? { rebuild: true } : {}),
  };
  if (Date.parse(preview.expires) <= Date.now())
    throw new Rejected("临时预览已到期，请重新预览。");
  const v = await request("/api/ime/save", token, cmd, signal);
  if (
    !record(v) ||
    v.version !== preview.version ||
    !grantID(v.grant) ||
    v.grant !== (await expectedID(cmd, "G"))
  )
    return invalid();
  return preview.version;
}

/** 后台可能已接收而回执丢失。取消时查询仍有效的许可，不能从页面有无预览推定是否已经释放。 */
export async function abandonRebuild(
  token: string,
  status: Permissions,
  owned: ReadonlySet<string>,
  signal: AbortSignal,
) {
  if (!owned.size) return;
  const fresh = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  if (
    fresh.head.identity !== status.head.identity ||
    fresh.head.revision < status.head.revision
  )
    return invalid();
  // 后台同一时刻只保留一批词表输入。其他页已另起草稿时不撤它的接收。
  const matches = fresh.grants.filter(
    (g) => g.source === "ime" && g.action === "collect" && owned.has(g.id),
  );
  if (matches.length > 1) return invalid();
  if (!matches[0]) return;
  const cmd = { ...decision(fresh.head), grant: matches[0].id };
  await receipt(
    await request("/api/permissions/revoke", token, cmd, signal),
    cmd,
  );
}
