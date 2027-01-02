/** 页面只提交选项和凭据操作。普通实例在独立表单录入，隔离测试由后台生成合成凭据。 */
import { useRef, useState } from "react";
import { feedback, Rejected, request, requestKey } from "../api.ts";
import { useAction } from "../action.ts";
import { Credentials, PlatformNotice } from "./KeyPanel.tsx";
import { accessQuery, type Mode } from "./credentials.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import {
  deepSeek,
  firstProfile,
  modelQuery,
  profile,
  savedSettings,
  type Profile,
  type Profiles,
  type Settings,
} from "./options.ts";

const example: Profile = {
  provider: "离线示例",
  account: "demo-account",
  endpoint: "https://api.example.invalid/v1/chat/completions",
  protocol: "chat-completions",
  name: "demo-general",
  contextTokens: 8192,
  outputTokens: 512,
};
const blank: Profile = {
  ...example,
  account: "",
  provider: "",
  endpoint: "",
  name: "",
};

/** 只编辑一个完整的接收方。关闭覆盖时保留未提交内容直到退出编辑。 */
interface FieldsProps {
  /** 说明选项来源，读屏可按组导航。 */ title: string;
  /** 本页未保存的选项。 */ value: Profile;
  /** 每次只替换被编辑的这一组。 */ change: (next: Profile) => void;
}

function Fields({ title, value, change }: FieldsProps) {
  const fixed = value.provider === "DeepSeek";
  return (
    <fieldset className="model-fields">
      <legend>{title}</legend>
      <div>
        <label>
          服务商
          <input
            required
            maxLength={128}
            readOnly={fixed}
            value={value.provider}
            onChange={(e) => change({ ...value, provider: e.target.value })}
          />
        </label>
        <label>
          账号标识
          <input
            required
            maxLength={128}
            placeholder="仅填别名"
            value={value.account}
            onChange={(e) => change({ ...value, account: e.target.value })}
          />
        </label>
        <label className="model-endpoint">
          HTTPS 端点
          <textarea
            readOnly
            rows={3}
            spellCheck={false}
            placeholder="完整地址，不带密钥和查询参数"
            value={value.endpoint}
          />
        </label>
        <label>
          协议
          <select value={value.protocol} disabled>
            <option>chat-completions</option>
          </select>
        </label>
        <label>
          模型标识
          {fixed ? (
            <select
              value={value.name}
              onChange={(e) => change({ ...value, name: e.target.value })}
            >
              <option>deepseek-flash</option>
              <option>deepseek-v4-pro</option>
            </select>
          ) : (
            <input
              required
              maxLength={128}
              spellCheck={false}
              value={value.name}
              onChange={(e) => change({ ...value, name: e.target.value })}
            />
          )}
        </label>
        <label>
          上下文容量（Token）
          <input
            type="number"
            min={2}
            max={fixed ? 1000000 : 2 ** 24}
            required
            value={value.contextTokens || ""}
            onChange={(e) =>
              change({ ...value, contextTokens: Number(e.target.value) })
            }
          />
        </label>
        <label>
          单次输出上限（Token）
          <input
            type="number"
            min={1}
            max={fixed ? 384000 : undefined}
            required
            value={value.outputTokens || ""}
            onChange={(e) =>
              change({ ...value, outputTokens: Number(e.target.value) })
            }
          />
        </label>
      </div>
    </fieldset>
  );
}

/** 编辑期间保留进入表单时的原修订，不能读到更新后静默替换。 */
interface EditorProps {
  /** 空模式仅允许旧示例。 */ mode: Mode;
  /** 打开表单时的本机设置。 */ initial: Settings;
  /** 等待提交时锁定表单。 */ pending: boolean;
  /** 当前设置变化后只允许放弃重看。 */ stale: boolean;
  /** 明确保存时提交整组选项。 */ save: (v: Profiles) => void;
  /** 返回设置摘要，不提交。 */ close: () => void;
}

