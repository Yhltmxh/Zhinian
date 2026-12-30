/** 只打包本地资源，Go 逐个嵌入指定文件，避免把目录里无关文件编入程序。 */
import { build } from "esbuild";
import { copyFile, readFile } from "node:fs/promises";

const outdir = "../internal/httpui/dist";
// 一并嵌入实际分发的 MIT 声明，构建依赖不随安装包发布。
const libraries = ["react", "react-dom", "scheduler"];
const licenses = await Promise.all(
  libraries.map((pkg) => readFile("node_modules/" + pkg + "/LICENSE", "utf8")),
);
await build({
  banner: {
    js:
      "/*! " +
      libraries.join(", ") +
      "\n" +
      [...new Set(licenses)].join("\n") +
      "*/",
  },
  entryPoints: ["src/app.tsx", "src/app.css"],
  bundle: true,
  target: "es2022",
  charset: "utf8",
  format: "esm",
  minify: true,
  legalComments: "inline",
  outdir,
});
await copyFile("index.html", outdir + "/index.html");
