/** 让锁定的 TypeScript 按不区分大小写的文件名解析工程入口。 */
import { resolve } from "node:path";
import ts from "typescript";

// 同名 .ts、.tsx 和 .d.ts 的优先级由编译器决定，Linux 上的默认清单看不出遗漏。
const config = ts.getParsedCommandLineOfConfigFile(
  resolve(process.argv[2]),
  {},
  {
    ...ts.sys,
    useCaseSensitiveFileNames: false,
    onUnRecoverableConfigFileDiagnostic: () => {
      throw new Error("Windows 类型检查配置不可用");
    },
  },
);
if (!config || config.errors.length)
  throw new Error("无法解析 Windows 类型检查入口");
console.log(JSON.stringify(config.fileNames));
