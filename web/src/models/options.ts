/** 模型设置、选项回执与本机模拟预览的响应核验。不从配置推断授权。 */
import { count, grantID, invalid, nonempty, record } from "../api.ts";
import { digest, type Grant, type Head } from "../permissions.ts";
import { sameHead } from "../ime/versions.ts";
import type { Available } from "../ime/notes.ts";

/** 仅支持一个完整的非流式 HTTPS 接收方。 */
export interface Profile {
  /** 用户核对的服务商。 */ provider: string;
  /** 不可填密钥的账号别名。 */ account: string;
  /** 不带凭据或查询部分的完整端点。 */ endpoint: string;
  /** 唯一支持的文本格式。 */ protocol: "chat-completions";
  /** 服务端模型标识。 */ name: string;
  /** 上下文总容量。 */ contextTokens: number;
  /** 每次输出的技术上限，不是已用量。 */ outputTokens: number;
}

/** 词典专用配置必须整组指定，不能在两个账号之间混用选项。 */
export interface Profiles {
  /** 首次配置也须明确保存全局项。 */ global: Profile;
  /** 仅显式空值表示沿用默认。 */ dictionary: Profile | null;
}

/** 未设置时修订为零，随后只使用最新设置。 */
export interface Settings {
  /** 独立于策略修订。 */ revision: number;
  /** 从未配置时为空。 */ profiles: Profiles | null;
}

function alias(v: unknown): v is string {
  return (
    typeof v === "string" &&
    v.trim() === v &&
    /^[\p{L}\p{N}][\p{L}\p{N} _.-]{0,63}$/u.test(v)
  );
}

// 只对字符串校验，避免 URL 自动消除上级路径或把账号信息混入接收方。
function endpoint(v: unknown): v is string {
  if (typeof v !== "string" || v.length > 512 || !v.startsWith("https://"))
    return false;
  const [host, ...path] = v.slice(8).split("/");
  if (!host) return false;
  const [name, port, ...extra] = host.split(":");
  return (
    !!name &&
    name.length <= 253 &&
    !extra.length &&
    (port === undefined ||
      (/^\d+$/u.test(port) && Number(port) > 0 && Number(port) <= 65535)) &&
    name
      .split(".")
      .every((s) =>
        /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/u.test(s),
      ) &&
    path.every(
      (s, i) =>
        (s === "" && i === path.length - 1) ||
        (/^[A-Za-z0-9_.~-]+$/u.test(s) && s !== "." && s !== ".."),
    )
  );
}

/** 表单和返回值共用同一组字段限制，未知字段整组拒绝。 */
export function profile(v: unknown): v is Profile {
  return (
    record(v) &&
    Object.keys(v).length === 7 &&
    alias(v.provider) &&
    alias(v.account) &&
    endpoint(v.endpoint) &&
    v.protocol === "chat-completions" &&
    typeof v.name === "string" &&
    /^[a-zA-Z0-9][a-zA-Z0-9_./:-]{0,127}$/u.test(v.name) &&
    count(v.outputTokens) &&
    count(v.contextTokens) &&
    v.outputTokens > 0 &&
    v.outputTokens < v.contextTokens &&
    v.contextTokens <= 2 ** 24
  );
}

/** 设置必须是明确的初始状态或完整的一组有效选项。 */
export function settings(value: unknown): Settings {
  if (
    !record(value) ||
    Object.keys(value).length !== 2 ||
    !count(value.revision)
  )
    return invalid();
  const { revision, profiles } = value;
  if (revision === 0 && profiles === null) return { revision, profiles };
  if (
    !revision ||
    !record(profiles) ||
    Object.keys(profiles).length !== 2 ||
    !profile(profiles.global) ||
    !(profiles.dictionary === null || profile(profiles.dictionary))
  )
    return invalid();
  return {
    revision,
    profiles: { global: profiles.global, dictionary: profiles.dictionary },
  };
}

function same(a: Profile | null, b: Profile | null) {
  return (
    a === b ||
    (a !== null &&
      b !== null &&
      Object.entries(a).every(([k, v]) => b[k as keyof Profile] === v))
  );
}

/** 相同修订也要比对每个值，丢失回执后只查现状。 */
export function savedSettings(
  value: unknown,
  c: {
    /** 保存时看到的模型设置修订。 */ expectedRevision: number;
    /** 用户提交的完整两组选项。 */ profiles: Profiles;
  },
) {
  const saved = settings(value);
  if (
    saved.revision !== c.expectedRevision + 1 ||
    !saved.profiles ||
    !same(saved.profiles.global, c.profiles.global) ||
    !same(saved.profiles.dictionary, c.profiles.dictionary)
  )
    return invalid();
  return saved;
}

