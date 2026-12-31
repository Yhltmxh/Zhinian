/** 对话只传入用户已核对的当前版。导出预览、基准、确认和回执继续由词表负责。 */
import { useHistory } from "../ime/useHistory.ts";
import { usePermissions } from "../usePermissions.ts";
import { ExportPane } from "../ime/ExportPane.tsx";

/** 重新加载授权与版本，不把查询许可当成导出许可。 */
export function ChatExport({
  token,
  expire,
  version,
  close,
}: {
  /** 当前页面配对。 */ token: string;
  /** 失配时卸载。 */ expire: () => void;
  /** 用户点击时明确看到的版本。 */ version: number;
  /** 退出本页预览。 */ close: () => void;
}) {
  const permissions = usePermissions(token, expire);
  const { list, error } = useHistory(token, permissions.status, expire);
  const stale = list && list.revision !== version;
  return (
    <div className="ime">
      {(error || permissions.error) && (
        <p role="alert">{error || permissions.error}</p>
      )}
      {stale && <p role="alert">已有新版，请重新查询后再导出。</p>}
      <ExportPane
        token={token}
        expire={expire}
        permissions={permissions}
        list={stale ? null : list}
        choice={version}
        close={close}
      />
    </div>
  );
}
