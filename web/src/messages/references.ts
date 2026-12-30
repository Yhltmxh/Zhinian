/** 消息只定位到本机签收记录。显示字段经过校验，打开后由任务页重新查询。 */
import { count, instant, invalid, record } from "../api.ts";
import { backupID } from "../tasks/backups.ts";
import { jobID } from "../tasks/jobs.ts";

/** 消息没有自己的任务状态与可执行命令。 */
export interface MessageRef {
  /** 任务号或备份签收号，整个清单中只出现一次。 */
  id: string;
  /** 试跑、归档或备份，必须与编号和事件匹配。 */
  kind: "demo" | "import" | "backup";
  /** 只有暂停归档和需人工核对的备份进入待办。 */
  event:
    "paused" | "review" | "completed" | "cancelled" | "verified" | "failed";
  /** 原进度的 UTC 更新时间，刷新不会改变。 */
  updated: string;
}

function reference(input: unknown, todo: boolean): MessageRef {
  if (!record(input) || Object.keys(input).length !== 4) return invalid();
  const { id, kind, event, updated } = input;
  if (!instant(updated)) return invalid();
  if (kind === "backup" && backupID(id)) {
    if (
      (todo && event === "review") ||
      (!todo && (event === "verified" || event === "failed"))
    ) {
      return { id, kind, event, updated };
    }
  } else if ((kind === "demo" || kind === "import") && jobID(id)) {
    if (
      (todo && kind === "import" && event === "paused") ||
      (!todo && (event === "completed" || event === "cancelled"))
    ) {
      return { id, kind, event, updated };
    }
  }
  return invalid();
}

/** 只交付一致的消息引用。一个来源无法核对时，不能保留该来源的旧条目或隔离计数。 */
export function messages(input: unknown) {
  if (!record(input) || Object.keys(input).length !== 6) return invalid();
  const { isolatedJobs, isolatedBackups, jobsUnavailable, backupsUnavailable } =
    input;
  if (
    !Array.isArray(input.todos) ||
    !Array.isArray(input.updates) ||
    !count(isolatedJobs) ||
    !count(isolatedBackups) ||
    typeof jobsUnavailable !== "boolean" ||
    typeof backupsUnavailable !== "boolean" ||
    (jobsUnavailable && isolatedJobs !== 0) ||
    (backupsUnavailable && isolatedBackups !== 0)
  )
    return invalid();
  const todos = input.todos.map((v: unknown) => reference(v, true));
  const updates = input.updates.map((v: unknown) => reference(v, false));
  const all = [...todos, ...updates];
  if (
    new Set(all.map((m) => m.id)).size !== all.length ||
    all.some((m) =>
      m.kind === "backup" ? backupsUnavailable : jobsUnavailable,
    )
  )
    return invalid();
  return {
    todos,
    updates,
    isolatedJobs,
    isolatedBackups,
    jobsUnavailable,
    backupsUnavailable,
  };
}

/** 仅含通过核对的待办、普通消息和两类来源各自的异常提示。 */
export type MessageList = ReturnType<typeof messages>;

/** 任何一种来源有缺失，清单和工作台计数都只能说明已核实的部分。 */
export function partialMessages(data: MessageList) {
  return (
    data.jobsUnavailable ||
    data.backupsUnavailable ||
    data.isolatedJobs > 0 ||
    data.isolatedBackups > 0
  );
}

/** 汇总仍需用户处理的记录。缺失来源时只说明已核实的数量，普通消息不触发提醒。 */
export function reminderBadge(data: MessageList | null) {
  if (!data?.todos.length) return null;
  const total = data.todos.length;
  const partial = partialMessages(data);
  return {
    text: total > 99 ? "99+" : String(total) + (partial ? "+" : ""),
    label: partial
      ? "已核实 " + total + " 条待办，部分记录暂时不可用"
      : total + " 条待办",
  };
}