/** 模型设置只在相关页面可见时重查，跨页仅传刷新信号。 */
export const modelQuery = {
  path: "/api/settings/models",
  channel: "zhinian-models",
  interval: 3000,
  timeout: "核对模型设置超时，请刷新。",
  parse: settings,
};

/** 只在本页核对的原文、设置、策略和后台预览全部吻合时显示。 */
export async function preview(
  value: unknown,
  head: Head,
  items: Pick<Available, "kind" | "text">[],
  current: Settings,
  grants: Grant[] = [],
  demo = false,
) {
  if (
    !record(value) ||
    Object.keys(value).some(
      (k) =>
        ![
          "head",
          "scope",
          "ticket",
          "recorded",
          "approved",
          "simulation",
          "recipient",
          "template",
          "fields",
          "offline",
          "existing",
          "pending",
          "retry",
        ].includes(k),
    ) ||
    ("offline" in value && (!demo || value.offline !== true)) ||
    (("existing" in value || "pending" in value || "retry" in value) &&
      !value.offline) ||
    ("existing" in value && !digest(value.existing)) ||
    ("pending" in value && value.pending !== true) ||
    ("retry" in value && !digest(value.retry)) ||
    value.simulation !== true ||
    !sameHead(value.head, head) ||
    !digest(value.scope) ||
    !current.profiles
  )
    return invalid();
  const { recipient, template, fields, approved, recorded, ticket } = value;
  const now = Math.floor(Date.now() / 1000);
  if (
    !record(ticket) ||
    Object.keys(ticket).length !== 2 ||
    !digest(ticket.seal) ||
    !count(ticket.expires) ||
    ticket.expires <= now ||
    ticket.expires > now + 900 ||
    (recorded !== "" && !grantID(recorded)) ||
    (approved !== "" && approved !== recorded)
  )
    return invalid();
  const expires = ticket.expires;
  // 重启和过期仅保留历史编号。显示仍有效的批准须同时核对当前许可清单。
  if (
    approved &&
    !grants.some(
      (g) =>
        g.id === approved &&
        g.action === "simulate" &&
        g.source === "ime-model" &&
        g.collection === "dictionary" &&
        g.count === items.length &&
        g.expires !== undefined &&
        g.expires > now &&
        g.expires <= expires,
    )
  )
    return invalid();
  const chosen = current.profiles.dictionary ?? current.profiles.global;
  if (
    !record(recipient) ||
    Object.keys(recipient).length !== 3 ||
    recipient.revision !== current.revision ||
    recipient.override !== (current.profiles.dictionary !== null) ||
    !profile(recipient.profile) ||
    !same(recipient.profile, chosen)
  )
    return invalid();
  if (
    !record(template) ||
    Object.keys(template).length !== 4 ||
    template.purpose !== "为选中笔记建议词条" ||
    template.step !== "dictionary.suggest" ||
    template.version !== "1" ||
    !nonempty(template.instruction) ||
    template.instruction.length > 1024
  )
    return invalid();
  if (
    !Array.isArray(fields) ||
    !items.length ||
    items.length > 65 ||
    fields.length !== items.length
  )
    return invalid();
  // 同版本静态指令只认 distill 发布的字节指纹，不能接受响应自带的替换指令和摘要。
  const instruction = template.instruction;
  const bytes = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(instruction),
  );
  const fingerprint = Array.from(new Uint8Array(bytes), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
  if (
    fingerprint !==
    "655cd2cd644e4ddb8bf33ed071ab6819127ad991722acbfa0b96228c1a6dc585"
  )
    return invalid();
  const data = items.map((item, i) => {
    const f: unknown = fields[i];
    if (
      !record(f) ||
      Object.keys(f).length !== 3 ||
      f.ref !== "s" + (i + 1) ||
      f.field !== item.kind ||
      f.text !== item.text
    )
      return invalid();
    return { ref: f.ref, field: f.field, text: f.text };
  });
  return {
    head,
    scope: value.scope,
    ...(value.offline === true ? { offline: true } : {}),
    ...(value.pending === true ? { pending: true } : {}),
    ...(digest(value.existing) ? { existing: value.existing } : {}),
    ...(digest(value.retry) ? { retry: value.retry } : {}),
    ticket: { seal: ticket.seal, expires },
    approved,
    recorded,
    simulation: true,
    recipient: {
      revision: current.revision,
      override: recipient.override,
      profile: chosen,
    },
    template: {
      purpose: template.purpose,
      step: template.step,
      version: template.version,
      instruction,
    },
    fields: data,
  };
}
