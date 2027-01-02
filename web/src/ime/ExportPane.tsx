/** 导出只接受已保存版本。本页核对目标、回执与部署口径，签收后由后台负责发布。 */
import { useState, useRef, useEffect } from "react";
import { useSourceCheck } from "./useSourceCheck.ts";
import { useAction } from "../action.ts";
import { feedback, Rejected } from "../api.ts";
import { messagesChanged } from "../messages/useMessages.ts";
import type { usePermissions } from "../usePermissions.ts";
import type { Permissions } from "../permissions.ts";
import { Difference } from "./Comparison.tsx";
import { ExportReceipt, useExports } from "./ExportJobs.tsx";
import type { ExportPanel } from "./exports.ts";
import {
  checkReadings,
  previewExport,
  submitExport,
  type ExportSelection,
  type ExportPreview,
} from "./publication.ts";
import { Tables } from "./Tables.tsx";
import {
  ensureReadable,
  sameHead,
  type History,
  type Version,
} from "./versions.ts";

/** 确认页不会改动编辑草稿或为其他版本建立读权。 */
interface Props {
  /** 页面配对凭据。 */ token: string;
  /** 配对过期时卸载所有私人内容。 */ expire: () => void;
  /** 当前修订与每一版的读权，失联时撤下预览。 */ list: History | null;
  /** 与编辑器共用跨页失效通知。 */ permissions: ReturnType<
    typeof usePermissions
  >;
  /** 进入导出时固定选择，别页另存不能自动换到最新版。 */ choice: number;
  /** 返回历史清单时保留手选的版本。对话查询只允许指定版本。 */ select?: (
    version: number,
  ) => void;
  /** 关闭仅停止本页等待，绝不取消已签收任务。 */ close: () => void;
}

const blocked = {
  unavailable:
    "未指定或无法核实导出目录。请停止后台，在启动时用 -ime-export 指定一个已建好的独立空目录。不要选择输入法目录。",
  pending: "已有导出正在处理。请等本批结束，或到「任务」查看进度并取消。",
  changed: "目录、已有文件或位置无法核实。已停止向这里导出，请保留原件并核对。",
  review:
    "这个目录有待核对的导出。请先到「任务」核对原记录，保留文件，暂勿复制或重发。",
};

/** 只保留待查任务的定位信息，不留正文或可重新提交的命令。 */
interface Issued {
  /** 由预览分配，未查到记录前不表示已签收。 */ id: string;
  /** 核对时须与提交时的目标相同。 */ target: string;
  /** 原输出版本。 */ version: number;
}

