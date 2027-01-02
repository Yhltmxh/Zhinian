/** 页面只提交选项和凭据操作。普通实例在独立表单录入，隔离测试由后台生成合成凭据。 */
import { useRef, useState, type RefObject } from "react";
import { feedback, Rejected, request, requestKey } from "../api.ts";
import { useAction } from "../action.ts";
import { Credentials, PlatformNotice } from "./KeyPanel.tsx";
import { accessQuery, type Mode } from "./credentials.ts";
import { useVisibleQuery } from "../useVisibleQuery.ts";
import {
  deepSeek,
  firstProfile,
  modelQuery,
  profileIssue,
  isService,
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

// 自定义不沿用预设的模型、账号和地址，避免把原服务误作新接收方。
const custom: Profile = {
  ...firstProfile,
  provider: "",
  account: "我的账号",
  endpoint: "",
  name: "",
  custom: true,
};

function compatible(mode: Mode, profiles: Profiles | null) {
  if (!profiles) return false;
  if (!isService(profiles.global)) return !mode || mode === "local";
  if (mode === "isolated")
    return !profiles.global.custom && !profiles.dictionary?.custom;
  return !!mode;
}

/** 只编辑一个完整的接收方。关闭覆盖时保留未提交内容直到退出编辑。 */
interface FieldsProps {
  /** 只有本机预览和正式实例能在两种服务间切换。 */ mode: Mode;
  /** 说明选项来源，读屏可按组导航。 */ title: string;
  /** 本页未保存的选项。 */ value: Profile;
  /** 由编辑页保留另一种服务的草稿，开关词典设置时仍可切回。 */ other: RefObject<Profile | null>;
  /** 每次只替换被编辑的这一组。 */ change: (next: Profile) => void;
}

function Fields({ title, value, change, mode, other }: FieldsProps) {
  const fixed = !value.custom && value.provider === "DeepSeek";
  const preset = mode === "live" && fixed;
  const capacity = fixed ? 1000000 : 2 ** 24;
  const outputLimit = fixed ? 384000 : capacity - 1;
  // 在同一编辑页来回查看两种配置时，保留各自的草稿，不把一个平台的字段拼到另一个平台上。
  function select(next: boolean) {
    if (!!value.custom === next) return;
    const previous = other.current;
    other.current = value;
    change(
      previous && !!previous.custom === next
        ? previous
        : next
          ? custom
          : mode === "live"
            ? firstProfile
            : deepSeek,
    );
  }
  return (
    <fieldset className="model-fields">
      <legend>{title}</legend>
      {(mode === "live" || mode === "local") && isService(value) && (
        <section className="provider-choice">
          <button
            type="button"
            aria-pressed={fixed}
            onClick={() => select(false)}
          >
            DeepSeek 预设
          </button>
          <button
            type="button"
            aria-pressed={!!value.custom}
            onClick={() => select(true)}
          >
            自定义服务商
          </button>
        </section>
      )}
      {value.custom && (
        <p>
          使用支持 Bearer 认证的非流式 Chat Completions
          接口。请核对域名、数据用途和费用。
        </p>
      )}
      {preset && (
        <p className="model-address">
          <bdi>{value.endpoint}</bdi>
        </p>
      )}
      {/* 预设的固定地址直接展示。自定义选项保留完整输入，超限不裁剪。 */}
      <div className="model-inputs">
        {!preset && (
          <label>
            服务商
            <input
              required
              readOnly={fixed}
              placeholder={value.custom ? "填写服务商名称" : ""}
              value={value.provider}
              onChange={(e) => change({ ...value, provider: e.target.value })}
            />
          </label>
        )}
        <label>
          账号标识
          <input
            required
            placeholder="仅填别名"
            value={value.account}
            onChange={(e) => change({ ...value, account: e.target.value })}
          />
        </label>
        {!preset && (
          <label className="model-endpoint">
            HTTPS 端点
            <textarea
              readOnly={!value.custom}
              required
              autoCapitalize="none"
              onChange={(e) => change({ ...value, endpoint: e.target.value })}
              rows={2}
              spellCheck={false}
              placeholder={
                value.custom
                  ? "https://api.example.com/v1/chat/completions"
                  : "完整地址，不带密钥和查询参数"
              }
              value={value.endpoint}
            />
          </label>
        )}
        {value.custom && (
          <small className="model-endpoint">
            填完整接口地址，不自动补路径。请勿包含密钥、查询参数或片段。
          </small>
        )}
        <label className={value.custom ? "model-endpoint" : undefined}>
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
              spellCheck={false}
              value={value.name}
              placeholder={value.custom ? "填写服务商提供的模型 ID" : ""}
              onChange={(e) => change({ ...value, name: e.target.value })}
            />
          )}
        </label>
      </div>
      <details
        className="model-limits"
        open={mode !== "live"}
        onInvalid={(e) => {
          e.currentTarget.open = true;
        }}
      >
        <summary>高级参数</summary>
        <small>协议 · {value.protocol}</small>
        <div className="model-inputs">
          <label>
            上下文容量（Token）
            <input
              type="number"
              min={2}
              max={capacity}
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
              max={
                mode === "live"
                  ? Math.min(outputLimit, Math.max(1, value.contextTokens - 1))
                  : outputLimit
              }
              required
              value={value.outputTokens || ""}
              onChange={(e) =>
                change({ ...value, outputTokens: Number(e.target.value) })
              }
            />
          </label>
        </div>
      </details>
    </fieldset>
  );
}

