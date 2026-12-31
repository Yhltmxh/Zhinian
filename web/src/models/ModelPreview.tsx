/** 本机模型请求只在用户主动预览时组装。改选、改权或设置刷新时丢弃旧结果。 */
import { useRef, useState } from "react";
import { useAction } from "../action.ts";
import { request } from "../api.ts";
import type { Head } from "../permissions.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import type { previewNote } from "../ime/notes.ts";
import { modelQuery, preview, type Settings } from "./options.ts";

/** 只接收刚刚核实过的原件与本机短会话。 */
interface Props {
  /** 配对后在页面内存使用。 */ token: string;
  /** 会话失效时撤下整个工作台。 */ expire: () => void;
  /** 与可见字段相同的当前授权修订。 */ head: Head;
  /** 用户重新核实时清除上次的提示。 */ start: () => void;
  /** 核实失败时立即隐藏原文和关联候选。 */ reject: (err: unknown) => void;
  /** 只用所选字段核对返回值，命令仅带引用。 */ choice: Awaited<
    ReturnType<typeof previewNote>
  >;
}

/** 接收方显示必须与同页已读取的设置完全一致。 */
interface RequestProps extends Props {
  /** 初次保存后才开放预览。 */ settings: Settings;
}

// 回调保持同一引用，只在首次显示时移入焦点，避免轮询打断键盘操作。
function focusPreview(node: HTMLHeadingElement | null) {
  node?.focus();
}

function Request({
  token,
  expire,
  head,
  choice,
  settings,
  start,
  reject,
}: RequestProps) {
  const action = useAction(expire);
  const [view, setView] = useState<Awaited<ReturnType<typeof preview>> | null>(
    null,
  );
  const openButton = useRef<HTMLButtonElement>(null);
  function show() {
    start();
    action.submit(
      async (signal) =>
        preview(
          await request(
            "/api/ime/model-preview",
            token,
            choice.selection,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          head,
          choice.items,
          settings,
        ),
      setView,
      reject,
    );
  }
  const selected = view?.recipient;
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
        <small>仅本机模拟，不向模型发送。</small>
      </div>
      {view && selected && (
        <section className="model-preview" aria-label="模型请求预览">
          <div className="row spread">
            <h3 tabIndex={-1} ref={focusPreview}>
              模型请求预览
            </h3>
            <span className="tag">仅本机模拟</span>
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
            <dt>端点</dt>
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
          <p>使用临时合成凭据。未连接服务，不记录 Token 用量。</p>
          <button
            onClick={() => {
              setView(null);
              requestAnimationFrame(() => openButton.current?.focus());
            }}
          >
            关闭预览
          </button>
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
  if (error) return <p role="alert">{error}</p>;
  if (!data) return <p role="status">正在核对模型设置…</p>;
  if (!data.profiles)
    return (
      <p>
        如需预览模型请求，请先<a href="#settings">设置模型 API</a>
        。可使用离线示例。
      </p>
    );
  return <Request key={data.revision} {...props} settings={data} />;
}
