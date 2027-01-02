/** 本机模型请求只在用户主动预览时组装。改选、改权或设置刷新时丢弃旧结果。 */
import { useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { request } from "../api.ts";
import type { Permissions } from "../permissions.ts";
import { Approval } from "./Approval.tsx";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import type { previewNote } from "../ime/notes.ts";
import { accessQuery, type Access } from "./credentials.ts";
import { isService, modelQuery, preview, type Settings } from "./options.ts";

/** 只接收刚刚核实过的原件与本机短会话。 */
interface Props {
  /** 配对后在页面内存使用。 */ token: string;
  /** 会话失效时撤下整个工作台。 */ expire: () => void;
  /** 与可见字段相同的当前授权修订。 */ status: Permissions;
  /** 许可轮询可能先于回执更新。批准由持有选择的外层等待。 */ approval: ReturnType<
    typeof useAction
  >;
  /** 明确成功或回执不明时，丢弃旧预览并查回许可。 */ decided: (
    notice: string,
  ) => void;
  /** 用户重新核实时清除上次的提示。 */ start: () => void;
  /** 核实失败时立即隐藏原文和关联候选。 */ reject: (err: unknown) => void;
  /** 只用所选字段核对返回值，命令仅带引用。 */ choice: Awaited<
    ReturnType<typeof previewNote>
  >;
}

/** 接收方显示必须与同页已读取的设置完全一致。 */
interface RequestProps extends Props {
  /** 设置与凭据的当前状态。 */ access: Access;
  /** 初次保存后才开放预览。 */ settings: Settings;
}

// 回调保持同一引用，只在首次显示时移入焦点，避免轮询打断键盘操作。
function focusPreview(node: HTMLHeadingElement | null) {
  node?.focus();
}

function Request({
  token,
  expire,
  status,
  approval,
  decided,
  choice,
  settings,
  access,
  start,
  reject,
}: RequestProps) {
  const action = useAction(expire);
  const [view, setView] = useState<Awaited<ReturnType<typeof preview>> | null>(
    null,
  );
  const openButton = useRef<HTMLButtonElement>(null);
  const [ended, setEnded] = useState(false);
  // 新预览不能续期旧批准。同一修订下仍可能因到期、回拨撤下记录。
  const previous = view?.approved
    ? (status.grants.find((g) => g.id === view.approved)?.expires ?? 0)
    : view?.ticket.expires;
  // 演示记录到期时只撤下该记录，新离线预览仍按自己的票据结束。
  const cutoff = view?.offline ? view.ticket.expires : previous;
  useEffect(() => {
    if (cutoff === undefined) return;
    const timer = window.setTimeout(
      () => {
        setView(null);
        setEnded(true);
      },
      Math.max(0, cutoff * 1000 - Date.now()),
    );
    return () => window.clearTimeout(timer);
  }, [cutoff]);
  function show() {
    start();
    setEnded(false);
    action.submit(
      async (signal) =>
        preview(
          await request(
            "/api/ime/model-preview",
            token,
            choice.selection,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          status.head,
          choice.items,
          settings,
          status.grants,
          choice.simulation,
          access,
        ),
      setView,
      reject,
    );
  }
  const selected = view?.recipient;
  const live = selected && "mode" in selected && selected.mode === "live";
  return (
    <>
      <div className="row">
        <button
          type="button"
          ref={openButton}
          disabled={action.pending || !!view}
          onClick={show}
        >
          {action.pending ? "核对请求中…" : "预览模型请求"}
        </button>
        <small>仅在本机预览，不向模型发送。</small>
      </div>
      {ended && <p role="status">本次核对已结束，请重新预览。</p>}
      {view && selected && !!cutoff && (
        <section className="model-preview" aria-label="模型请求预览">
          <div className="row spread">
            <h3 tabIndex={-1} ref={focusPreview}>
              模型请求预览
            </h3>
            <span className="tag">
              {live
                ? `${selected.profile.provider} · 正式请求`
                : view.simulation
                  ? "仅本机模拟"
                  : "离线验证"}
            </span>
          </div>
          <p>
            <strong>{view.template.purpose}</strong> ·{" "}
            {selected.override ? "词典专用" : "全局默认"} · 设置修订{" "}
            {selected.revision}
          </p>
          <dl className="model-target">
            <dt>服务商</dt>
            <dd>
              <bdi>{selected.profile.provider}</bdi>
            </dd>
            <dt>账号标识</dt>
            <dd>
              <bdi>{selected.profile.account}</bdi>
            </dd>
            <dt>
              {!view.simulation && view.offline ? "协议参照端点" : "端点"}
            </dt>
            <dd>
              <bdi>{selected.profile.endpoint}</bdi>
            </dd>
            <dt>协议</dt>
            <dd>{selected.profile.protocol}</dd>
            <dt>模型</dt>
            <dd>{selected.profile.name}</dd>
            <dt>上下文容量</dt>
            <dd>{selected.profile.contextTokens} Token</dd>
            <dt>单次输出上限</dt>
            <dd>{selected.profile.outputTokens} Token</dd>
          </dl>
          <h4>
            固定指令 · {view.template.step} · 版本 {view.template.version}
          </h4>
          <p>{view.template.instruction}</p>
          <h4>数据 · 仅本批所选的 {view.fields.length} 项</h4>
          <ul>
            {view.fields.map((f) => (
              <li key={f.ref}>
                <small>
                  {f.ref} · {f.field === "title" ? "标题" : "标签"}
                </small>{" "}
                <bdi>{f.text}</bdi>
              </li>
            ))}
          </ul>
          <p>
            {view.simulation
              ? "使用临时合成凭据。"
              : selected.profile.custom
                ? "非流式，只收一个 JSON 对象，不启用工具。"
                : "非流式，只收一个 JSON 对象，关闭思考与工具。"}
            预览不连接服务，不记录 Token 用量。
          </p>
          {!view.simulation && !view.offline && !live ? (
            <button type="button" onClick={() => setView(null)}>
              关闭预览
            </button>
          ) : (
            <Approval
              token={token}
              action={approval}
              selection={choice.selection}
              view={view}
              cutoff={previous ?? 0}
              decided={decided}
              reject={reject}
              close={() => {
                setView(null);
                requestAnimationFrame(() => openButton.current?.focus());
              }}
            />
          )}
        </section>
      )}
    </>
  );
}

/** 配置独立于字段阅读许可。配置不可核实时不保留旧预览，仍可本地挑词。 */
export function ModelPreview(props: Props) {
  const { data, error } = useVisibleQuery(
    props.token,
    props.expire,
    modelQuery,
  );
  const credentials = useVisibleQuery(props.token, props.expire, accessQuery);
  if (error || credentials.error)
    return <p role="alert">{error || credentials.error}</p>;
  if (
    !data ||
    !credentials.data ||
    (credentials.data.keys && credentials.data.keys.revision !== data.revision)
  )
    return <p role="status">正在核对模型设置…</p>;
  if (!data.profiles)
    return (
      <p>
        如需预览模型请求，请先<a href="#settings">设置模型 API</a>。
        {credentials.data.mode === "live"
          ? "可用 DeepSeek 预设或自定义服务商。"
          : credentials.data.mode === "isolated"
            ? "请配置 DeepSeek 并生成合成凭据。"
            : "可使用离线示例。"}
      </p>
    );
  const { keys } = credentials.data;
  const k = data.profiles.dictionary ? keys?.dictionary : keys?.global;
  if (
    isService(data.profiles.global) &&
    k?.state !== "memory" &&
    k?.state !== "protected"
  )
    return (
      <p>
        请在<a href="#settings">模型设置</a>录入
        {data.profiles.dictionary ? "词典专用" : "全局"}
        {credentials.data.mode === "live" ? "" : "合成"}凭据后再预览。
      </p>
    );
  return (
    <Request
      key={credentials.data.mode + String(data.revision) + k?.version}
      {...props}
      settings={data}
      access={credentials.data}
    />
  );
}
