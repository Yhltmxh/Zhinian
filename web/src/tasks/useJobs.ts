/** 任务清单只在页面可见时读取，命令执行期间不与旧查询争用页面。 */
import { useEffect, useState } from "react";
import { feedback, request, SessionExpired } from "../api.ts";
import { listing, newer, type Job, type JobList } from "./jobs.ts";

/** 串行查询最新进度。换会话、手动刷新和确认命令都会终止过时的读取，永不隐式提交。 */
export function useJobs(token: string, expire: () => void, writing: boolean) {
  const [list, setList] = useState<JobList | null>(null);
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    if (writing) return;
    let active: AbortController | undefined;
    let timer: number | undefined;
    function stop() {
      window.clearTimeout(timer);
      active?.abort();
    }
    function read() {
      stop();
      if (document.hidden) return;
      const control = new AbortController();
      active = control;
      // 没有待办时降低查询频率，仍可发现从另一页面提交的任务。
      let delay = 5000;
      void request("/api/jobs", token, undefined, control.signal)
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
          setError("");
        })
        .catch((err: unknown) => {
          if (control.signal.aborted) return;
          if (err instanceof SessionExpired) {
            stop();
            expire();
            return;
          }
          setError(feedback(err));
        })
        .finally(() => {
          if (!control.signal.aborted) timer = window.setTimeout(read, delay);
        });
    }
    read();
    document.addEventListener("visibilitychange", read);
    return () => {
      document.removeEventListener("visibilitychange", read);
      stop();
    };
  }, [token, expire, refresh, writing]);

  function acknowledge(j: Job) {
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
  return { list, error, acknowledge, reload: () => setRefresh((n) => n + 1) };
}
