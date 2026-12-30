/** 同一次阅读、撤销或归档管理决定，查询后重试仍用原命令。 */
import { createContext, useContext, useState, type ReactNode } from "react";
import { decision, type Decision, type Head } from "./permissions.ts";

function createLookup() {
  // 归类和设限只记参数指纹。来源、动作或修订变了就不能重放。
  const choices = new Map<string, Decision>();
  let version = "";
  return (
    head: Head,
    action:
      "read" | "revoke" | "directory" | "category" | "restrict" | "remove",
    target: string,
  ) => {
    const now = head.identity + "-" + head.revision;
    if (version !== now) {
      version = now;
      choices.clear();
    }
    const key = action + "-" + target;
    const current = choices.get(key) ?? decision(head);
    choices.set(key, current);
    return current;
  };
}

const decisions = createContext<ReturnType<typeof createLookup> | null>(null);

/** 仅在配对期间挂载。轮询和切页不生成命令，配对结束就释放原决定。 */
export function LocalDecisions({
  children,
}: {
  /** 已配对的工作台。 */ children: ReactNode;
}) {
  const [lookup] = useState(createLookup);
  return <decisions.Provider value={lookup}>{children}</decisions.Provider>;
}

/** 只在用户确认时调用返回的函数。不会发起请求。 */
export function useDecision() {
  const lookup = useContext(decisions);
  if (!lookup) throw new Error("请先配对。");
  return lookup;
}
