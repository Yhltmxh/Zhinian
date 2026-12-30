/** 手动备份共用配对会话和授权更新。页面只自动读取清单，找回签收也不会重发决定。 */
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useDecision } from "../LocalDecisions.tsx";
import { useAction } from "../action.ts";
import { messagesChanged } from "../messages/useMessages.ts";
import {
  feedback,
  invalid,
  record,
  Rejected,
  request,
  SessionExpired,
} from "../api.ts";
import { decision, expectedID, receipt } from "../permissions.ts";
import { usePermissions } from "../usePermissions.ts";
import { BackupChoice } from "./BackupChoice.tsx";
import { BackupRecords, type ReviewIssue } from "./BackupRecords.tsx";
import {
  backupPanel,
  backupReceipt,
  newerBackups,
  type BackupCommand,
  type BackupPanel,
} from "./backups.ts";

/** 待核对的命令只在当前配对期间保留，可跨工作台页面查回。 */
export interface BackupProps {
  /** 当前页面短会话。 */
  token: string;
  /** 配对结束即清空未核实的命令。 */
  expire: () => void;
  /** 已发出但尚未确认签收的原选择。 */
  backup: BackupCommand | null;
  /** 成功、明确拒绝或用户放弃重交后清除。 */
  setBackup: (cmd: BackupCommand | null) => void;
}

function sameSelection(p: BackupPanel, c: BackupCommand) {
  return (
    p.head.revision === c.expectedRevision &&
    p.head.identity === c.expectedIdentity &&
    p.target?.id === c.target &&
    (!c.vault || (p.vault?.id === c.vault && !!p.vault.grant)) &&
    (!c.sources || (p.sources?.id === c.sources && !!p.sources.grant))
  );
}

