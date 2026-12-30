/** 提醒是本机显示偏好，与许可决定和消息状态分别核对。 */
import { count, invalid, record } from "../api.ts";

/** 初始关闭，只有切换才增加修订。后台无需提供任何许可或命令键。 */
export function reminderSettings(input: unknown) {
  if (!record(input) || Object.keys(input).length !== 2) return invalid();
  const { enabled, revision } = input;
  if (
    typeof enabled !== "boolean" ||
    !count(revision) ||
    enabled !== (revision % 2 === 1)
  )
    return invalid();
  return { enabled, revision };
}

/** 回执必须与本次决定一致，不能用另一个页面更晚的设置证明本次命令已经提交。 */
export function reminderResult(
  input: unknown,
  expected: {
    /** 当前开关的目标值。 */
    enabled: boolean;
    /** 看到的上一个偏好修订，不使用许可修订。 */
    expectedRevision: number;
  },
) {
  const v = reminderSettings(input);
  if (
    v.enabled !== expected.enabled ||
    v.revision !== expected.expectedRevision + 1
  )
    return invalid();
  return v;
}
