/** 按原任务接手离线结果。查询不扩大阅读范围，不代替用户保存结果或补发任务。 */
import { invalid, record, request, Rejected } from "../api.ts";
import { candidates } from "../ime/candidates.ts";
import { noteFields } from "../ime/notes.ts";
import type { ReviewScope } from "../ime/useReview.ts";
import type { History } from "../ime/versions.ts";
import type { Permissions } from "../permissions.ts";
import { selectionFor } from "./jobs.ts";

/** 候选与原件分开取回，同一权限修订下核对两次响应，撤权或离页立即丢弃。 */
export async function resumeReview(
  token: string,
  task: string,
  checked: Permissions,
  list: History,
  current: ReturnType<ReviewScope["access"]["watch"]>,
  signal: AbortSignal,
) {
  const against = {
    version: list.revision,
    read: list.versions[0]?.read ?? "",
  };
  const batch = await request(
    "/api/ime/model-candidates",
    token,
    { job: task, against },
    signal,
  );
  const selection = selectionFor(batch, task, checked);
  function verify() {
    if (signal.aborted || !current(checked, selection.read))
      throw new Rejected("笔记许可已变化，请重新接手。");
  }
  verify();
  const raw = await request("/api/ime/materials", token, selection, signal);
  verify();
  if (!record(raw)) return invalid();
  const items = noteFields(raw, selection, checked).map((f) => {
    if (!("id" in f) || !f.grant) return invalid();
    return { ...f, grant: f.grant };
  });
  const query = { selection, against, mode: "offline" as const, task };
  const review = candidates(batch, query, items, checked);
  const simulation = raw.simulation === true;
  if (!review.saved && simulation === !!review.stagedUntil) return invalid();
  return {
    selection: { selection, items, checked, simulation },
    initial: { query, review, current },
  };
}
