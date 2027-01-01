/** 本机许可的边界校验。页面不推断授权范围，提交时带回决定当时的策略身份和修订。 */
import { grantID, count, instant, invalid, record, requestKey } from "./api.ts";

/** 一次用户确认所依据的本机策略状态。 */
export interface Head {
  /** 每个数据目录独立，不能在另一个目录使用。 */
  identity: string;
  /** 初始修订为 0，也必须随决定提交。 */
  revision: number;
}

/** 许可清单仅用于辨认和撤销，不包含可直接使用的令牌或原文。 */
export interface Grant {
  /** 对应一次明确授权，撤销时按此编号定位。 */
  id: string;
  /** 临时接收、永久保存、本机阅读、单次词表导出、演示批准、离线派发或正式外发。 */
  action:
    | "collect"
    | "store"
    | "read"
    | "export"
    | "simulate"
    | "offline"
    | "outbound";
  /** 已识别的数据源。 */
  source:
    | "example"
    | "chatgpt"
    | "markdown"
    | "ime"
    | "ime-note"
    | "ime-result"
    | "ime-model"
    | "chat"
    | "model-response"
    | "chat-model";
  /** 限定同源内的集合。 */
  collection: string;
  /** 仍被许可覆盖的版本数。整库许可仅覆盖一个根目录。 */
  count: number;
  /** 保存和读取按词表版本授权，导出标记本次输出版本。 */
  imeVersion?: number;
  /** 演示批准、离线派发、正式外发与单次暂存设截止时刻，以 Unix 秒计。 */
  expires?: number;
  /** 当初确认的时刻。 */
  time: string;
}

/** 在同一修订处获取当前有效范围，过期或已撤销的许可不再展示。 */
export interface Permissions {
  /** 最新已核对的策略身份和修订。 */
  head: Head;
  /** 按授权先后倒序列出。 */
  grants: Grant[];
  /** 当前仍可查回的临时导出清单。未收到正文的许可不在其中。 */
  previews?: string[];
}

/** 页面只保存本次命令，不在重交时用新查到的修订改写参数。 */
export interface Decision {
  /** 原请求重放使用同一键。 */
  requestKey: string;
  /** 确认前看到的本机策略身份。 */
  expectedIdentity: string;
  /** 确认前看到的修订。 */
  expectedRevision: number;
}

/** 从页面已加载的策略快照生成一次新决定，只在用户触发时调用。 */
export function decision(h: Head): Decision {
  return {
    requestKey: requestKey(),
    expectedIdentity: h.identity,
    expectedRevision: h.revision,
  };
}

/** 私有选项、版本及阅读编号使用小写十六进制，绝不按盘符或路径解释。 */
export function digest(v: unknown): v is string {
  return typeof v === "string" && /^[0-9a-f]{64}$/u.test(v);
}

/** 只有来源与其本机集合同时成立才允许展示。 */
export function sourceScope(source: unknown, collection: unknown) {
  if (source === "example" && collection === "sample")
    return { source, collection } as const;
  if (
    source === "chatgpt" &&
    typeof collection === "string" &&
    /^set-[1-9][0-9]{0,3}$/u.test(collection)
  )
    return { source, collection } as const;
  return invalid();
}

/** 许可与原话使用同一集合号，方便撤销前对照。 */
export function sourceLabel(
  value: Pick<Grant, "source" | "collection" | "imeVersion"> &
    Partial<Pick<Grant, "action">>,
) {
  if (value.source === "model-response") {
    const step =
      value.collection === "chat.ask"
        ? "普通问答"
        : value.collection === "dictionary.intent"
          ? "词典意图理解"
          : "词条建议";
    return step + " · 本机暂存";
  }
  if (value.source === "chat") return "本机会话";
  if (value.action === "outbound")
    return (
      (value.source === "ime-model"
        ? "词典建议"
        : value.collection === "dictionary.intent"
          ? "词典意图理解"
          : "普通问答") + " · DeepSeek"
    );
  if (value.source === "chat-model")
    return value.collection === "dictionary.intent"
      ? "词典意图理解 · 仅本机"
      : "普通问答 · 仅本机";
  if (value.source === "ime-model") return "词典建议 · 仅本机";
  if (value.source === "ime-result")
    return (
      (value.collection === "local"
        ? "本地挑词"
        : value.collection === "live"
          ? "DeepSeek 建议"
          : value.collection === "offline"
            ? "离线派发建议"
            : "模拟建议") + " · 处理结果"
    );
  if (value.source === "ime-note")
    return "词条用途 · " + (value.collection === "title" ? "标题" : "标签");
  if (value.source === "ime")
    return (
      "输入法词表" +
      (value.imeVersion ? " · 第 " + value.imeVersion + " 版" : "")
    );
  if (value.source === "markdown")
    return value.collection === "vault"
      ? "主库全部 Markdown"
      : "资料库全部 Markdown";
  return value.source === "example"
    ? "内置样本"
    : "ChatGPT · 集合 " + value.collection.slice(4);
}