/** 即使词表和权限清单正在重新加载，也保留用户刚提交的原编号。 */
export function ExportPane({
  token,
  expire,
  permissions,
  list,
  choice,
  select,
  close,
}: Props) {
  const { status, changed } = permissions;
  const action = useAction(expire);
  const { data: panel, refresh, error } = useExports(token, expire);
  const [issued, setIssued] = useState<Issued | null>(null);
  const [issue, setIssue] = useState("");
  const [basis, setBasis] = useState("");
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    title.current?.focus();
  }, [issued]);
  const selected = list?.versions.find((v) => v.version === choice);
  const found = panel?.jobs.find(
    (j) =>
      j.id === issued?.id &&
      j.version === issued.version &&
      j.target === issued.target,
  );
  function refreshAll() {
    changed();
    refresh();
    messagesChanged();
  }
  function send(
    value: ExportPreview,
    keep: boolean,
    verify: (signal: AbortSignal) => void,
  ) {
    action.submit(
      async (signal) => {
        verify(signal);
        setIssue("");
        setIssued({
          id: value.id,
          version: value.query.output.version,
          target: value.query.target,
        });
        setBasis("");
        return submitExport(
          token,
          value,
          keep,
          AbortSignal.any([signal, AbortSignal.timeout(12000)]),
        );
      },
      refreshAll,
      (err) => {
        // 只有明确拒绝才可退回选择。其余情况先查原编号，不能把网络错误当成未签收。
        if (err instanceof Rejected) setIssued(null);
        setIssue(feedback(err));
        refreshAll();
      },
    );
  }
  return (
    <section className="panel ime-export" aria-labelledby="ime-export-heading">
      <div className="row spread">
        <h2 id="ime-export-heading" ref={title} tabIndex={-1}>
          独立导出
        </h2>
        <div className="row">
          <button className="quiet" onClick={refresh} disabled={action.pending}>
            刷新导出
          </button>
          <button onClick={close}>
            {select ? "返回词表" : "关闭导出预览"}
          </button>
        </div>
      </div>
      {error && <p role="alert">{error}</p>}
      {issue && !found && <p role="alert">{issue}</p>}
      {issued ? (
        panel && found ? (
          <ExportReceipt job={found} panel={panel} />
        ) : (
          <>
            <p role="status">
              {action.pending
                ? "正在等候签收…"
                : "正在核对原签收。未查到结果前请勿重复提交。"}
            </p>
            <p>
              待查编号 <code>{issued.id}</code>
            </p>
            <p>可在「任务」查看词表导出。关页不会取消后台已签收的操作。</p>
          </>
        )
      ) : !panel ||
        !status ||
        !selected ||
        !list ||
        !sameHead(panel.head, status.head) ||
        panel.revision !== list.revision ? (
        !error && <p role="status">正在核对目标、上次导出和版本…</p>
      ) : (
        <>
          <p>
            只取所选保存版，不含本页未保存的编辑。回退会另建目录，保留当前编辑和已有文件。
          </p>
          <label className="ime-export-field">
            输出版本
            <select
              aria-label="输出版本"
              disabled={!select}
              value={choice}
              onChange={(e) => {
                setIssue("");
                setBasis("");
                select?.(Number(e.currentTarget.value));
              }}
            >
              {list.versions.map((v) => (
                <option key={v.version} value={v.version}>
                  第 {v.version} 版 ·{" "}
                  {v.version === list.revision ? "当前" : "回退"}
                  {v.rebuilt ? " · 重建" : ""}
                </option>
              ))}
            </select>
          </label>
          {panel.target && (
            <p>
              导出目录 · <bdi>{panel.target.name}</bdi> · 选择号{" "}
              {panel.target.id.slice(-10)}
            </p>
          )}
          {panel.blocked === "changed" ||
          panel.blocked === "review" ||
          panel.blocked === "pending" ||
          panel.blocked === "unavailable" ? (
            <p className="ime-warning" role="status">
              {blocked[panel.blocked]}
            </p>
          ) : (
            panel.target && (
              <Options
                key={
                  status.head.identity +
                  "-" +
                  status.head.revision +
                  "-" +
                  panel.target.id +
                  "-" +
                  panel.latest +
                  "-" +
                  choice
                }
                token={token}
                expire={expire}
                permissions={permissions}
                status={status}
                panel={panel}
                target={panel.target.id}
                list={list}
                selected={selected}
                basis={basis}
                setBasis={(v) => {
                  setIssue("");
                  setBasis(v);
                }}
                refresh={refreshAll}
                send={send}
              />
            )
          )}
        </>
      )}
    </section>
  );
}

/** 本段随目标、导出进度、输出修订或权限变化而卸载。 */
interface OptionsProps extends Pick<Props, "token" | "expire" | "permissions"> {
  /** 与本批对应的有效授权。 */ status: Permissions;
  /** 授权时核实过的修订。 */ list: History;
  /** 历史选择，不含正文。 */ selected: Version;
  /** 核对成功的当前目标号。 */ target: string;
  /** 仅用同一目标已完成的签收。 */ panel: ExportPanel;
  /** 用户选择的首次、未知或原回执号。 */ basis: string;
  /** 每次改动立刻卸载上一次差异。 */ setBasis: (choice: string) => void;
  /** 读权变动后重查版本和回执。 */ refresh: () => void;
  /** 由上层保管提交进度。 */ send: (
    value: ExportPreview,
    keep: boolean,
    verify: (signal: AbortSignal) => void,
  ) => void;
}

