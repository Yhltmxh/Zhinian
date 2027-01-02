/** 本机录入和设置编辑分离，不访问剪贴板或保存凭据内容。 */
import { useEffect, useRef, useState } from "react";
import { feedback, invalid, Rejected, request, requestKey } from "../api.ts";
import type { useAction } from "../action.ts";
import { access, accessQuery, stateText, type Access } from "./credentials.ts";
import {
  firstProfile,
  isService,
  type Profiles,
  modelQuery,
  savedSettings,
  type Settings,
} from "./options.ts";

/** 只接收同一修订的非敏感设置与槽状态。 */
interface Props {
  /** 用于同源提交的短会话。 */ token: string;
  /** 后台核过的账号别名与选项。 */ settings: Settings;
  /** 两个凭据各自的随机版本。 */ current: Access;
  /** 停止等待不改变后台已完成的决定。 */ action: ReturnType<typeof useAction>;
  /** 仅发刷新信号，两页都重查实际状态。 */ finish: (text: string) => void;
  /** 从对话快捷入口进入时允许保存后回原会话。 */ returnToChat: boolean;
  /** 追踪从点击保存开始的权限失效事件。 */ watchStatus: () => () => boolean;
}

/** 首次保存之前就说明平台数据用途。链接只能由用户主动打开。 */
export function PlatformNotice({
  live,
  profiles,
}: {
  /** 只对预设展示该平台的官方条款。自定义服务不继承其说明。 */ profiles: Profiles | null;
  /** 普通 Windows 实例可经用户确认后外发。 */ live: boolean;
}) {
  const custom = profiles?.global.custom || profiles?.dictionary?.custom;
  const preset =
    !profiles?.global.custom ||
    (profiles.dictionary && !profiles.dictionary.custom);
  return (
    <div className="model-privacy">
      <p>
        {live
          ? "保存不会连接平台。发送时所选服务商会收到本轮内容，平台可能计费。"
          : "当前仅用合成资料，尚未连接服务。真实服务由平台计费。"}
        {custom && "请核对自定义服务的地址、数据用途、隐私政策和费用。"}
      </p>
      {preset && (
        <p>
          除另有书面约定，DeepSeek
          可能将加密、去标识化后的输入和输出用于模型训练、评估和改进。
          <a
            href="https://cdn.deepseek.com/policies/zh-CN/deepseek-open-platform-terms-of-service.html"
            target="_blank"
            rel="noreferrer"
          >
            开放平台服务协议
          </a>
          、
          <a
            href="https://cdn.deepseek.com/policies/zh-CN/deepseek-open-platform-privacy-policy.html"
            target="_blank"
            rel="noreferrer"
          >
            隐私政策
          </a>
          和
          <a
            href="https://api-docs.deepseek.com/zh-cn/quick_start/pricing/"
            target="_blank"
            rel="noreferrer"
          >
            计费说明
          </a>
          。
        </p>
      )}
    </div>
  );
}

/** 同一槽只允许操作打开时的版本。工作台切出或版本变化时销毁旧输入。 */
interface SlotProps extends Props {
  /** 全局与词典专用凭据不能混用。 */ slot: Slot;
  /** 全页只打开一个槽，切换时销毁原表单。 */ operation: Operation | null;
  /** 只回传操作类型，绝不传递输入。 */ select: (
    value: Operation | null,
  ) => void;
}

type Operation = "memory" | "protect" | "remove";
type Slot = "global" | "dictionary";

