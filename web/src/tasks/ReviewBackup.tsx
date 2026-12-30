/** 现场核对由用户明确确认，默认保留待办。当前回执或授权变化时由父级重新挂载。 */
import { useId, useLayoutEffect, useRef, useState } from "react";

/** 当前操作只绑定一条尚未核对的失败记录。 */
interface ReviewProps {
  /** 与原目标和执行证据绑定的签收号，确认时再次展示尾号。 */
  id: string;
  /** 目标位置的选择号，不能当作路径或新的读写许可。 */
  target: string;
  /** 原失败回执的指纹，不能用目标号或签收号替代。 */
  report: string;
  /** 自动失效时只为仍在确认组内的焦点记下原签收号。 */
  remember: (id: string) => void;
  /** 只登记已核对本条记录，由备份入口重新查询。 */
  confirm: (id: string, report: string) => void;
}

/** 先说明处理效果并聚焦取消按钮，避免键盘连按直接移走待办。 */
export function ReviewBackup({
  id,
  target,
  report,
  confirm,
  remember,
}: ReviewProps) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const group = useRef<HTMLDivElement>(null);
  const hint = useId();
  useLayoutEffect(() => {
    if (!open) return;
    const current = group.current;
    cancel.current?.focus();
    return () => {
      if (current?.contains(document.activeElement)) remember(id);
    };
  }, [open, id, remember]);
  function dismiss() {
    setOpen(false);
    requestAnimationFrame(() => button.current?.focus());
  }
  return open ? (
    <div
      ref={group}
      className="confirm-revoke"
      role="group"
      aria-label="确认人工核对"
      onKeyDown={(e) => {
        if (e.key === "Escape") dismiss();
      }}
    >
      <p id={hint}>
        请先核对原目标 #{target.slice(-8)} 下的备份 #{id.slice(-8)}
        。确认后这条待办会移到普通消息，备份仍为「未完成」。知年会保留原文件，不会再复制或发布。
      </p>
      <div className="row">
        <button ref={cancel} aria-describedby={hint} onClick={dismiss}>
          暂不确认
        </button>
        <button aria-describedby={hint} onClick={() => confirm(id, report)}>
          确认已核对
        </button>
      </div>
    </div>
  ) : (
    <div className="row">
      <button ref={button} onClick={() => setOpen(true)}>
        我已核对现场
      </button>
    </div>
  );
}
