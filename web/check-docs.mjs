/** 使用 TypeScript 语法树定位可确定的声明缺注，语义和展示例外由评审判断。 */
import ts from "typescript";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

/** 只读检查同一模块的导出、Props 和公开成员，诊断不摘抄正文。 */
export function issues(file, source) {
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true);
  const found = [];
  const report = (n, reason) =>
    found.push(
      file +
        ":" +
        (tree.getLineAndCharacterOfPosition(n.getStart(tree)).line + 1) +
        " CMT-03 " +
        reason,
    );
  const declared = new Map();
  const checked = new Set();
  function check(n, label) {
    if (checked.has(n)) return;
    checked.add(n);
    // TS 将隔着空行的说明也挂到声明上，按源码间距再核一遍。
    const doc = n.jsDoc?.at(-1);
    if (
      !doc ||
      !doc.comment?.length ||
      source.slice(doc.end, n.getStart(tree)).split("\n").length > 2
    ) {
      report(n, label + " 缺紧邻说明");
    } else {
      const signature = ts.isVariableStatement(n)
        ? n.declarationList.declarations[0]?.initializer
        : n;
      const names =
        signature?.parameters?.map((p) => p.name.getText(tree)) ?? [];
      for (const tag of doc.tags ?? []) {
        if (
          ts.isJSDocParameterTag(tag) &&
          !names.includes(tag.name.getText(tree))
        )
          report(n, label + " @param 与签名不符");
      }
    }
    function members(child) {
      if (
        ts.isInterfaceDeclaration(child) ||
        ts.isTypeLiteralNode(child) ||
        ts.isEnumDeclaration(child) ||
        ts.isClassDeclaration(child)
      ) {
        for (const field of child.members) {
          if (
            field.modifiers?.some(
              (m) => m.kind === ts.SyntaxKind.PrivateKeyword,
            ) ||
            (field.name && ts.isPrivateIdentifier(field.name))
          )
            continue;
          check(field, field.name?.getText(tree) ?? "公开成员");
        }
        return;
      }
      // 只沿公开签名继续找内联字段，局部变量和函数体里的类型不对调用者公开。
      if (ts.isFunctionLike(child)) {
        child.typeParameters?.forEach(members);
        child.parameters.forEach(members);
        if (child.type) members(child.type);
      } else if (!ts.isBlock(child)) {
        ts.forEachChild(child, members);
      }
    }
    members(n);
  }
  if (!/^\s*\/\*\*\s+[^\s*]/u.test(source)) report(tree, "模块缺职责说明");
  for (const n of tree.statements) {
    const names = ts.isVariableStatement(n)
      ? n.declarationList.declarations.map((d) => d.name.getText(tree))
      : [n.name?.getText(tree)];
    for (const name of names) if (name) declared.set(name, n);
    if (
      n.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword) ||
      names.some((name) => name?.endsWith("Props"))
    )
      check(n, names[0] ?? "导出");
  }
  for (const n of tree.statements) {
    if (ts.isExportAssignment(n)) {
      const name = ts.isIdentifier(n.expression) && n.expression.text;
      if (name && declared.has(name)) check(declared.get(name), name);
      else check(n, "默认导出");
      continue;
    }
    if (!ts.isExportDeclaration(n) || !n.exportClause) continue;
    if (ts.isNamespaceExport(n.exportClause)) {
      check(n, n.exportClause.name.text);
      continue;
    }
    for (const item of n.exportClause.elements) {
      const name = item.name.text;
      if (item.propertyName && item.propertyName.text !== name) check(n, name);
      else if (!n.moduleSpecifier && declared.has(name))
        check(declared.get(name), name);
    }
  }
  return found;
}

if (
  process.argv[1] &&
  resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const files = process.argv.slice(2);
  if (!files.length) throw new Error("未发现工作台源码");
  const failures = files.flatMap((path) =>
    issues(path, readFileSync(path, "utf8")),
  );
  if (failures.length) {
    console.error(failures.join("\n"));
    process.exitCode = 1;
  }
}