function grant(v: unknown): Grant {
  if (!record(v)) return invalid();
  const { id, action, source, collection, time } = v;
  if (
    !grantID(id) ||
    (action !== "store" &&
      action !== "read" &&
      action !== "collect" &&
      action !== "export" &&
      action !== "simulate" &&
      action !== "offline" &&
      action !== "outbound") ||
    !instant(time) ||
    !count(v.count) ||
    v.count > 1000 ||
    (action === "collect") !== (v.count === 0)
  )
    return invalid();
  if (
    source === "model-response" ||
    action === "simulate" ||
    action === "offline" ||
    action === "outbound"
  ) {
    const at = Math.floor(Date.parse(time) / 1000);
    if (
      Object.keys(v).length !== 7 ||
      !(
        (source === "model-response" &&
          action === "store" &&
          v.count === 1 &&
          (collection === "chat.ask" ||
            collection === "dictionary.intent" ||
            collection === "dictionary.suggest")) ||
        (source === "ime-model" && collection === "dictionary") ||
        (source === "chat-model" &&
          (collection === "chat.ask" || collection === "dictionary.intent") &&
          (action === "offline" || action === "outbound") &&
          v.count === 1)
      ) ||
      v.count > 65 ||
      !count(v.expires) ||
      v.expires <= at ||
      v.expires > at + 900
    )
      return invalid();
    return {
      id,
      action,
      source,
      collection,
      time,
      count: v.count,
      expires: v.expires,
    };
  }
  if ("expires" in v) return invalid();
  if (source === "ime") {
    if (collection !== "personal") return invalid();
    if (action !== "collect") {
      if (!count(v.imeVersion) || v.imeVersion === 0 || v.count !== 1)
        return invalid();
      return {
        id,
        action,
        source,
        collection,
        time,
        count: v.count,
        imeVersion: v.imeVersion,
      };
    }
    if ("imeVersion" in v) return invalid();
    return { id, action, source, collection, time, count: v.count };
  }
  if (action === "export" || "imeVersion" in v) return invalid();
  if (source === "chat") {
    if (
      collection !== "offline" ||
      v.count !== (action === "collect" ? 0 : 1) ||
      Object.keys(v).length !== 6
    )
      return invalid();
    return { id, action, source, collection, count: v.count, time };
  }
  if (source === "ime-result") {
    if (
      (action !== "read" && action !== "store") ||
      v.count !== 1 ||
      (collection !== "local" &&
        collection !== "sample" &&
        collection !== "offline" &&
        collection !== "live")
    )
      return invalid();
    return { id, action, source, collection, time, count: 1 };
  }
  if (source === "ime-note") {
    if (
      action !== "read" ||
      v.count !== 1 ||
      (collection !== "title" && collection !== "tag")
    )
      return invalid();
    return { id, action, source, collection, time, count: 1 };
  }
  if (source === "markdown") {
    if (
      action !== "read" ||
      v.count !== 1 ||
      (collection !== "vault" && collection !== "sources")
    )
      return invalid();
    return { id, action, source, collection, time, count: 1 };
  }
  return {
    id,
    action,
    ...sourceScope(source, collection),
    time,
    count: v.count,
  };
}

// 单次任务的派发和暂存共用一次修订。只有用途、签收时刻和到期时间都匹配时才能合并计数。
// 两项独立失效，重启后还可能只剩暂存。这里的计数只检查清单，不用于授权。
function grantRevisions(grants: Grant[]) {
  const key = (g: Grant) =>
    [
      g.source === "ime-model" ? "dictionary.suggest" : g.collection,
      g.time,
      g.expires,
    ].join("|");
  const sends = new Map<string, number>();
  for (const g of grants)
    if (g.action === "offline" || g.action === "outbound")
      sends.set(key(g), (sends.get(key(g)) ?? 0) + 1);
  let revisions = grants.length;
  for (const g of grants)
    if (g.source === "model-response") {
      const available = sends.get(key(g)) ?? 0;
      if (available) {
        sends.set(key(g), available - 1);
        revisions--;
      }
    }
  return revisions;
}

/** 确认清单和策略版本相符，避免把不可识别的许可当成可撤销对象。 */
export function permissions(value: unknown): Permissions {
  if (!record(value) || !record(value.head) || !Array.isArray(value.grants))
    return invalid();
  const { identity, revision } = value.head;
  if (
    !digest(identity) ||
    !count(revision) ||
    value.grants.length > 2 * revision
  )
    return invalid();
  const grants = value.grants.map(grant);
  if (
    grantRevisions(grants) > revision ||
    new Set(grants.map((g) => g.id)).size !== grants.length
  )
    return invalid();
  const previews = value.previews;
  if (previews === undefined) return { head: { identity, revision }, grants };
  if (
    !Array.isArray(previews) ||
    previews.length > 2 ||
    !previews.every(grantID) ||
    new Set(previews).size !== previews.length ||
    !previews.every((id) =>
      grants.some(
        (g) => g.id === id && g.action === "collect" && g.source === "chatgpt",
      ),
    )
  )
    return invalid();
  return { head: { identity, revision }, grants, previews };
}

/** 按后台相同的本机命名规则核对响应归属，归档任务、备份、词表导出与许可有独立编号。不能凭此推断已经获准。 */
export async function expectedID(
  original: Decision,
  kind: "G" | "J" | "B" | "E",
) {
  const identity = kind === "G" ? original.expectedIdentity + "\0" : "";
  const input = new TextEncoder().encode(
    identity +
      "local\0" +
      (kind === "B" ? "backup\0" : kind === "E" ? "ime-export\0" : "") +
      original.requestKey,
  );
  const bytes = new Uint8Array(await crypto.subtle.digest("SHA-256", input));
  return (
    kind + Array.from(bytes, (n) => n.toString(16).padStart(2, "0")).join("")
  );
}

/** 核对授权回执。曾经成功不表明当前仍有效，正文仍须按当前读权重新取得。 */
export async function receipt(value: unknown, original: Decision) {
  if (!record(value)) return invalid();
  const { id, revision, current, revoked } = value;
  if (
    !grantID(id) ||
    !count(revision) ||
    revision === 0 ||
    !count(current) ||
    current < revision ||
    typeof revoked !== "boolean" ||
    revision !== original.expectedRevision + 1 ||
    (revoked && ("grant" in original || current === revision)) ||
    id !== (await expectedID(original, "G"))
  )
    return invalid();
  return { id, revision, current, revoked };
}
