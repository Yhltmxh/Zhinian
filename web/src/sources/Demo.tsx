/** 数据源的内存预检。演示格式独立于 ChatGPT 导出。 */
import { useEffect, useRef, useState } from "react";
import { useAction } from "../action.ts";
import { inspection, request, type Inspection } from "../api.ts";
import example from "../../../internal/app/testdata/example.json" with { type: "json" };

/** 会话只由外壳持有，私有查询使用同一认证入口。 */
interface DemoProps {
  /** 本页面刚换得的短会话，刷新后失效。 */
  token: string;
  /** 读权失效时清除已展示内容并回到配对页。 */
  expire: () => void;
}

/** 用户主动预检后才展示本批统计，结果均未写入磁盘。 */
export function Demo({ token, expire }: DemoProps) {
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
        <p>先在本机检查会话。演示不会保存资料或调用模型。</p>
      </div>
      <section className="panel">
        <div className="row spread">
          <div>
            <h2>
              需求讨论 <span className="tag">合成演示</span>
            </h2>
            <p>样本包含原会话、精确副本和缺字段记录。</p>
          </div>
          <button
            type="button"
            className="primary"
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