function Editor({ mode, initial, pending, stale, save, close }: EditorProps) {
  const compatible =
    initial.profiles &&
    (initial.profiles.global.provider === "DeepSeek"
      ? !!mode
      : mode !== "isolated" && mode !== "live");
  const [global, setGlobal] = useState(
    (compatible && initial.profiles?.global) ||
      (mode === "live" ? firstProfile : mode ? deepSeek : blank),
  );
  const [special, setSpecial] = useState<Profile | null>(
    (compatible && initial.profiles?.dictionary) || null,
  );
  const deep = global.provider === "DeepSeek";
  const [own, setOwn] = useState(!!special);
  const [error, setError] = useState("");
  function submit() {
    if (!profile(global) || (own && !profile(special))) {
      setError(
        "请核对服务商、账号别名、模型标识和 HTTPS 地址。地址不能含凭据、查询或片段，输出上限须低于上下文容量。",
      );
      return;
    }
    setError("");
    save({ global, dictionary: own ? special : null });
  }
  return (
    <form
      autoComplete="off"
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending && !stale) submit();
      }}
    >
      <fieldset className="model-edit" disabled={pending || stale}>
        <legend>编辑模型设置</legend>
        <p>
          {mode === "live"
            ? "账号只填便于识别的别名，切勿填写密钥。"
            : "请只填合成示例，不要粘贴密钥。"}
          保存后须重新核对请求。
        </p>
        {mode && !deep && (
          <button
            type="button"
            onClick={() => {
              setGlobal(deepSeek);
              setSpecial(null);
              setOwn(false);
              setError("");
            }}
          >
            改用 DeepSeek
          </button>
        )}
        {mode !== "isolated" && mode !== "live" && (!compatible || deep) && (
          <button
            type="button"
            onClick={() => {
              setGlobal(example);
              setSpecial(null);
              setOwn(false);
              setError("");
            }}
          >
            填入离线示例
          </button>
        )}
        <Fields title="全局默认" value={global} change={setGlobal} />
        <label className="row">
          <input
            type="checkbox"
            checked={own}
            onChange={(e) => {
              if (e.target.checked && !special)
                setSpecial(deep ? deepSeek : global);
              setOwn(e.target.checked);
            }}
          />
          词典使用专用设置
        </label>
        {own && special ? (
          <Fields title="词典专用" value={special} change={setSpecial} />
        ) : (
          <p>保存后，词典沿用全局默认，已有专用设置将被移除。</p>
        )}
        {error && <p role="alert">{error}</p>}
      </fieldset>
      {stale && <p role="alert">模型设置已变化，请退出编辑后重新核对。</p>}
      <div className="row">
        <button className="primary" disabled={pending || stale}>
          {pending ? "正在保存…" : "保存模型设置"}
        </button>
        <button type="button" disabled={pending} onClick={close}>
          退出编辑
        </button>
      </div>
    </form>
  );
}

/** 与本机配对和页面生命周期一致。 */
interface Props {
  /** 权限刷新期间隐藏输入，不能保存。 */ verified: boolean;
  /** 复核两次本机提交之间是否发生过刷新。 */ watchStatus: () => () => boolean;
  /** 快捷入口只在全局凭据保存成功后返回原对话。 */ returnToChat: boolean;
  /** 当前短会话。 */ token: string;
  /** 配对过期时清除设置。 */ expire: () => void;
}