/** 编辑期间保留进入表单时的原修订，不能读到更新后静默替换。 */
interface EditorProps {
  /** 从自定义快捷入口开始编辑，只影响草稿。 */ startCustom: boolean;
  /** 空模式仅允许旧示例。 */ mode: Mode;
  /** 打开表单时的本机设置。 */ initial: Settings;
  /** 等待提交时锁定表单。 */ pending: boolean;
  /** 当前设置变化后只允许放弃重看。 */ stale: boolean;
  /** 明确保存时提交整组选项。 */ save: (v: Profiles) => void;
  /** 返回设置摘要，不提交。 */ close: () => void;
}

function Editor({
  mode,
  initial,
  startCustom,
  pending,
  stale,
  save,
  close,
}: EditorProps) {
  const useSaved = compatible(mode, initial.profiles);
  const [global, setGlobal] = useState(
    startCustom
      ? custom
      : (useSaved && initial.profiles?.global) ||
          (mode === "live" ? firstProfile : mode ? deepSeek : blank),
  );
  const [special, setSpecial] = useState<Profile | null>(
    (useSaved &&
      (!startCustom || isService(initial.profiles?.global)) &&
      initial.profiles?.dictionary) ||
      null,
  );
  // 从快捷入口只替换当前草稿，切回预设时恢复打开页面前的模型、账号与容量。
  const globalDraft = useRef<Profile | null>(
    startCustom && useSaved && isService(initial.profiles?.global)
      ? (initial.profiles?.global ?? null)
      : null,
  );
  const specialDraft = useRef<Profile | null>(null);
  const service = isService(global);
  const [own, setOwn] = useState(!!special);
  const [error, setError] = useState("");
  function submit() {
    const generalError = profileIssue(global);
    const specialError = own && special ? profileIssue(special) : "";
    if (generalError || specialError || (own && !special)) {
      setError(
        generalError
          ? "全局默认 · " + generalError
          : "词典专用 · " + (specialError || "请补全设置。"),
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
            ? "账号只填别名。更换服务商、端点或别名后，需重新录入 Key。"
            : "请只填合成示例，不要粘贴密钥。更换接收方后需重新录入凭据。"}
        </p>
        {mode && !service && (
          <button
            type="button"
            onClick={() => {
              setGlobal(deepSeek);
              globalDraft.current = specialDraft.current = null;
              setSpecial(null);
              setOwn(false);
              setError("");
            }}
          >
            改用 DeepSeek
          </button>
        )}
        {mode !== "isolated" && mode !== "live" && (!useSaved || service) && (
          <button
            type="button"
            onClick={() => {
              setGlobal(example);
              globalDraft.current = specialDraft.current = null;
              setSpecial(null);
              setOwn(false);
              setError("");
            }}
          >
            填入离线示例
          </button>
        )}
        <Fields
          mode={mode}
          title="全局默认"
          value={global}
          other={globalDraft}
          change={setGlobal}
        />
        <label className="row">
          <input
            type="checkbox"
            checked={own}
            onChange={(e) => {
              if (e.target.checked && !special)
                setSpecial(
                  global.custom ? custom : service ? deepSeek : global,
                );
              setOwn(e.target.checked);
            }}
          />
          词典使用专用设置
        </label>
        {own && special ? (
          <Fields
            mode={mode}
            title="词典专用"
            value={special}
            other={specialDraft}
            change={setSpecial}
          />
        ) : (
          <p>
            {initial.profiles?.dictionary
              ? "保存后将移除词典专用设置，词典改用全局默认。"
              : "默认与普通对话共用模型和凭据。"}
          </p>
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
  const [initial, setInitial] = useState<
    (Settings & { mode: Mode; startCustom?: true }) | null
  >(null);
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
              ? "模型服务 · 本机配置"
              : valid?.mode === "isolated"
                ? "离线验证 · 本机 HTTPS"
                : valid?.mode === "local"
                  ? "离线验证 · 仅预览"
                  : "仅本机模拟"}
        </span>
      </div>
      {valid && !initial && !valid.mode && (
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
              startCustom={!!initial.startCustom}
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
          {active && valid.mode !== "live" ? (
            <p>
              <strong>
                {saved?.dictionary ? "词典专用" : "词典沿用全局默认"}
              </strong>{" "}
              · {active.provider} / {active.name} · 修订 {view.data.revision}
            </p>
          ) : !active && view.data.revision ? (
            <p>已有旧版离线设置。请编辑并重新选择本轮支持的配置。</p>
          ) : !active && valid.mode !== "live" ? (
            <p>
              {valid.mode
                ? "尚未设置。保存设置后可录入合成凭据。"
                : "尚未设置。编辑时可填入离线示例。"}
            </p>
          ) : null}
          {saved && !compatible(valid.mode, saved) && (
            <p>此配置不适用于当前模式。请编辑并重新选择设置。</p>
          )}
          <div className="row model-actions">
            <button
              disabled={action.pending}
              onClick={() => {
                setNotice("");
                if (view.data) setInitial({ ...view.data, mode: valid.mode });
              }}
            >
              编辑模型设置
            </button>
            {(valid.mode === "live" || valid.mode === "local") &&
              !saved?.global.custom && (
                <button
                  disabled={action.pending}
                  onClick={() => {
                    setNotice("");
                    if (view.data)
                      setInitial({
                        ...view.data,
                        mode: valid.mode,
                        startCustom: true,
                      });
                  }}
                >
                  自定义服务商
                </button>
              )}
            {active && valid.mode !== "live" && <a href="#ime">到词表选材</a>}
            {valid.mode && (valid.mode !== "live" || active) && (
              <a href="#chat">打开对话</a>
            )}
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
          {valid.mode && (
            <PlatformNotice
              live={valid.mode === "live"}
              profiles={saved ?? null}
            />
          )}
        </>
      )}
    </section>
  );
}
