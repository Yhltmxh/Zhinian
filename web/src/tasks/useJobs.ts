/** 任务清单只在页面可见时读取，命令执行期间不与旧查询争用页面。 */
import { useEffect, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { listing, newer, type Job, type JobList } from "./jobs.ts";

/** 串行查询进度，切页或查询失败时隐藏旧清单。仅完整重查成功后恢复展示，不自动重交命令。 */
export function useJobs(token: string, expire: () => void, writing: boolean) {
  const [list, setList] = useState<JobList | null>(null);
  const [verified, setVerified] = useState(false);
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    let active: AbortController | undefined;
    let timer: number | undefined;
    function stop() {
      window.clearTimeout(timer);
      active?.abort();
    }
    function read() {
      stop();
      if (document.hidden || writing) return;
      const control = new AbortController();
      active = control;
      // 没有待办时降低查询频率，仍可发现从另一页面提交的任务。
      let delay = 5000;
      const timeout = AbortSignal.timeout(8000);
      void request(
        "/api/jobs",
        token,
        undefined,
        AbortSignal.any([control.signal, timeout]),
      )
        .then((value) => {
          if (control.signal.aborted) return;
          const current = listing(value);
          if (
            current.jobs.some(
              (j) => j.state === "queued" || j.state === "running",
            )
          )
            delay = 750;
          setList((previous) => newer(previous, current));
          setVerified(true);
          setError("");
        })
        .catch((err: unknown) => {
          if (control.signal.aborted) return;
          if (err instanceof SessionExpired) {
            stop();
            expire();
            return;
          }
          setVerified(false);
          setError(timeout.aborted ? "核对任务超时。" : feedback(err));
        })
        .finally(() => {
          if (!control.signal.aborted) timer = window.setTimeout(read, delay);
        });
    }
    function checkAgain() {
      // 隐藏时保留各项最新修订，防止重查拿到较低修订后进度倒退。
      setVerified(false);
      read();
    }
    read();
    document.addEventListener("visibilitychange", checkAgain);
    return () => {
      document.removeEventListener("visibilitychange", checkAgain);
      stop();
    };
  }, [token, expire, refresh, writing]);

  function acknowledge(j: Job) {
    // 单条命令回执只能更新这一项，不能证明其他任务和隔离数仍有效。
    setList((previous) => {
      const jobs = previous?.jobs ?? [];
      const found = jobs.some((other) => other.id === j.id);
      return newer(previous, {
        isolated: previous?.isolated ?? 0,
        jobs: found
          ? jobs.map((other) => (other.id === j.id ? j : other))
          : [j, ...jobs],
      });
    });
    setRefresh((n) => n + 1);
  }
  return {
    list: verified ? list : null,
    error,
    acknowledge,
    reload: () => setRefresh((n) => n + 1),
  };
}