/** 工作台保存后主动重查并通知其他页，不广播选项。未收到回执时不自动重交。 */
export function ModelSettings({
  token,
  expire,
  verified,
  watchStatus,
  returnToChat,
}: Props) {
  const view = useVisibleQuery(token, expire, modelQuery, verified);
  const access = useVisibleQuery(token, expire, accessQuery, verified);
  const action = useAction(expire);
  const [initial, setInitial] = useState<(Settings & { mode: Mode }) | null>(
    null,
  );
  const [notice, setNotice] = useState("");
  const title = useRef<HTMLHeadingElement>(null);
  function close() {
    setInitial(null);
    title.current?.focus();
  }
  function finish(message: string) {
    close();
    setNotice(message);
    view.refresh();
    access.refresh();
    if (typeof BroadcastChannel === "undefined") return;
    const bus = new BroadcastChannel(modelQuery.channel);
    bus.postMessage("refresh");
    bus.close();
  }
  function save(profiles: Profiles) {
    if (!initial) return;
    const cmd = {
      profiles,
      expectedRevision: initial.revision,
      requestKey: requestKey(),
    };
    action.submit(
      async (signal) =>
        savedSettings(
          await request(
            modelQuery.path,
            token,
            cmd,
            AbortSignal.any([signal, AbortSignal.timeout(8000)]),
          ),
          cmd,
        ),
      (saved) =>
        finish(
          "已保存模型设置，修订 " +
            saved.revision +
            (initial.mode === "live"
              ? "。保存设置没有发起请求。"
              : "。尚未连接服务。"),
        ),
      (err) => {
        if (err instanceof Rejected) {
          // 明确拒绝时保留用户原输入，绝不把新的修订补到旧决定中。
          setNotice(feedback(err));
          view.refresh();
          return;
        }
        finish("未收到有效回执，请核对重新读取的设置。未自动重交。");
      },
    );
  }
  const valid =
    access.data &&
    (!access.data.keys || access.data.keys.revision === view.data?.revision)
      ? access.data
      : null;
  const saved = view.data?.profiles;
  const active = saved?.dictionary ?? saved?.global;
  return (
    <section
      hidden={!verified}
      className="panel model-settings"
      aria-label="模型 API 设置"
    >
      <div className="row spread">
        <h2 tabIndex={-1} ref={title}>
          模型 API 设置
        </h2>
        <span className="tag">
          {!valid
            ? "设置模式待核对"
            : valid.mode === "live"
              ? "DeepSeek · 本机配置"
              : valid?.mode === "isolated"
                ? "离线验证 · 本机 HTTPS"
                : valid?.mode === "local"
                  ? "离线验证 · 仅预览"
                  : "仅本机模拟"}
        </span>
      </div>
      {!valid ? null : valid.mode ? (
        <PlatformNotice live={valid.mode === "live"} />
      ) : (
        <p>
          可在「词表」用选中的标题和标签预览请求。不会探测端点或调用模型。隔离试用只统计模拟
          Token 用量。
        </p>
      )}
      {notice && (
        <p role="status" className="notice">
          {notice}
        </p>
      )}
      {(view.error || access.error) && (
        <p role="alert">{view.error || access.error}</p>
      )}
      {initial ? (
        <>
          {!view.error && !view.data && <p role="status">正在核对模型设置…</p>}
          {/* 收到其他页的刷新信号时保留草稿，核实修订前不得提交。 */}
          <div hidden={!view.data || !valid}>
            <Editor
              mode={initial.mode}
              initial={initial}
              pending={action.pending}
              stale={initial.revision !== view.data?.revision}
              save={save}
              close={close}
            />
          </div>
        </>
      ) : view.error || access.error ? null : !view.data || !valid ? (
        <p role="status">正在核对模型设置…</p>
      ) : (
        <>
          <p>
            {active ? (
              <>
                <strong>
                  {saved?.dictionary ? "词典专用" : "词典沿用全局默认"}
                </strong>{" "}
                · {active.provider} / {active.name} · 修订 {view.data.revision}
              </>
            ) : view.data.revision ? (
              "已有旧版离线设置。请编辑并重新选择本轮支持的配置。"
            ) : valid.mode === "live" ? (
              "首次保存 API Key 时一并保存下方的全局默认配置。要换模型或账号别名，请先编辑模型设置。"
            ) : valid.mode ? (
              "尚未设置。选择 DeepSeek 并填写账号别名，保存后可录入合成凭据。"
            ) : (
              "尚未设置。编辑时可填入离线示例。"
            )}
          </p>
          {saved &&
            (!valid.mode
              ? saved.global.provider === "DeepSeek"
              : (valid.mode === "isolated" || valid.mode === "live") &&
                saved.global.provider !== "DeepSeek") && (
              <p>此配置不适用于当前模式。请编辑并重新选择设置。</p>
            )}
          <div className="row">
            <button
              disabled={action.pending}
              onClick={() => {
                setNotice("");
                if (view.data) setInitial({ ...view.data, mode: valid.mode });
              }}
            >
              编辑模型设置
            </button>
            {active && <a href="#ime">到词表选材</a>}
            {valid.mode && <a href="#chat">打开对话</a>}
          </div>
          <Credentials
            token={token}
            settings={view.data}
            current={valid}
            watchStatus={watchStatus}
            returnToChat={returnToChat}
            action={action}
            finish={finish}
          />
        </>
      )}
    </section>
  );
}
