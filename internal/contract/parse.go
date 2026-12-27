// Package contract parses expressions in GoProof directives.
package contract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
)

// Invalid describes a contract error at a physical source position.
type Invalid struct {
	Pos token.Position
	Msg string
}

func (e *Invalid) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

// Parse parses one condition starting at start in fset. All returned AST
// positions belong to fset. Names and types are checked separately.
func Parse(text string, start token.Pos, fset *token.FileSet) (ast.Expr, error) {
	invalid := func(offset int, msg string) error {
		return &Invalid{fset.PositionFor(start+token.Pos(offset), false), msg}
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return nil, invalid(i, "expected a single line")
	}
	if strings.HasPrefix(text, "\uFEFF") {
		return nil, invalid(0, "unexpected byte order mark")
	}

	// ParseExpr discards comments and accepts an implicit final semicolon.
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(text))
	s.Init(file, []byte(text), nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		switch tok {
		case token.LBRACK, token.RBRACK, token.MUL, token.IDENT, token.PERIOD, token.STRING, token.LPAREN, token.RPAREN, token.NOT,
			token.ADD, token.SUB, token.LSS, token.LEQ, token.GTR, token.GEQ, token.EQL, token.NEQ, token.LAND, token.LOR:
			continue
		case token.COMMENT:
			return nil, invalid(file.Offset(pos), "comments are not allowed")
		case token.INT:
			if len(lit) > 1 && lit[0] == '0' || strings.Contains(lit, "_") {
				return nil, invalid(file.Offset(pos), "expected a decimal integer without separators or leading zeros")
			}
		case token.SEMICOLON:
			if lit == ";" {
				return nil, invalid(file.Offset(pos), "unexpected semicolon")
			}
		default:
			return nil, invalid(file.Offset(pos), "unexpected token "+tok.String())
		}
	}

	local := token.NewFileSet()
	expr, err := parser.ParseExprFrom(local, "", text, 0)
	if err != nil {
		first := err.(scanner.ErrorList)[0]
		return nil, invalid(first.Pos.Offset, first.Msg)
	}

	// Translate local byte offsets into the original comment.
	base := token.Pos(local.File(expr.Pos()).Base())
	delta := start - base
	for node := range ast.Preorder(expr) {
		switch n := node.(type) {
		case *ast.SelectorExpr:
			// Positions belong to X and Sel.
		case *ast.Ident:
			n.NamePos += delta
		case *ast.BasicLit:
			n.ValuePos += delta
			n.ValueEnd += delta
		case *ast.ParenExpr:
			n.Lparen += delta
			n.Rparen += delta
		case *ast.UnaryExpr:
			if n.Op != token.SUB && n.Op != token.NOT {
				return nil, invalid(int(n.OpPos-base), "unexpected unary "+n.Op.String())
			}
			n.OpPos += delta
		case *ast.StarExpr:
			n.Star += delta
		case *ast.IndexExpr:
			n.Lbrack += delta
			n.Rbrack += delta
		case *ast.BinaryExpr:
			if n.Op == token.MUL {
				return nil, invalid(int(n.OpPos-base), "unexpected token *")
			}
			n.OpPos += delta
		case *ast.CallExpr:
			id, ok := ast.Unparen(n.Fun).(*ast.Ident)
			if !ok || id.Name != "len" || len(n.Args) != 1 {
				return nil, invalid(int(n.Lparen-base), "only len(slice) is allowed")
			}
			n.Lparen += delta
			n.Rparen += delta
		default:
			return nil, invalid(int(n.Pos()-base), "unsupported expression")
		}
	}
	return expr, nil
}
