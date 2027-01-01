/** 本机录入和设置编辑分离，不访问剪贴板或保存凭据内容。 */
import { feedback, invalid, request } from "../api.ts";
import type { useAction } from "../action.ts";
import { access, accessQuery, stateText, type Access } from "./credentials.ts";
import type { Settings } from "./options.ts";

/** 只接收同一修订的非敏感设置与槽状态。 */
interface Props {
  /** 用于同源提交的短会话。 */ token: string;
  /** 后台核过的账号别名与选项。 */ settings: Settings;
  /** 两个凭据各自的随机版本。 */ current: Access;
  /** 停止等待不改变后台已完成的决定。 */ action: ReturnType<typeof useAction>;
  /** 仅发刷新信号，两页都重查实际状态。 */ finish: (text: string) => void;
}

/** 首次保存之前就说明平台数据用途。链接只能由用户主动打开。 */
export function PlatformNotice({
  live,
}: {
  /** 普通 Windows 实例可经用户确认后外发。 */ live: boolean;
}) {
  return (
    <p>
      {live
        ? "保存设置、录入和预览均不发请求。逐次批准后，所选内容会发送到 DeepSeek，平台可能计费。"
        : "当前仅用合成资料，尚未连接服务。真实服务由平台计费。"}
      除另有书面约定，平台可能将加密、去标识化后的输入和输出用于模型训练、评估和改进。请核对
      <a
        href="https://cdn.deepseek.com/policies/zh-CN/deepseek-open-platform-terms-of-service.html"
        target="_blank"
        rel="noreferrer"
      >
        开放平台服务协议
      </a>
      和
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
      。不配置也可以在对话中查词、改词。
    </p>
  );
}

/** 所有操作只针对一个看过的凭据版本。失败也要重读，不能推断旧值仍有效。 */
export function Credentials({
  token,
  settings,
  current,
  action,
  finish,
}: Props) {
  const keys = current.keys;
  if (!keys || keys.revision !== settings.revision) return null;
  const hasProfile = settings.profiles?.global.provider === "DeepSeek";
  if (
    !hasProfile &&
    keys.global.state === "missing" &&
    keys.dictionary.state === "missing"
  )
    return null;
  const isolated = current.mode === "isolated";
  const live = current.mode === "live";
  const heading = live ? "DeepSeek 本机凭据" : "本机合成凭据";
  function change(
    slot: "global" | "dictionary",
    kind: "memory" | "protect" | "remove",
  ) {
    if (!keys) return;
    const old = keys[slot];
    if (
      old.state !== "missing" &&
      !window.confirm(
        kind === "remove"
          ? "移除本机凭据后，旧预览与尚未派发的批准将失效。继续移除吗？"
          : "替换时旧凭据将停用，保护失败也不会恢复旧值。继续吗？",
      )
    )
      return;
    const cmd = {
      slot,
      revision: keys.revision,
      expected: old.version,
      action: kind,
      ...(live ? { live: true } : {}),
    };
    action.submit(
      async (signal) => {
        const updated = access(
          await request(accessQuery.path, token, cmd, signal),
        );
        if (
          updated.mode !== current.mode ||
          !updated.keys ||
          updated.keys.revision !== cmd.revision
        )
          return invalid();
        const fresh = updated.keys[slot];
        if (
          !fresh.version ||
          fresh.version === cmd.expected ||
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
      (v) =>
        finish(
          (kind === "remove" ? "已移除本机凭据" : "凭据" + stateText[v.state]) +
            (live
              ? "。本次操作未连接服务，发送前须重新预览。"
              : "。尚未连接服务，发送前须重新预览。"),
        ),
      (e) => finish(feedback(e) + " 请核对当前凭据状态。"),
    );
  }
  return (
    <section className="credential-section" aria-label={heading}>
      <h3>{heading}</h3>
      <p>
        {live
          ? "只在 Windows 遮蔽窗口中输入专用 API 密钥，不要粘贴到此页面或会话。请核对窗口内的账号与保存方式，两分钟内完成。「仅本次运行」退出后失效，「在本机保存」由 Windows 当前用户保护。"
          : isolated
            ? "点击后由隔离后台生成合成值，仅供本机 HTTPS 接收端使用。"
            : "点击后请在两分钟内用 Windows 本机窗口录入合成值。请勿使用真实密钥。「仅本次运行」在退出后失效，「在本机保存」由 Windows 当前用户保护。"}
      </p>
      {(["global", "dictionary"] as const).map((slot) => {
        const p = hasProfile ? settings.profiles?.[slot] : null;
        const k = keys[slot];
        const title = slot === "global" ? "全局默认" : "词典专用";
        if (!p && k.state === "missing") return null;
        return (
          <section className="credential-slot" aria-label={title} key={slot}>
            <div className="row spread">
              <strong>
                {title}
                {p ? " · " + p.account + " · " + p.name : " · 已停用"}
              </strong>
              <span className="tag">{stateText[k.state]}</span>
            </div>
            {p && (
              <small>
                {p.endpoint} · 上下文 {p.contextTokens} · 输出上限{" "}
                {p.outputTokens} Token
              </small>
            )}
            <div className="row">
              {p && (
                <>
                  <button
                    disabled={action.pending}
                    onClick={() => change(slot, "memory")}
                  >
                    仅本次运行
                  </button>
                  {!isolated && (
                    <button
                      disabled={action.pending}
                      onClick={() => change(slot, "protect")}
                    >
                      在本机保存
                    </button>
                  )}
                </>
              )}
              {k.state !== "missing" && (
                <button
                  disabled={action.pending}
                  onClick={() => change(slot, "remove")}
                >
                  移除本机凭据
                </button>
              )}
            </div>
          </section>
        );
      })}
      {action.pending && (
        <p role="status">
          正在等待本机操作…{" "}
          <button
            onClick={() => {
              action.stopWaiting();
              finish("已停止等待，请核对当前凭据状态。");
            }}
          >
            停止等待
          </button>
        </p>
      )}
      <small>
        更换或移除后须重看预览，已接管的请求只能尽力取消。移除仅在本机生效，平台密钥须到平台撤销。
      </small>
    </section>
  );
}
