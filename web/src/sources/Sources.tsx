/** 数据源入口。可持久归档的内置样本与仅在内存预检的 8.1 演示各自独立。 */
import { useEffect, useRef, useState } from "react";
import type { PendingSave } from "./selection.ts";
import { ImportPanel } from "./ImportPanel.tsx";
import { useAction } from "../action.ts";
import { inspection, request, type Inspection } from "../api.ts";
import example from "../../../internal/app/testdata/example.json" with { type: "json" };

/** 会话只由外壳持有，私有查询使用同一认证入口。 */
interface SourcesProps extends PendingSave {
  /** 本页面刚换得的短会话，刷新后失效。 */
  token: string;
  /** 读权失效时清除已展示内容并回到配对页。 */
  expire: () => void;
  /** 跳转到已经签收的后台任务。 */
  openTask: (id: string) => void;
}

/** 数据源把可确认的归档与纯内存演示分开，两个入口均由用户主动触发。 */
export function Sources({ token, expire, openTask, ...pending }: SourcesProps) {
  const [result, setResult] = useState<Inspection | null>(null);
  const action = useAction(expire);
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    title.current?.focus();
  }, []);
  return (
    <section className="source">
      <div className="section-title">
        <h1 ref={title} tabIndex={-1}>
          数据源
        </h1>
        <p>先检查，再决定保留哪些会话。全程在本机处理，不调用模型。</p>
      </div>
      <ImportPanel
        {...pending}
        token={token}
        expire={expire}
        openTask={openTask}
      />
      <section className="panel">
        <div className="row spread">
          <div>
            <h2>
              需求讨论 <span className="tag">合成演示</span>
            </h2>
            <p>查看讨论原话和重复、异常统计，不保存会话。</p>
          </div>
          <button
            type="button"
            className="secondary"
            disabled={action.pending}
            onClick={() => {
              setResult(null);
              // 演示样本与后端使用同一份需求 8.1 夹具，统计必须取自实际响应。
              action.submit(
                async (signal) =>
                  inspection(
                    await request(
                      "/api/demo",
                      token,
                      [example, example, { title: "缺少消息的合成记录" }],
                      signal,
                    ),
                  ),
                setResult,
              );
            }}
          >
            {action.pending ? "正在预检…" : "预检演示样本"}
          </button>
        </div>
        {action.error && <p role="alert">{action.error}</p>}
        {result && (
          <div className="stats" role="status">
            <span>{result.ready.length} 条可归档</span>
            <span>{result.duplicates} 条重复</span>
            <span>{result.invalid} 条异常</span>
            <small>尚未保存</small>
          </div>
        )}
      </section>
      {result && result.ready.length === 0 && <p>没有可归档的会话。</p>}
      {result?.ready.map((item, i) => (
        <article key={i} className="panel transcript">
          <div className="row spread">
            <h2>{item.title}</h2>
            <small>原文 · {item.messages.length} 条消息</small>
          </div>
          {item.messages.map((m, index) => (
            <section key={index} className="message">
              <h3 className={m.role}>{m.role === "user" ? "用户" : "助手"}</h3>
              <p className="plain">{m.text}</p>
            </section>
          ))}
        </article>
      ))}
    </section>
  );
}
