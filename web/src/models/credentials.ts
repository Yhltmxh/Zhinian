/** 工作台只能查询凭据状态和请求本机录入。密钥不属于任何页面数据结构。 */
import { count, invalid, record } from "../api.ts";
import { digest } from "../permissions.ts";

/** 空标记沿用旧演示，local 只预览，isolated 仅本机试验，live 允许逐次批准正式派发。 */
export type Mode = "" | "local" | "isolated" | "live";

/** 限定可展示的本机状态。 */
export const stateText = {
  missing: "未配置",
  different: "与当前账号不符",
  memory: "仅本次运行",
  protected: "已在本机保存",
};

function key(v: unknown) {
  if (
    !record(v) ||
    Object.keys(v).length !== 2 ||
    (v.state !== "missing" &&
      v.state !== "memory" &&
      v.state !== "protected" &&
      v.state !== "different") ||
    !((v.version === "" && v.state === "missing") || digest(v.version))
  )
    return invalid();
  return { state: v.state, version: v.version } as const;
}

/** 演示入口永远不能拿到另一种模式的凭据状态。 */
export function access(v: unknown) {
  if (
    !record(v) ||
    Object.keys(v).length !== 2 ||
    !record(v.keys) ||
    Object.keys(v.keys).length !== 3 ||
    !count(v.keys.revision)
  )
    return invalid();
  const { mode, keys } = v;
  if (mode !== "" && mode !== "local" && mode !== "isolated" && mode !== "live")
    return invalid();
  const revision = v.keys.revision;
  if (mode === "") {
    for (const k of [keys.global, keys.dictionary])
      if (
        revision !== 0 ||
        !record(k) ||
        Object.keys(k).length !== 2 ||
        k.state !== "" ||
        k.version !== ""
      )
        return invalid();
    return { mode: mode as Mode, keys: null };
  }
  return {
    mode: mode as Mode,
    keys: {
      revision,
      global: key(keys.global),
      dictionary: key(keys.dictionary),
    },
  };
}

/** 当前设置与状态分别查询，只有版本一致时可改动或预览。 */
export type Access = ReturnType<typeof access>;

/** 在设置页、对话页、词表页共用刷新信号，不广播凭据引用。 */
export const accessQuery = {
  path: "/api/settings/credentials",
  channel: "zhinian-models",
  interval: 3000,
  timeout: "核对本机凭据状态超时，请刷新。",
  parse: access,
};

/** 凭据移除、换钥、停用覆盖或账号不匹配时，撤下旧预览。 */
export function currentKey(
  v: Access | null | undefined,
  override: boolean,
  revision: number,
) {
  if (!v?.keys || v.keys.revision !== revision) return "";
  const k = override ? v.keys.dictionary : v.keys.global;
  return k.state === "memory" || k.state === "protected" ? k.version : "";
}
