/** 对话、意图理解和笔记建议共用同一用量口径。 */
import { tokenCount, type totals, type modelJobs } from "./jobs.ts";

/** 当前核账范围。 */
interface Props {
  /** 按回执核实的计数与三个维度。 */
  value: ReturnType<typeof totals>;
}

/** 展示同一次核账的三个 Token 维度，显式区分未知和送达不明。 */
export function Usage({ value }: Props) {
  return (
    <span className="model-usage">
      输入 {tokenCount(value.input)} · 输出 {tokenCount(value.output)} · 合计{" "}
      {tokenCount(value.total)}
      {value.uncertain > 0 && "（" + value.uncertain + " 次送达待核实）"}
    </span>
  );
}

/** 仅在用户展开原任务时显示本机核对依据。缺失的标识不从回答或尝试号推断。 */
export function ReceiptIDs({
  entry,
}: {
  /** 原尝试只含本机计算的摘要。 */ entry: ReturnType<
    typeof modelJobs
  >["usage"]["tasks"][number];
}) {
  if (!entry.requestDigest && !entry.responseDigest) return null;
  return (
    <div className="receipt-ids">
      {entry.requestDigest && (
        <p>
          请求标识摘要 <code>{entry.requestDigest}</code>
        </p>
      )}
      {entry.responseDigest && (
        <p>
          响应标识摘要 <code>{entry.responseDigest}</code>
        </p>
      )}
    </div>
  );
}
