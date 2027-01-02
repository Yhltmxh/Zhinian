/** 模型设置、选项回执与请求预览的响应核验。不从配置推断授权。 */
import { count, grantID, invalid, nonempty, record } from "../api.ts";
import { digest, type Grant, type Head } from "../permissions.ts";
import { sameHead } from "../ime/versions.ts";
import { currentKey, type Access, type Mode } from "./credentials.ts";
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
  /** 首次设置前为空。旧设置不适用时仅保留修订供重配。 */ profiles: Profiles | null;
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

/** 普通和隔离实例只采用这个服务及固定端点。 */
export const deepSeek: Profile = {
  provider: "DeepSeek",
  account: "",
  endpoint: "https://api.deepseek.com/chat/completions",
  protocol: "chat-completions",
  name: "deepseek-flash",
  contextTokens: 65536,
  outputTokens: 2048,
};

/** 正式模式首次配置的可见默认项。只有用户提交后才保存。 */
export const firstProfile: Profile = { ...deepSeek, account: "我的 DeepSeek" };

// 旧离线配置允许任意合法的服务商名称。名称本身不能改变旧会话的模式。
function storedProfile(v: unknown): v is Profile {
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

const sensitive = (name: string) =>
  /^(?:sk-|zhinian-offline-|bearer )/iu.test(name);

/** 正式设置、单项任务与用量分组都只接受同一组固定标识。 */
export function deepSeekModel(name: string) {
  return name === deepSeek.name || name === "deepseek-v4-pro";
}

/** 新提交只接受固定 DeepSeek 选项或完整的离线示例。 */
export function profile(v: unknown): v is Profile {
  return (
    storedProfile(v) &&
    !sensitive(v.account) &&
    !sensitive(v.provider) &&
    (v.provider !== "DeepSeek"
      ? /^https:\/\/[^/:]+\.invalid(?::\d+)?(?:\/|$)/u.test(v.endpoint) &&
        !sensitive(v.name) &&
        !/^hidden-model-[0-9a-f]{20}$/u.test(v.name)
      : v.endpoint === deepSeek.endpoint &&
        deepSeekModel(v.name) &&
        v.contextTokens <= 1000000 &&
        v.outputTokens <= 384000)
  );
}

/** 设置必须是明确的初始状态或完整的一组有效选项。 */
export function settings(value: unknown): Settings {
  return parseSettings(value, false);
}

function parseSettings(value: unknown, stored: boolean): Settings {
  if (
    !record(value) ||
    Object.keys(value).length !== 2 ||
    !count(value.revision)
  )
    return invalid();
  const { revision, profiles } = value;
  if ((revision === 0 || stored) && profiles === null)
    return { revision, profiles };
  if (
    !revision ||
    !record(profiles) ||
    Object.keys(profiles).length !== 2 ||
    !storedProfile(profiles.global) ||
    (profiles.dictionary !== null && !storedProfile(profiles.dictionary))
  )
    return invalid();
  if (
    !profile(profiles.global) ||
    (profiles.dictionary !== null &&
      (!profile(profiles.dictionary) ||
        (profiles.dictionary.provider === "DeepSeek") !==
          (profiles.global.provider === "DeepSeek")))
  ) {
    // 不再支持的新提交格式仍允许显式重配。只保留原修订，避免把旧字段用作当前许可。
    return stored ? { revision, profiles: null } : invalid();
  }
  return {
    revision,
    profiles: { global: profiles.global, dictionary: profiles.dictionary },
  };
}

/** 按完整设置比对预览接收方，不能只比较模型名称。 */
export function sameProfile(a: Profile | null, b: Profile | null) {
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
    !sameProfile(saved.profiles.global, c.profiles.global) ||
    !sameProfile(saved.profiles.dictionary, c.profiles.dictionary)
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
  parse: (value: unknown) => parseSettings(value, true),
};

/** 按启动模式核对完整接收方。历史核对不要求原凭据仍在，预览另查当前版本。 */
export function recipient(v: unknown, dictionary: boolean, mode: Mode) {
  if (
    !record(v) ||
    !count(v.revision) ||
    !v.revision ||
    typeof v.override !== "boolean" ||
    (!dictionary && v.override) ||
    !storedProfile(v.profile) ||
    (!!mode && !profile(v.profile))
  )
    return invalid();
  const base = {
    profile: v.profile,
    revision: v.revision,
    override: v.override,
  };
  if (!mode) {
    if (Object.keys(v).length !== 3) return invalid();
    // 兼容旧服务返回的合法离线别名。疑似凭据不得进入页面或派发选项。
    const p = v.profile;
    return {
      ...base,
      profile: {
        ...p,
        provider: sensitive(p.provider) ? "旧服务商已隐藏" : p.provider,
        account: sensitive(p.account) ? "旧别名已隐藏" : p.account,
      },
    };
  }
  if (
    v.mode !== mode ||
    v.profile.provider !== "DeepSeek" ||
    !digest(v.keyVersion) ||
    (mode === "isolated"
      ? !digest(v.target) || Object.keys(v).length !== 6
      : Object.keys(v).length !== 5)
  )
    return invalid();
  return {
    ...base,
    mode,
    keyVersion: v.keyVersion,
    ...(mode === "isolated" ? { target: v.target } : {}),
  };
}

/** 只在本页核对的原文、设置、策略和后台预览全部吻合时显示。 */
export async function preview(
  value: unknown,
  head: Head,
  items: Pick<Available, "kind" | "text">[],
  current: Settings,
  grants: Grant[] = [],
  demo = false,
  access?: Access,
) {
  const mode =
    current.profiles?.global.provider === "DeepSeek" ? access?.mode : "";
  if (
    mode === undefined ||
    (current.profiles?.global.provider === "DeepSeek" && !mode)
  )
    return invalid();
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
    (mode === "isolated" && value.offline !== true) ||
    ("offline" in value &&
      (!((demo && !mode) || mode === "isolated") || value.offline !== true)) ||
    (("existing" in value || "pending" in value || "retry" in value) &&
      !value.offline &&
      mode !== "live") ||
    ("existing" in value && !digest(value.existing)) ||
    ("pending" in value && value.pending !== true) ||
    ("retry" in value && !digest(value.retry)) ||
    value.simulation !== !mode ||
    (!!mode && (value.approved !== "" || value.recorded !== "")) ||
    !sameHead(value.head, head) ||
    !digest(value.scope) ||
    !current.profiles
  )
    return invalid();
  const { template, fields, approved, recorded, ticket } = value;
  const target = recipient(value.recipient, true, mode);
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
    target.revision !== current.revision ||
    target.override !== (current.profiles.dictionary !== null) ||
    !sameProfile(target.profile, chosen) ||
    (!!mode &&
      (!("keyVersion" in target) ||
        target.keyVersion !==
          currentKey(access, target.override, current.revision)))
  )
    return invalid();
  if (
    !record(template) ||
    Object.keys(template).length !== 4 ||
    template.purpose !== "为选中笔记建议词条" ||
    template.step !== "dictionary.suggest" ||
    typeof template.version !== "string" ||
    template.version !== (mode ? "2" : "1") ||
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
    (mode
      ? "6aa09861bcb30fdf89c0320490783bbe08c041d41055a00abf5a28f13207c960"
      : "655cd2cd644e4ddb8bf33ed071ab6819127ad991722acbfa0b96228c1a6dc585")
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
    simulation: !mode,
    recipient: target,
    template: {
      purpose: template.purpose,
      step: template.step,
      version: template.version,
      instruction,
    },
    fields: data,
  };
}

