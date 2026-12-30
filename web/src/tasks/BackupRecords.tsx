/** 根据后台可核实的进度展示备份回执。没有成品证据时不提供成功提示或下载。 */
import type { BackupJob, BackupPanel } from "./backups.ts";
import { ReviewBackup } from "./ReviewBackup.tsx";

const date = new Intl.DateTimeFormat("zh-CN", {
  dateStyle: "medium",
  timeStyle: "medium",
  hour12: false,
});
const states = {
  queued: "等待当前任务项完成",
  preparing: "准备复制",
  copying: "复制与复查中",
  sealed: "正在核对成品",
  verified: "已校验",
  failed: "未完成",
};
const reasons = {
  withdrawn: "本次许可已失效。",
  interrupted: "备份中断，重启后未重新复制。",
  changed: "来源已变化或无法核实，请检查所选目录。",
  target: "目标不可用，请核对位置、权限和文件占用。",
  limit: "超出目录、清单或备份容量限制，请缩小范围。",
  storage: "无法保存或读取备份记录，请检查存储和剩余空间。",
  verification: "未能核实副本，请保留现场。",
};

/** 只有对应失败回执仍待核对时才显示上一次提交的反馈。 */
export interface ReviewIssue {
  /** 用户核对的原备份。 */
  id: string;
  /** 提交时看到的失败回执指纹。 */
  report: string;
  /** 只显示本地生成的提示。 */
  text: string;
}

/** 终态不再提供停止入口。正在签收或撤销时不接受重复操作。 */
interface RecordProps {
  /** 仅包含同一轮核实的可见结果。 */
  panel: BackupPanel;
  /** 从消息打开、当前页面刚取得或查回的签收，按编号定位一次。 */
  selected: string;
  /** 仅当前选中的记录挂载时交给任务页，是否聚焦与持续高亮分开。 */
  focus: (element: HTMLElement | null) => void;
  /** 只撤销这一份的决定，不移除已有成品。 */
  revoke: (grant: string, id: string) => void;
  /** 只确认一份待核对回执。备份进行中或签收结果不明时不可用。 */
  review: ((id: string, report: string) => void) | null;
  /** 其他记录和已核实的结果不能沿用旧提示。 */
  issue: ReviewIssue | null;
  /** 待确认内容失效后，按签收号找回原行。 */
  remember: (id: string) => void;
}

