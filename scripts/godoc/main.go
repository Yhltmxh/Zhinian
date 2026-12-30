// 命令 godoc 核对产品包的声明注释，行为和关键时序仍需评审。
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// issues 检查同一个构建目标的生产文件，避免其他平台的包说明掩盖缺注。
func issues(files []string) []string {
	fset := token.NewFileSet()
	var found []string
	packages := make(map[string]bool)
	labels := make(map[string]string)
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			found = append(found, err.Error())
			continue
		}
		name := "Package " + file.Name.Name
		dir := filepath.Dir(path)
		if file.Name.Name == "main" {
			name = "命令"
		}
		labels[dir] = name
		packages[dir] = packages[dir] || explains(file.Doc, name)
		check := func(id *ast.Ident, doc *ast.CommentGroup) {
			if id.IsExported() && !explains(doc, id.Name) {
				found = append(found, fmt.Sprintf("%s CMT-03 %s 缺少紧邻、以名称开头的声明说明", fset.Position(id.Pos()), id.Name))
			}
		}
		declarations(file, check)
	}
	for dir, ok := range packages {
		if !ok {
			found = append(found, dir+" CMT-03 缺少 "+labels[dir]+" 说明")
		}
	}
	return found
}

func declarations(file *ast.File, check func(*ast.Ident, *ast.CommentGroup)) {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			check(d.Name, d.Doc)
		case *ast.GenDecl:
			// 单项声明的文档挂在 GenDecl，括号组内每个值必须有自己的说明。
			doc := func(own *ast.CommentGroup) *ast.CommentGroup {
				if !d.Lparen.IsValid() {
					return d.Doc
				}
				return own
			}
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					check(s.Name, doc(s.Doc))
					ast.Inspect(s.Type, func(node ast.Node) bool {
						var fields *ast.FieldList
						switch t := node.(type) {
						case *ast.StructType:
							fields = t.Fields
						case *ast.InterfaceType:
							fields = t.Methods
						default:
							return true
						}
						for _, f := range fields.List {
							if _, structField := node.(*ast.StructType); structField && len(f.Names) == 0 {
								if id := embedded(f.Type); id != nil {
									check(id, f.Doc)
								}
							}
							for _, id := range f.Names {
								check(id, f.Doc)
							}
						}
						return true
					})
				case *ast.ValueSpec:
					for _, id := range s.Names {
						check(id, doc(s.Doc))
					}
				}
			}
		}
	}
}

// 匿名字段的导出名来自类型，语法树没有单独的 Names。
func embedded(expr ast.Expr) *ast.Ident {
	switch n := expr.(type) {
	case *ast.Ident:
		return n
	case *ast.SelectorExpr:
		return n.Sel
	case *ast.StarExpr:
		return embedded(n.X)
	case *ast.IndexExpr:
		return embedded(n.X)
	case *ast.IndexListExpr:
		return embedded(n.X)
	}
	return nil
}

func explains(doc *ast.CommentGroup, name string) bool {
	s := strings.TrimSpace(doc.Text())
	return strings.HasPrefix(s, name+" ") && len(s) > len(name)+1
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "缺少 Go 生产文件")
		os.Exit(1)
	}
	failures := issues(os.Args[1:])
	for _, issue := range failures {
		fmt.Fprintln(os.Stderr, issue)
	}
	if len(failures) > 0 {
		os.Exit(1)
	}
}