function Options(props: OptionsProps) {
  const {
    list,
    selected,
    panel,
    target,
    basis,
    setBasis,
    token,
    expire,
    permissions,
    status,
    refresh,
  } = props;
  const action = useAction(expire);
  const records = panel.jobs.filter(
    (j) => j.target === target && j.state === "exported",
  );
  function prior(id: string) {
    const job = records.find((j) => j.id === id);
    const version = list.versions.find((v) => v.version === job?.version);
    return version
      ? { id, read: version.read, version: version.version }
      : null;
  }
  const last = prior(panel.latest);
  const baseline = prior(basis);
  if (panel.latest && !last)
    return <p role="alert">无法核对上次导出，请刷新后再试。</p>;
  const mode =
    basis === "first" || basis === "unknown"
      ? basis
      : baseline
        ? "checked"
        : null;
  const missing = [last, selected, baseline].find((v) => v && !v.read);
  function authorize() {
    if (!missing) return;
    const valid = permissions.watch();
    action.submit(
      (signal) =>
        ensureReadable(
          token,
          status,
          missing,
          valid,
          AbortSignal.any([signal, AbortSignal.timeout(10000)]),
        ),
      refresh,
    );
  }
  return (
    <>
      <p>
        上次导出 ·{" "}
        {last ? "第 " + last.version + " 版 · #" + last.id.slice(-8) : "暂无"}
        。导出成功仍需手动部署。
      </p>
      <label className="ime-export-field">
        部署基准
        <select
          aria-label="部署基准"
          value={mode ? basis : ""}
          disabled={action.pending}
          onChange={(e) => setBasis(e.currentTarget.value)}
        >
          <option disabled value="">
            请选择本次核对结果
          </option>
          <option value="first">首次挂载</option>
          <option value="unknown">部署基准未知</option>
          {records.map((j) => (
            <option value={j.id} key={j.id}>
              已核实第 {j.version} 版 · #{j.id.slice(-8)}
            </option>
          ))}
        </select>
      </label>
      <p className="quiet">
        请先手动核实已挂载的两份文件出自同一回执。混用或无法确定时，选「部署基准未知」。
      </p>
      {baseline && (
        <p>
          已核实的版本目录 <code>{baseline.id}</code>
        </p>
      )}
      {missing ? (
        <>
          <p>
            需逐版授权读取，包括排除行。可在「设置」撤回。若不能恢复上次导出的读权，请另选独立空目录。
          </p>
          <button disabled={action.pending} onClick={authorize}>
            允许读取第 {missing.version} 版
          </button>
          {action.error && <p role="alert">{action.error}</p>}
        </>
      ) : panel.blocked === "denied" ? (
        <p role="alert">
          无法核实上次导出的来源。请核对许可，或重建后另选独立空目录。
        </p>
      ) : mode && !panel.blocked ? (
        <Review
          key={basis}
          {...props}
          scope={{
            target,
            revision: list.revision,
            output: selected,
            last,
            mode,
            baseline,
          }}
        />
      ) : (
        <button disabled>预览本次导出</button>
      )}
    </>
  );
}

function Review({
  list,
  token,
  expire,
  scope,
  permissions,
  status,
  send,
}: OptionsProps & {
  /** 界面选择的原输出、上次回执和本次部署基准。 */ scope: ExportSelection;
}) {
  const action = useAction(expire);
  const [offer, setOffer] = useState<{
    value: ExportPreview;
    current: ReturnType<typeof permissions.watch>;
  } | null>(null);
  const sources = useSourceCheck(token, status, expire, {
    versions: list.versions.filter(
      (v) =>
        v.linked &&
        [scope.output, scope.last, scope.baseline].some(
          (r) => r?.version === v.version,
        ),
    ),
  });
  const [keep, setKeep] = useState(false);
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (offer && sources.verified) title.current?.focus();
  }, [offer, sources.verified]);
  function preview() {
    const current = permissions.watch();
    action.submit(
      (signal) =>
        previewExport(
          token,
          status,
          scope,
          current,
          AbortSignal.any([signal, AbortSignal.timeout(12000)]),
        ),
      (value) => setOffer({ value, current }),
    );
  }
  if (!sources.verified)
    return sources.denied ? (
      <>
        <p role="alert">
          无法核实导出所需的笔记来源，已撤下预览。请核对许可，或重建后另选独立空目录。
        </p>
        <button
          onClick={() => {
            setKeep(false);
            setOffer(null);
            sources.retry();
          }}
        >
          重新核实来源
        </button>
      </>
    ) : (
      <p role="status">正在核实笔记来源…</p>
    );
  if (!offer)
    return (
      <>
        <button onClick={preview} disabled={action.pending}>
          {action.pending ? "正在核对两表…" : "预览本次导出"}
        </button>
        {action.error && <p role="alert">{action.error}</p>}
      </>
    );
  const { value, current } = offer;
  const { output, changes } = value;
  return (
    <div className="ime-output">
      <h2 ref={title} tabIndex={-1}>
        核对第 {output.version} 版
      </h2>
      {changes ? (
        <>
          <p>与已核实的第 {scope.baseline?.version} 版相比，整表换用后的变化</p>
          <Difference changes={changes} />
        </>
      ) : (
        <p className="ime-warning">
          {scope.mode === "unknown"
            ? "部署基准未知。整表替换可能移除原有内容，请先核清旧文件。"
            : "首次挂载，请核对两表的全部内容。"}
        </p>
      )}
      <Tables value={output} rows={output.rows} />
      <p className="ime-warning">
        两份文件都是明文，复制、分享或同步也会带出短语。请勿包含秘密。只在指定目录新增这一版，不会自动部署。
      </p>
      {value.keep && (
        <label className="ime-choice">
          <input
            type="checkbox"
            checked={keep}
            onChange={(e) => setKeep(e.currentTarget.checked)}
          />
          仅本次保留短码冲突
        </label>
      )}
      <button
        className="primary"
        disabled={value.keep && !keep}
        onClick={() =>
          send(value, keep, (signal) =>
            checkReadings(status, scope, current, signal),
          )
        }
      >
        确认导出第 {output.version} 版
      </button>
    </div>
  );
}
