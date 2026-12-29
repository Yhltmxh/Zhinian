/** 磁盘正文与同库导航分开呈现。链接只能选择已核实的清单行，附件只标位置。 */
import type { DirectoryView, FileLink } from "./directories.ts";

/** 当前文件的导航入口，不能改动目录权限。 */
interface FileLinksProps {
  /** 仅使用本轮获准的正文、可读笔记和已检查的同库目标。 */
  view: DirectoryView;
  /** 按所显示的版本和从 1 开始的链接序号重新检查，不传入路径。 */
  open: (id: string, number: number) => void;
}

/** 按原文顺序列出线索。重复引用和同名文件不合并，不生成 URL。 */
export function FileLinks({ view, open }: FileLinksProps) {
  const page = view.page;
  if (!page?.links?.length) return null;
  const targets = new Map(view.notes.map((n) => [n.id, n]));
  return (
    <section className="file-links" aria-label="同库链接">
      <h3>
        同库链接 <small>{page.links.length} 处</small>
      </h3>
      <ul>
        {page.links.map((item, i) => {
          const target = item.id && targets.get(item.id);
          return (
            <li key={i}>
              <bdi>{item.text}</bdi>
              {target && target.id !== page.id ? (
                <button
                  className="quiet"
                  onClick={() => open(target.id, i + 1)}
                >
                  {item.moved ? "已移动，打开 " : "打开 "}
                  <bdi>{target.path}</bdi>
                </button>
              ) : (
                <Hint item={item} />
              )}
            </li>
          );
        })}
      </ul>
      {page.linksLimited && <p>此处只列前 128 处，完整内容见下方原文。</p>}
    </section>
  );
}

function Hint({
  item,
}: {
  /** 当前链接，没有可打开的其他笔记。 */ item: FileLink;
}) {
  switch (item.state) {
    case "note":
      return <small>当前文件</small>;
    case "attachment":
      return (
        <small>
          附件 · <bdi>{item.path}</bdi>
        </small>
      );
    case "ambiguous":
      return <small className="file-warning">同名或归属待核对</small>;
    case "missing":
      return <small>未找到可读目标</small>;
  }
}
