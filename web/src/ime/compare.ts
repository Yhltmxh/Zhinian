/** 对照结果只含两版实际选用行。先核对双方读权、稳定编号和条数，再展示原文。 */
import { invalid, record } from "../api.ts";
import type { Permissions } from "../permissions.ts";
import { difference, type Changes } from "./rows.ts";
import { readable, sameHead, type VersionRef } from "./versions.ts";
export type { Changes } from "./rows.ts";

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
