/** 对话、意图理解和笔记建议共用同一用量口径。 */
import { tokenCount, type totals } from "./jobs.ts";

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
