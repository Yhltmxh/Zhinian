/** 用户可先选本机文件。只有点击允许接收，并核对本次有效许可后才传输文件。 */
import { useRef, useState } from "react";
import type { useAction } from "../action.ts";
import { feedback, maxUploadBytes, Rejected, request } from "../api.ts";
import {
  decision,
  permissions,
  receipt,
  type Decision,
  type Permissions,
} from "../permissions.ts";
import { exportPreview, type Preview, type UploadTicket } from "./selection.ts";

/** 复用上层的配对、权限快照和选单，以免样本与文件各自签收。 */
interface ExportProps {
  /** 仅当前配对使用。 */
  token: string;
  /** 最近一次核实的权限，查询中禁用新决定。 */
  status: Permissions | null;
  /** 从点击到传输之间，旧查询不得越过已经获知的撤权或失联。 */
  watch: () => (checked: Permissions, grant: string) => boolean;
  /** 与同页样本共用互斥和会话过期处理。 */
  action: ReturnType<typeof useAction>;
  /** 清单交给同一选择与保存入口。 */
  accept: (batch: Preview) => void;
  /** 失败或不明确时按当前权限重查。 */
  refresh: () => void;
}

type Approval = Decision & {
  /** 只能向本次确定的集合传入一个文件。 */
  collection: number;
};

async function prepare(token: string, cmd: Approval, signal: AbortSignal) {
  const r = await receipt(
    await request("/api/imports/prepare", token, cmd, signal),
    cmd,
  );
  if (r.revoked) throw new Rejected("这次接收许可已撤销，请重新选择。");
  // 同键查回的原许可可能已经失效，不能凭历史回执传输。
  const status = permissions(
    await request("/api/permissions", token, undefined, signal),
  );
  if (
    status.head.identity !== cmd.expectedIdentity ||
    status.head.revision < r.current ||
    !status.grants.some(
      (g) =>
        g.id === r.id &&
        g.action === "collect" &&
        g.source === "chatgpt" &&
        g.collection === "set-" + cmd.collection &&
        Date.parse(g.time) + 15 * 60_000 > Date.now(),
    )
  )
    throw new Rejected("临时接收已失效，请重新决定。");
  return { status, grant: r.id };
}