/** 权限、位置或目标一旦失效就撤下旧选择。只对同键且同参的结果解除待核对状态。 */
export function BackupPane({
  token,
  expire,
  backup,
  setBackup,
  selected,
  select,
  locate,
  focus,
}: BackupProps & {
  /** 任务页当前定位的备份编号，须先重新查询才能展示。 */
  selected: string;
  /** 确认时固定本条签收，重查后仍应显示原失败结果。 */
  select: (id: string) => void;
  /** 提交时用空编号登记决定键。收到签收后只定位仍在等待的决定。 */
  locate: (requestKey: string, id: string) => void;
  /** 记录首次可见时按任务页的最新选择聚焦。 */
  focus: (element: HTMLElement | null) => void;
}) {
  const { status, error, refresh, changed } = usePermissions(token, expire);
  const decide = useDecision();
  const action = useAction(expire);
  const [view, setView] = useState<BackupPanel | null>(null);
  const [operation, setOperation] = useState<"submit" | "revoke" | "review">(
    "submit",
  );
  const [ready, setReady] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [warning, setWarning] = useState("");
  const [issue, setIssue] = useState<ReviewIssue | null>(null);
  // 同一修订的正常轮询不能反复中断耗时清单。身份变动或撤权仍须立即废弃在途结果。
  const identity = status?.head.identity;
  const revision = status?.head.revision;
  const latest = useEffectEvent(() => status);
  useEffect(() => {
    if (!identity || revision === undefined || action.pending) {
      setReady(false);
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    let next: number | undefined;
    const read = async () => {
      try {
        const raw = await request(
          "/api/backups",
          token,
          undefined,
          AbortSignal.any([signal, AbortSignal.timeout(30000)]),
        );
        const checked = latest();
        if (
          signal.aborted ||
          !checked ||
          checked.head.identity !== identity ||
          checked.head.revision !== revision
        )
          return;
        const data = backupPanel(raw, checked);
        if (backup) {
          const id = await expectedID(backup, "B");
          const found = data.jobs.find((j) => j.id === id);
          if (found) {
            await backupReceipt(found, backup);
            if (signal.aborted) return;
            setBackup(null);
            locate(backup.requestKey, id);
            setMessage("已查回本次签收 " + id.slice(-8) + "，没有重交。");
            setWarning("");
          }
        }
        if (signal.aborted) return;
        setIssue((old) =>
          old &&
          data.jobs.some(
            (j) =>
              j.state === "failed" &&
              !j.reviewed &&
              j.id === old.id &&
              j.report === old.report,
          )
            ? old
            : null,
        );
        setView((last) => newerBackups(last, data));
        setReady(true);
        setProblem("");
        next = window.setTimeout(
          () => void read(),
          data.jobs.some((j) => "grant" in j) ? 750 : 5000,
        );
      } catch (err) {
        if (signal.aborted) return;
        if (err instanceof SessionExpired) {
          expire();
          return;
        }
        setProblem(feedback(err));
        next = window.setTimeout(() => void read(), 5000);
      }
    };
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(next);
    };
  }, [
    token,
    expire,
    identity,
    revision,
    backup,
    setBackup,
    action.pending,
    locate,
  ]);

  const panel =
    ready &&
    status &&
    view &&
    status.head.identity === view.head.identity &&
    status.head.revision === view.head.revision &&
    !problem
      ? view
      : null;
  const active = panel?.jobs.some((j) => "grant" in j);
  const interrupted = useRef("");
  const reload = useRef<HTMLButtonElement>(null);
  const remember = useCallback((id: string) => {
    interrupted.current = id;
  }, []);
  // 轮询换回执或改权时，旧确认组会移除。新清单到达前用户可能已移到其他位置。
  useLayoutEffect(() => {
    if (action.pending || document.hidden) interrupted.current = "";
    if (!panel || !interrupted.current) return;
    const id = interrupted.current;
    interrupted.current = "";
    if (document.activeElement !== document.body) return;
    const row = document.getElementById("backup-" + id);
    if (row?.getClientRects().length) row.focus();
    else reload.current?.focus();
  }, [panel, action.pending]);
  const mayRepeat =
    panel &&
    backup &&
    !active &&
    panel.isolated === 0 &&
    sameSelection(panel, backup);
  function submit(c: BackupCommand) {
    action.submit(
      async (signal) => {
        setOperation("submit");
        locate(c.requestKey, "");
        setBackup(c);
        setWarning("");
        setMessage("");
        return backupReceipt(
          await request("/api/backups", token, c, signal),
          c,
        );
      },
      (j) => {
        setBackup(null);
        locate(c.requestKey, j.id);
        setMessage("后台已签收 " + j.id.slice(-8) + "，可关页后再回来查看。");
        changed();
      },
      (err) => {
        if (err instanceof Rejected) setBackup(null);
        setWarning(feedback(err));
        changed();
      },
    );
  }
  function revoke(grant: string, id: string) {
    if (!panel) return;
    const cmd = { ...decide(panel.head, "revoke", grant), grant, backup: id };
    setOperation("revoke");
    setMessage("");
    setWarning("");
    action.submit(
      async (signal) =>
        receipt(
          await request("/api/permissions/revoke", token, cmd, signal),
          cmd,
        ),
      () => {
        setMessage("已撤销本次备份许可，请核对最终结果。");
        changed();
      },
      (err) => {
        setWarning(feedback(err));
        changed();
      },
    );
  }
  function review(id: string, report: string) {
    if (!panel || backup || active) return;
    const cmd = { ...decision(panel.head), id, report, confirm: true };
    action.submit(
      async (signal) => {
        setOperation("review");
        setIssue(null);
        select(id);
        setWarning("");
        setMessage("");
        setReady(false);
        const response = await request(
          "/api/backups/review",
          token,
          cmd,
          AbortSignal.any([signal, AbortSignal.timeout(8000)]),
        ).finally(messagesChanged);
        if (!record(response) || response.reviewed !== true) return invalid();
      },
      // 成功也要重新查原记录，只有清单能证明此刻人工核对仍然有效。
      refresh,
      (err) => {
        setIssue({
          id,
          report,
          text:
            err instanceof Rejected
              ? feedback(err)
              : "未能确认人工核对结果，请以重新查询的备份记录为准。",
        });
        refresh();
      },
    );
  }
  return (
    <section className="panel backups" aria-label="手动备份">
      <div className="row spread">
        <h2>手动备份</h2>
        <button
          ref={reload}
          type="button"
          disabled={action.pending}
          onClick={refresh}
        >
          刷新备份
        </button>
      </div>
      {message && (
        <p className="notice" role="status">
          {message}
        </p>
      )}
      {warning && <p role="alert">{warning}</p>}
      {error || problem ? (
        <p role="alert">{error || problem} 请刷新备份。</p>
      ) : (
        !panel &&
        !action.pending && <p role="status">正在核对目录和备份记录…</p>
      )}
      {action.pending ? (
        <div className="row spread">
          <p role="status">
            {operation === "review"
              ? "正在记录人工核对…"
              : operation === "revoke"
                ? "正在撤销本次备份…"
                : "正在提交本次选择…"}
          </p>
          <button
            onClick={() => {
              action.stopWaiting();
              if (operation === "review") refresh();
              else changed();
            }}
          >
            {operation === "submit"
              ? "停止等待并查询签收"
              : "停止等待并核对进度"}
          </button>
          <small>停止网页等待不会取消已签收的任务。</small>
        </div>
      ) : (
        panel && (
          <>
            {backup ? (
              <div className="backup-choice">
                <p>尚未查到原签收。放弃重交不会取消已签收的任务。</p>
                {mayRepeat ? (
                  <p>
                    再次提交会按原选择备份一次。目标为{" "}
                    <bdi>{panel.target?.name}</bdi>，范围包括
                    {[
                      backup.vault && "主库",
                      backup.sources && "资料库",
                      backup.attachments && "附件",
                      backup.history && "私有历史",
                    ]
                      .filter(Boolean)
                      .join("、")}
                    ，ZIP 不加密。
                  </p>
                ) : (
                  <p>请核对最新权限和任务记录，暂不能重交。</p>
                )}
                <div className="row">
                  <button
                    onClick={() => {
                      setBackup(null);
                      setWarning("");
                    }}
                  >
                    放弃重交
                  </button>
                  {mayRepeat && (
                    <button onClick={() => submit(backup)}>
                      重交原选择并备份
                    </button>
                  )}
                </div>
              </div>
            ) : (
              !active && (
                <BackupChoice
                  key={[
                    panel.head.identity,
                    panel.head.revision,
                    panel.target?.id,
                    panel.vault?.id,
                    panel.sources?.id,
                  ].join("-")}
                  panel={panel}
                  submit={submit}
                />
              )
            )}
          </>
        )
      )}
      {panel && !action.pending && (
        <BackupRecords
          selected={selected}
          panel={panel}
          revoke={revoke}
          review={active || backup ? null : review}
          issue={issue}
          remember={remember}
          focus={focus}
        />
      )}
    </section>
  );
}