/** 本次签收的各项决定独立记录在当前表单。 */
export interface Choices {
  /** 已核对原清单并同意派发一次。 */ send: boolean;
  /** 仅正式请求需要单独接受本次平台计费。 */ charge?: boolean;
  /** 只允许本批在本机短期暂存。 */ stage: boolean;
  /** 已核对本次失败或无法取回原结果的证据。 */ retry: boolean;
}

/** 逐条预览表单要求当次派发与暂存分开勾选。计费同意不能带入试用，旧确认不能替代本次。 */
export function protocolDispatch(mode: Mode, choice?: Choices) {
  if (
    (mode !== "isolated" && mode !== "live") ||
    !choice?.send ||
    !choice.stage ||
    (mode === "live") !== (choice.charge === true)
  )
    return null;
  return {
    dispatch: true,
    stage: true,
    ...(mode === "live" ? { charge: true } : {}),
  };
}

/** 复用只查原任务。新派发和暂存分别确认，已有失败或原结果无法取回时还须确认重复调用风险。 */
export function wordDispatch(
  view: Awaited<ReturnType<typeof preview>>,
  choice: Choices,
) {
  const mode = "mode" in view.recipient ? view.recipient.mode : "";
  if (
    (!view.offline && mode !== "live") ||
    view.ticket.expires * 1000 <= Date.now()
  )
    return null;
  const previous = view.retry ? { retry: view.retry } : {};
  if (view.existing)
    return { dispatch: false, reuse: view.existing, ...previous };
  if (view.pending || !choice.send || (view.retry && !choice.retry))
    return null;
  if (view.simulation)
    return choice.charge ? null : { dispatch: true, ...previous };
  const approved = protocolDispatch(mode, choice);
  return approved ? { ...approved, ...previous } : null;
}