/** 上传结果不明确时只查原清单。文件不写入浏览器存储，不把名称放进请求或错误。 */
export function ExportPanel({
  token,
  status,
  watch,
  action,
  accept,
  refresh,
}: ExportProps) {
  const picker = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [number, setNumber] = useState("");
  const [approval, setApproval] = useState<Approval | null>(null);
  const [lost, setLost] = useState<UploadTicket | null>(null);
  const [error, setError] = useState("");
  const [uploading, setUploading] = useState(false);
  const validNumber = /^[1-9][0-9]{0,3}$/u.test(number);
  const validFile = file && file.size > 0 && file.size <= maxUploadBytes;
  const disabled = action.pending || !status;
  const full = status?.previews?.length === 2;
  const active =
    status?.grants.filter(
      (g) => status.previews?.includes(g.id) && g.id !== lost?.grant,
    ) ?? [];

  function clear() {
    setApproval(null);
    setLost(null);
    setError("");
    setFile(null);
    if (picker.current) picker.current.value = "";
  }
  function upload() {
    if (
      !status ||
      !file ||
      !validNumber ||
      !validFile ||
      full ||
      action.pending ||
      lost
    )
      return;
    const cmd = approval ?? {
      ...decision(status.head),
      collection: Number(number),
    };
    setApproval(cmd);
    setError("");
    setUploading(true);
    let ticket: UploadTicket | undefined;
    action.submit(
      async (signal) => {
        const current = watch();
        const checked = await prepare(token, cmd, signal);
        if (!current(checked.status, checked.grant))
          throw new Rejected("许可已变化，未上传文件。请重新核对后再决定。");
        ticket = { grant: checked.grant, collection: cmd.collection };
        const result = await request(
          "/api/imports/inspect",
          token,
          { ...ticket, file },
          signal,
        );
        return exportPreview(result, ticket);
      },
      accept,
      (err) => {
        setUploading(false);
        if (ticket || err instanceof Rejected) clear();
        if (ticket && !(err instanceof Rejected)) {
          setLost(ticket);
          setError("未能确认接收结果。可查回本次预检，不会再次上传文件。");
        } else setError(feedback(err));
        refresh();
      },
    );
  }
  function recover(ticket: UploadTicket) {
    setError("");
    action.submit(
      async (signal) =>
        exportPreview(
          await request("/api/imports/preview", token, ticket, signal),
          ticket,
        ),
      accept,
      (err) => {
        if (err instanceof Rejected) setLost(null);
        setError(feedback(err));
        refresh();
      },
    );
  }
  return (
    <div className="export-panel">
      <h2>
        导入 ChatGPT 对话 <span className="tag">本机处理</span>
      </h2>
      <p>
        选择导出的 ZIP 或 JSON（最多 32 MiB）。临时接收 15
        分钟，预检后再选要永久保存的会话。
      </p>
      <div className="file-row">
        <label>
          ChatGPT 导出文件
          <input
            ref={picker}
            type="file"
            disabled={action.pending || !!approval || !!lost}
            onChange={(e) => {
              setFile(e.currentTarget.files?.[0] ?? null);
              setError("");
            }}
          />
        </label>
        <label>
          本机集合号
          <input
            type="text"
            autoComplete="off"
            inputMode="numeric"
            aria-describedby="collection-hint"
            placeholder="1 至 9999"
            disabled={action.pending || !!approval || !!lost}
            value={number}
            onChange={(e) => setNumber(e.currentTarget.value)}
          />
        </label>
        {lost ? (
          <button
            className="primary"
            disabled={disabled}
            onClick={() => recover(lost)}
          >
            查回本次预检
          </button>
        ) : (
          <button
            className="primary"
            disabled={disabled || full || !validFile || !validNumber}
            onClick={(e) => {
              if (e.detail <= 1) upload();
            }}
          >
            {uploading
              ? "正在接收…"
              : approval
                ? "核对接收许可并上传"
                : "允许接收并预检文件"}
          </button>
        )}
      </div>
      <small id="collection-hint">
        给每个账号选一个不同的编号。同一账号重导请沿用原号，避免混淆或重复归档。
      </small>
      {number && !validNumber && (
        <p role="alert">请填 1 至 9999 的整数，不加前导零。</p>
      )}
      {file && !validFile && (
        <p role="alert">请选择非空且不超过 32 MiB 的文件。</p>
      )}
      {full && (
        <p role="status">
          已保留两份临时清单。请查回并签收，或在归档页撤销不用的接收许可。
        </p>
      )}
      {uploading && <p role="status">文件接收完成前，请保持当前页面打开。</p>}
      {error && <p role="alert">{error}</p>}
      {(approval || lost) && !action.pending && (
        <button className="quiet" onClick={clear}>
          清空本次选择
        </button>
      )}
      {active.length > 0 && !approval && (
        <div className="resume-preview">
          <p>可查回的临时清单</p>
          {active.map((g) => (
            <button
              key={g.id}
              disabled={disabled}
              onClick={() =>
                recover({
                  grant: g.id,
                  collection: Number(g.collection.slice(4)),
                })
              }
            >
              查回预检 · 集合 {g.collection.slice(4)} · #{g.id.slice(-8)}
            </button>
          ))}
          <small>未传完的文件无法查回。可在归档页撤销不用的临时许可。</small>
        </div>
      )}
      <details>
        <summary>查看格式与容量限制</summary>
        <p>
          目前用合成导出验证单段文本、代码和消息分支。附件、其他媒体和无法核实身份的会话单列。尚未验证真实导出。
        </p>
        <p>
          最多 1,000 条记录，每条原始 JSON 最多 4 MiB，整理后的单条证据最多 2
          MiB。ZIP 最多 1,024 个条目，解压合计最多 64
          MiB。有效记录和整理后的内容各自合计最多 32 MiB。每批选择最多 5 MiB。
        </p>
      </details>
    </div>
  );
}