function SlotEditor({
  token,
  settings,
  current,
  slot,
  operation,
  select,
  action,
  finish,
  returnToChat,
  watchStatus,
}: SlotProps) {
  const live = current.mode === "live";
  const isolated = current.mode === "isolated";
  const old = current.keys?.[slot];
  function edit(next: Operation | null) {
    warn("");
    select(next);
  }
  const [warning, warn] = useState("");
  const field = useRef<HTMLInputElement>(null);
  // 直接打开设置时保留页标题焦点，避免打断用户管理后台或其他许可。
  const focusEntry = useRef(returnToChat || !live);
  useEffect(() => {
    const input = field.current;
    if (!input) return;
    if (focusEntry.current) input.focus();
    function clear() {
      if (input) input.value = "";
    }
    document.addEventListener("visibilitychange", clear);
    window.addEventListener("pagehide", clear);
    window.addEventListener("blur", clear);
    return () => {
      clear();
      document.removeEventListener("visibilitychange", clear);
      window.removeEventListener("pagehide", clear);
      window.removeEventListener("blur", clear);
    };
  }, [operation]);
  if (!old) return null;
  const first = live && slot === "global" && settings.revision === 0;
  const profile = first ? firstProfile : settings.profiles?.[slot];
  const configured = old.state !== "missing";
  const pending = action.pending;
  function cancel() {
    if (field.current) field.current.value = "";
    edit(null);
  }
  function commit(kind: Operation) {
    if (!old || pending || document.hidden) return;
    const enter = kind !== "remove" && !isolated;
    // 仅提交事件取一次明文，不把输入绑定到 React 状态或放进失败回执。
    let key = field.current?.value ?? "";
    if (field.current) field.current.value = "";
    const limit = live && profile?.custom ? 1024 : 120;
    // 首次使用预设也要先核对完整的 Bearer 值，避免无效输入触发默认设置写入。
    if (
      enter &&
      (live
        ? key.length < 8 ||
          key.length > limit ||
          !/^[A-Za-z0-9._~+/-]+={0,2}$/u.test(key)
        : !key || key.length > limit || key.trim() !== key)
    ) {
      warn(
        live
          ? `请输入 8 至 ${limit} 个字符的 API Key，请勿包含空格、引号或 Bearer 前缀。`
          : `请输入完整凭据，不能包含首尾空格或超过 ${limit} 个字符。`,
      );
      field.current?.focus();
      return;
    }
    const expected = old.version;
    const currentStatus = watchStatus();
    warn("");
    action.submit(
      async (signal) => {
        const timeout = AbortSignal.any([signal, AbortSignal.timeout(12000)]);
        let revision = settings.revision;
        if (first && profile && enter) {
          const change = {
            expectedRevision: 0,
            requestKey: requestKey(),
            profiles: { global: profile, dictionary: null },
          };
          const saved = savedSettings(
            await request(modelQuery.path, token, change, timeout),
            change,
          );
          revision = saved.revision;
        }
        if (document.hidden || timeout.aborted || !currentStatus()) {
          key = "";
          throw new Rejected("录入已中断，请核对已保存的配置后重新操作。");
        }
        const cmd = { slot, revision, expected, action: kind };
        const sent = enter
          ? request(
              "/api/settings/model-key",
              token,
              { ...cmd, live, key },
              timeout,
            )
          : request(
              accessQuery.path,
              token,
              { ...cmd, ...(live ? { live: true } : {}) },
              timeout,
            );
        key = "";
        const updated = access(await sent);
        if (
          updated.mode !== current.mode ||
          updated.keys?.revision !== revision
        )
          return invalid();
        const fresh = updated.keys[slot];
        if (
          !fresh.version ||
          fresh.version === expected ||
          fresh.state !==
            (kind === "remove"
              ? "missing"
              : kind === "protect"
                ? "protected"
                : "memory")
        )
          return invalid();
        return fresh;
      },
      (v) => {
        edit(null);
        finish(
          kind === "remove"
            ? "已移除本机凭据"
            : "凭据" + stateText[v.state] + "。未连接平台。",
        );
        if (
          returnToChat &&
          live &&
          slot === "global" &&
          kind === "protect" &&
          window.location.hash === "#settings"
        )
          window.location.hash = "chat";
      },
      (e) => {
        edit(null);
        finish(feedback(e) + " 请核对当前凭据状态。");
      },
    );
  }
  const ready = isService(profile) && !(isolated && profile?.custom);
  return (
    <div className="key-controls">
      {configured && operation && (
        <p>
          更换或移除会使未派发的旧请求失效。已接管的请求只能尽力取消。
          {slot === "global" &&
            !settings.profiles?.dictionary &&
            "词典也在沿用这份凭据。"}
        </p>
      )}
      {operation === "remove" ? (
        <>
          <p>
            移除后，使用这份凭据的功能将无法发送。已保存的会话仍在，平台的 Key
            需另行撤销。
          </p>
          <div className="row">
            <button
              className="remove-key"
              disabled={pending}
              onClick={() => commit("remove")}
            >
              移除本机 Key
            </button>
            <button disabled={pending} onClick={cancel}>
              取消
            </button>
          </div>
        </>
      ) : operation && !isolated && ready ? (
        <form
          autoComplete="off"
          onSubmit={(e) => {
            e.preventDefault();
            commit(operation);
          }}
        >
          <label>
            {live ? "API Key" : "合成凭据"}
            <input
              ref={field}
              type="password"
              required
              autoComplete="off"
              spellCheck={false}
              autoCapitalize="none"
              autoCorrect="off"
              disabled={pending}
              placeholder={
                live
                  ? `输入 ${profile?.provider ?? ""} API Key`
                  : "仅限 ZHINIAN-OFFLINE- 开头的合成值"
              }
            />
          </label>
          <small>
            {operation === "protect"
              ? "由 Windows 为当前用户加密保存，重启后可用，无法查看原值。"
              : "合成凭据仅供这次离线预览。"}
            {first && "首次保存含默认设置。"}
          </small>
          {live && returnToChat && slot === "global" && (
            <small>保存成功后回到原对话，消息由你发送。</small>
          )}
          {configured && <p>保存会停用旧凭据，保护失败也不会恢复旧值。</p>}
          {warning && <p role="alert">{warning}</p>}
          <div className="row">
            <button className="primary" disabled={pending}>
              {pending
                ? "正在保存…"
                : operation === "memory"
                  ? "使用合成凭据"
                  : configured
                    ? "保存更换"
                    : "保存到本机"}
            </button>
            <button type="button" disabled={pending} onClick={cancel}>
              取消
            </button>
          </div>
        </form>
      ) : (
        <div className="row">
          {ready &&
            (live ? (
              <button
                disabled={pending}
                onClick={() => {
                  focusEntry.current = true;
                  edit("protect");
                }}
              >
                {configured ? "更换 Key" : "设置 API Key"}
              </button>
            ) : (
              <>
                <button
                  disabled={pending}
                  onClick={() => {
                    if (isolated) commit("memory");
                    else edit("memory");
                  }}
                >
                  仅本次运行
                </button>
                {!isolated && (
                  <button disabled={pending} onClick={() => edit("protect")}>
                    在本机保存
                  </button>
                )}
              </>
            ))}
          {configured && (
            <button
              className="remove-key"
              disabled={pending}
              onClick={() => edit("remove")}
            >
              移除
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** 配置与操作分槽显示。即使设置已停用，也允许按原版本移除。 */
export function Credentials(props: Props) {
  const { settings, current } = props;
  const keys = current.keys;
  if (!keys || keys.revision !== settings.revision) return null;
  // 轮询可更新状态，但不能把输入交给另一设置或另一凭据版本。
  return (
    <CredentialSlots
      key={[
        current.mode,
        keys.revision,
        keys.global.version,
        keys.dictionary.version,
      ].join("/")}
      {...props}
    />
  );
}

function CredentialSlots(props: Props) {
  const { settings, current } = props;
  const keys = current.keys;
  const [editing, choose] = useState<{
    slot: Slot;
    operation: Operation;
  } | null>(
    current.mode === "live" &&
      keys?.global.state === "missing" &&
      (keys.dictionary.state === "missing" || props.returnToChat)
      ? { slot: "global", operation: "protect" }
      : null,
  );
  if (!keys) return null;
  const defaults = current.mode === "live" && settings.revision === 0;
  const hasProfile = defaults || isService(settings.profiles?.global);
  if (
    !hasProfile &&
    keys.global.state === "missing" &&
    keys.dictionary.state === "missing"
  )
    return null;
  const live = current.mode === "live";
  const heading = live ? "模型服务凭据" : "本机合成凭据";
  return (
    <section className="credential-section" aria-label={heading}>
      {!live && (
        <p>
          {current.mode === "isolated"
            ? "点击后由隔离后台生成合成值，仅供本机 HTTPS 接收端使用。"
            : "只输入合成值，不能使用真实密钥。"}
        </p>
      )}
      {(["global", "dictionary"] as const).map((slot) => {
        const p =
          defaults && slot === "global"
            ? firstProfile
            : hasProfile
              ? settings.profiles?.[slot]
              : null;
        const k = keys[slot];
        const title = slot === "global" ? "全局默认" : "词典专用";
        if (!p && k.state === "missing") return null;
        return (
          <section className="credential-slot" aria-label={title} key={slot}>
            <div className="row spread credential-heading">
              <h3>
                {p ? (
                  <>
                    <bdi>{p.provider}</bdi> · <bdi>{p.name}</bdi>
                  </>
                ) : (
                  title + " · 已停用"
                )}
              </h3>
              <span className="tag" data-state={k.state}>
                {live && "Key "}
                <span>{stateText[k.state]}</span>
              </span>
            </div>
            {p && (
              <>
                <small>
                  {title} · <bdi>{p.account}</bdi>
                  {slot === "global" &&
                    !settings.profiles?.dictionary &&
                    " · 词典共用"}
                </small>
                <bdi className="model-address">{p.endpoint}</bdi>
                <details className="model-summary-params">
                  <summary>模型参数</summary>
                  <small>
                    {p.protocol} · 上下文 {p.contextTokens} · 输出上限{" "}
                    {p.outputTokens} Token
                    {!defaults && " · 修订 " + settings.revision}
                  </small>
                </details>
              </>
            )}
            {k.state === "different" && p && (
              <p>
                这份凭据与当前服务商、地址或账号不符，已暂停使用。请为上面的接收方更换
                Key。
              </p>
            )}
            <SlotEditor
              {...props}
              slot={slot}
              operation={editing?.slot === slot ? editing.operation : null}
              select={(operation) =>
                choose(operation ? { slot, operation } : null)
              }
            />
          </section>
        );
      })}
    </section>
  );
}
