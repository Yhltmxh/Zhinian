/** 工作台入口，挂载内嵌 React 页面。 */
import { createRoot } from "react-dom/client";
const root = document.getElementById("root");
if (root) createRoot(root).render(<main>知年</main>);
