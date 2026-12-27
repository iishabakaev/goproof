// Package directive связывает строки контракта с объявлениями функций.
package directive

import (
	"bytes"
	"go/ast"
	"go/token"
	"strings"
)

type Kind string

const (
	Requires Kind = "requires"
	Ensures  Kind = "ensures"
	Safe     Kind = "safe"
)

type Directive struct {
	Kind    Kind
	Text    string    // исходный Comment.Text
	Pos     token.Pos // начало комментария
	Expr    string    // выражение без начальных пробелов и табуляций
	ExprPos token.Pos
}

type Invalid struct {
	Func    *ast.FuncDecl // nil для ошибки вне функции и её документации
	Pos     token.Pos
	Message string
}

// Scan принимает AST с комментариями и исходные байты того же файла.
// В карту входят только функции с корректно оформленным контрактом.
// Выражения передаются в исходном порядке без проверки синтаксиса.
func Scan(fset *token.FileSet, file *ast.File, src []byte) (map[*ast.FuncDecl][]Directive, []Invalid) {
	contracts := make(map[*ast.FuncDecl][]Directive)
	var invalid []Invalid
	var funcs []*ast.FuncDecl
	docs := make(map[*ast.CommentGroup]*ast.FuncDecl)
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcs = append(funcs, fn)
			if fn.Doc != nil {
				docs[fn.Doc] = fn
			}
		}
	}

	// Оба списка идут в порядке исходника. Для ошибок внутри объявления
	// сохраняем владельца, даже если у функции нет документации.
	remaining := funcs
	for _, group := range file.Comments {
		for _, c := range group.List {
			d, msg, found := parse(c)
			if !found {
				continue
			}
			for len(remaining) > 0 && remaining[0].End() <= c.Pos() {
				remaining = remaining[1:]
			}
			fn := docs[group]
			p := fset.PositionFor(c.Pos(), false)
			pos := c.Pos()
			// Go удаляет CR из Comment.Text, в том числе между токенами и внутри них.
			if strings.HasPrefix(c.Text, "//") {
				line, _, lf := bytes.Cut(src[p.Offset:], []byte("\n"))
				if lf {
					line = bytes.TrimSuffix(line, []byte("\r"))
				}
				if i := bytes.IndexByte(line, '\r'); i >= 0 {
					pos += token.Pos(i)
					msg = "возврат каретки внутри директивы"
				}
			}
			before := string(src[p.Offset-p.Column+1 : p.Offset])
			switch {
			case len(remaining) > 0 && remaining[0].Pos() <= c.Pos():
				fn = remaining[0]
				if msg == "" {
					msg = "директива внутри объявления функции"
				}
			case msg != "":
			case strings.Trim(before, " \t\r") != "":
				msg = "директива должна занимать отдельную строку"
			case fn == nil:
				msg = "директива должна находиться в документации непосредственно перед func"
			}
			if msg != "" {
				invalid = append(invalid, Invalid{fn, pos, msg})
			} else {
				contracts[fn] = append(contracts[fn], d)
			}
		}
	}
	for _, problem := range invalid {
		delete(contracts, problem.Func)
	}
	for _, fn := range funcs {
		ds := contracts[fn]
		safe, goal := false, false
		for _, d := range ds {
			if d.Kind == Safe && safe {
				invalid = append(invalid, Invalid{fn, d.Pos, "повторная директива safe"})
				delete(contracts, fn)
				break
			}
			safe = safe || d.Kind == Safe
			goal = goal || safe || d.Kind == Ensures
		}
		if len(ds) > 0 && !goal {
			invalid = append(invalid, Invalid{fn, ds[0].Pos, "нужно хотя бы одно ensures или safe"})
			delete(contracts, fn)
		}
	}
	return contracts, invalid
}

func splitWord(s string) (string, string) {
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimLeft(s[i:], " \t")
	}
	return s, ""
}

func parse(c *ast.Comment) (Directive, string, bool) {
	text := c.Text
	if strings.HasPrefix(text, "/*") {
		start := strings.TrimSpace(text[2:])
		if strings.HasPrefix(start, "proof:") || strings.HasPrefix(start, "//proof:") {
			return Directive{}, "блочный комментарий недопустим, используйте //proof:", true
		}
		return Directive{}, "", false
	}
	rest, ok := strings.CutPrefix(text, "//proof:")
	if !ok {
		word, _ := splitWord(strings.TrimLeft(text[2:], " \t"))
		if strings.HasPrefix(word, "proof:") || word == "go:requires" || word == "go:ensures" || word == "go:safe" {
			return Directive{}, "исправьте префикс на //proof:", true
		}
		return Directive{}, "", false
	}
	word, expr := splitWord(rest)
	kind := Kind(word)
	if kind == Safe {
		if expr != "" {
			return Directive{}, "safe не принимает аргументов", true
		}
		return Directive{Kind: Safe, Text: text, Pos: c.Pos()}, "", true
	}
	if kind != Requires && kind != Ensures {
		if strings.HasPrefix(rest, "requires") || strings.HasPrefix(rest, "ensures") {
			return Directive{}, "после ключевого слова нужен пробел или табуляция", true
		}
		return Directive{}, "неизвестное ключевое слово, ожидается requires, ensures или safe", true
	}
	if expr == "" {
		return Directive{}, "пустое условие", true
	}
	return Directive{kind, text, c.Pos(), expr, c.Pos() + token.Pos(len(text)-len(expr))}, "", true
}