function result(
  j: BackupJob,
  { panel, revoke, review, issue, remember }: RecordProps,
  focus?: RecordProps["focus"],
) {
  const scope = [
    j.vault && "主库",
    j.sources && "资料库",
    j.attachments && "附件",
    j.history && "私有历史",
  ]
    .filter(Boolean)
    .join("、");
  return (
    <article
      id={"backup-" + j.id}
      className="backup-result"
      key={j.id}
      ref={focus}
      tabIndex={-1}
      aria-current={focus ? "true" : undefined}
    >
      <div className="row spread">
        <h3>{scope}</h3>
        <span className={j.state === "failed" ? "backup-warning" : "tag"}>
          {j.state === "failed" && j.review && !j.reviewed
            ? "待核对"
            : states[j.state]}
        </span>
      </div>
      <p>
        <small>
          {j.state === "verified"
            ? "完成"
            : j.state === "failed"
              ? "结束"
              : "签收"}{" "}
          {date.format(new Date("grant" in j ? j.created : j.updated))} ·{" "}
          {j.target === panel.target?.id ? "当前目标" : "其他目标"} #
          {j.target.slice(-8)}
        </small>
      </p>
      {j.state === "verified" ? (
        <>
          <p>
            已复制主库 {j.summary.vault} 项、资料库 {j.summary.sources}{" "}
            项、私有记录 {j.summary.records} 项。
          </p>
          <p className="backup-missing">
            跳过 {j.summary.skipped} · 排除 {j.summary.excluded} · 超限{" "}
            {j.summary.oversize} · 未选附件 {j.summary.unselected} · 受限{" "}
            {j.summary.restricted} · 无法核实 {j.summary.unverified}
          </p>
          <details>
            <summary>查看缺项原因</summary>
            <p>
              跳过隐藏、链接等不安全的入口。排除不支持的格式、不可读文本、保留名称和含已知凭据标记的内容。超限项整份略过。未勾选的附件、范围外或缺少权限的记录、状态无法核实的记录分别计数。
            </p>
          </details>
          <div className="backup-proof">
            <small>文件 · {j.size.toLocaleString("zh-CN")} 字节</small>
            <code>ZhinianBackups/{j.id}.zip</code>
            <small>整包 SHA-256</small>
            <code>{j.digest}</code>
          </div>
          <p>
            <small>
              压缩包内的 manifest.json
              列出每个文件及摘要。仅核对了发布时的副本，未验证完整恢复。
            </small>
          </p>
        </>
      ) : j.state === "failed" ? (
        <>
          <p>{reasons[j.reason]}</p>
          {j.reviewed ? (
            <p>已人工核对。备份未完成，请保留原文件。</p>
          ) : (
            j.review && (
              <p role="alert">
                需人工核对。请保留原目标中的 .part 和 .zip
                文件，不要覆盖或再次提交。
              </p>
            )
          )}
          <code>{j.id}</code>
          {!j.reviewed && issue?.id === j.id && issue.report === j.report && (
            <p role="alert">{issue.text}</p>
          )}
          {j.review &&
            !j.reviewed &&
            (!j.report ? (
              <p role="alert">
                无法核实人工核对记录，请保留本机数据，检查存储后再刷新备份。
              </p>
            ) : review ? (
              <ReviewBackup
                key={[panel.head.identity, panel.head.revision, j.report].join(
                  "-",
                )}
                id={j.id}
                target={j.target}
                report={j.report}
                remember={remember}
                confirm={review}
              />
            ) : (
              <small>请等当前备份和签收核对结束后再确认。</small>
            ))}
        </>
      ) : j.stopping ? (
        <p>本次许可已失效，正在核对最终结果。</p>
      ) : (
        <div className="row spread">
          <p>
            本次签收后可关页。若中途停服，重启只核对结果，不会再次复制。撤销只停止后续复制和发布，已完成的副本会保留。
          </p>
          <button className="stop" onClick={() => revoke(j.grant, j.id)}>
            撤销本次备份
          </button>
        </div>
      )}
    </article>
  );
}

/** 新签收和需处理的进度直接展示。旧记录仍可按原目录号核对。 */
export function BackupRecords(props: RecordProps) {
  const { jobs, isolated } = props.panel;
  const selected = jobs.find((j) => j.id === props.selected)?.id;
  const visible = (j: BackupJob, i: number) =>
    i === 0 ||
    j.id === selected ||
    "grant" in j ||
    (j.state === "failed" && j.review && !j.reviewed);
  const current = jobs.filter(visible);
  const past = jobs.filter((j, i) => !visible(j, i));
  return (
    <section className="backup-log" aria-label="备份记录">
      {props.selected && !selected && (
        <p role="alert">
          找不到原备份记录，请核对数据目录与签收号。请勿重复提交。
        </p>
      )}
      {isolated > 0 && (
        <p role="alert">
          有 {isolated} 份记录无法核实，已隔离。请保留本机记录与原目标。
        </p>
      )}
      {!jobs.length && (
        <p>
          {isolated
            ? "暂无可核对的回执。"
            : "还没有备份。签收后可在这里核对结果。"}
        </p>
      )}
      {current.map((j) =>
        result(j, props, j.id === selected ? props.focus : undefined),
      )}
      {past.length > 0 && (
        <details>
          <summary>更早的记录（{past.length}）</summary>
          {past.map((j) => result(j, props))}
        </details>
      )}
    </section>
  );
}
